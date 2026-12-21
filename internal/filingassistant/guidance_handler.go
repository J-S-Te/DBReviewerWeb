package filingassistant

import (
	"encoding/json"
	"net/http"

	"grade-business/internal/httpx"
)

// guidanceTurn 从已提交任务固定修订提取正式值与未确认访谈草稿，只读调用助手确定性计划；不持久化、不回写答案、不调用模型。
func (s *Service) guidanceTurn(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "guidanceTurn", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "guidanceTurn", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "guidanceTurn", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "guidanceTurn", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "objectIndex") != nil {
		s.writeError(w, "guidanceTurn", errInvalidInput)
		return
	}
	expectedRevision, err := parseExpectedRevision(body)
	if err != nil {
		s.writeError(w, "guidanceTurn", err)
		return
	}
	requestedIndex, err := parseOptionalObjectIndex(body)
	if err != nil {
		s.writeError(w, "guidanceTurn", err)
		return
	}
	detail, err := s.store.get(r.Context(), unitID, ownerID, taskID)
	if err != nil {
		s.writeError(w, "guidanceTurn", err)
		return
	}
	if detail.CurrentRevision != expectedRevision {
		s.writeError(w, "guidanceTurn", &revisionConflict{CurrentRevision: detail.CurrentRevision, UpdatedAt: detail.UpdatedAt})
		return
	}
	content, err := decodeStoredContent(detail.Content)
	if err != nil {
		s.writeError(w, "guidanceTurn", errInvalidDraftContent)
		return
	}
	objectIndex := content.Selected
	if requestedIndex != nil {
		objectIndex = *requestedIndex
	}
	if objectIndex < 0 || objectIndex >= len(content.Objects) {
		s.writeError(w, "guidanceTurn", errInvalidInput)
		return
	}
	if s.assistant == nil {
		s.writeError(w, "guidanceTurn", errAssistantUnavailable)
		return
	}
	guides, err := s.assistant.getGuides(r.Context(), detail.ResourceVersion)
	if err != nil {
		s.writeError(w, "guidanceTurn", err)
		return
	}
	signature, err := guidanceGuideSignature(guides)
	if err != nil {
		s.writeError(w, "guidanceTurn", errAssistantProtocol)
		return
	}
	sharedRaw, err := decodeLogicalMap(content.Shared)
	if err != nil {
		s.writeError(w, "guidanceTurn", err)
		return
	}
	object := content.Objects[objectIndex]
	objectRaw, err := decodeLogicalMap(object.Values)
	if err != nil {
		s.writeError(w, "guidanceTurn", err)
		return
	}
	var sheetRaw map[string]string
	sheetIndex := -1
	if current, err := decodeCurrent(objectRaw[reservedCurrent], hasMapKey(objectRaw, reservedCurrent), len(object.Sheets)); err == nil {
		sheetIndex = current
		sheetRaw, err = decodeLogicalMap(object.Sheets[current])
		if err != nil {
			s.writeError(w, "guidanceTurn", err)
			return
		}
	}
	values := buildGuidanceValues(guides, sharedRaw, objectRaw, sheetRaw)
	extraction := newGuidanceExtraction()
	if sheetIndex >= 0 {
		extraction = extractGuidanceDraft(objectRaw[guidanceStateKey], taskID, objectIndex, sheetIndex, guides, signature)
	}
	request := guidanceTurnRequest{Values: values, Answers: extraction.Answers, Answered: extraction.Answered, Deferred: extraction.Deferred, ObjectIndex: &objectIndex}
	requestBody, err := json.Marshal(request)
	if err != nil {
		s.writeError(w, "guidanceTurn", errInvalidInput)
		return
	}
	response, err := s.assistant.runGuidanceTurn(r.Context(), detail.ResourceVersion, requestBody)
	if err != nil {
		s.writeError(w, "guidanceTurn-assistant", err)
		return
	}
	if err := validateGuidanceTurnResponse(response, detail.ResourceVersion, objectIndex, guides); err != nil {
		s.writeError(w, "guidanceTurn-assistant", err)
		return
	}
	view := guidanceTurnView{TaskID: detail.ID, Revision: detail.CurrentRevision, ObjectIndex: objectIndex, ContractVersion: response.ContractVersion,
		GuideVersion: response.GuideVersion, GuidanceVersion: response.GuidanceVersion, ResourceVersion: response.ResourceVersion,
		Questions: response.Questions, Answered: response.Answered, Deferred: response.Deferred, Counts: response.Counts}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, view)
}

func hasMapKey(values map[string]string, key string) bool { _, ok := values[key]; return ok }
