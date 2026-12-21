package filingassistant

import (
	"net/http"
	"strings"

	"grade-business/internal/httpx"
)

// createHandoff 只冻结当前修订/对象对应的最近成功导出，不调用提供方、不写草稿或正式办理表。
func (s *Service) createHandoff(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "createHandoff", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "createHandoff", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "createHandoff", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "createHandoff", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "objectIndex") != nil {
		s.writeError(w, "createHandoff", errInvalidInput)
		return
	}
	expectedRevision, err := parseExpectedRevision(body)
	if err != nil {
		s.writeError(w, "createHandoff", err)
		return
	}
	requestedIndex, err := parseOptionalObjectIndex(body)
	if err != nil {
		s.writeError(w, "createHandoff", err)
		return
	}
	detail, err := s.store.get(r.Context(), unitID, ownerID, taskID)
	if err != nil {
		s.writeError(w, "createHandoff", err)
		return
	}
	if expectedRevision != detail.CurrentRevision {
		s.writeError(w, "createHandoff", &revisionConflict{CurrentRevision: detail.CurrentRevision, UpdatedAt: detail.UpdatedAt})
		return
	}
	content, err := decodeStoredContent(detail.Content)
	if err != nil {
		s.writeError(w, "createHandoff", errInvalidDraftContent)
		return
	}
	objectIndex := content.Selected
	if requestedIndex != nil {
		if *requestedIndex < 0 || *requestedIndex >= len(content.Objects) {
			s.writeError(w, "createHandoff", errInvalidInput)
			return
		}
		objectIndex = *requestedIndex
	}
	if objectIndex < 0 || objectIndex >= len(content.Objects) {
		s.writeError(w, "createHandoff", errInvalidDraftContent)
		return
	}
	objectName, err := selectedObjectHintName(content, objectIndex)
	if err != nil {
		s.writeError(w, "createHandoff", errInvalidInput)
		return
	}
	if err := s.store.checkHandoffQuota(r.Context(), unitID, ownerID, taskID); err != nil {
		s.writeError(w, "createHandoff", err)
		return
	}
	command := handoffCreateCommand{TaskID: taskID, Revision: detail.CurrentRevision, ObjectIndex: objectIndex,
		ResourceVersion: detail.ResourceVersion, ObjectName: objectName, ConfirmedLevel: deriveHandoffLevel(content.Objects[objectIndex].Values), SheetCount: len(content.Objects[objectIndex].Sheets)}
	stored, err := s.store.createHandoff(r.Context(), unitID, ownerID, command)
	if err != nil {
		s.writeError(w, "createHandoff", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusCreated, handoffViewFromStored(stored))
}

// getHandoff 仅按当前归属读取已冻结清单；不会重新解析任务最新草稿或选择新导出。
func (s *Service) getHandoff(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "getHandoff", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "getHandoff", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "getHandoff", errNotFound)
		return
	}
	handoffID := r.PathValue("handoffId")
	if !uuidRE.MatchString(handoffID) {
		s.writeError(w, "getHandoff", errNotFound)
		return
	}
	handoffID = strings.ToLower(handoffID)
	stored, err := s.store.getHandoff(r.Context(), unitID, ownerID, taskID, handoffID)
	if err != nil {
		s.writeError(w, "getHandoff", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, handoffViewFromStored(stored))
}
