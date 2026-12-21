package filingassistant

import (
	"net/http"
	"strings"

	"grade-business/internal/httpx"
)

// compareDeepChecks 只读两份同归属同任务的归档计划，在内存比较；不写检查/任务/审计/配额，不调用助手/审核/模型。
func (s *Service) compareDeepChecks(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "compareDeepChecks", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "compareDeepChecks", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "compareDeepChecks", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "compareDeepChecks", err)
		return
	}
	if onlyKeys(body, "baseCheckId", "currentCheckId") != nil {
		s.writeError(w, "compareDeepChecks", errInvalidInput)
		return
	}
	baseRaw, err := explicitString(body, "baseCheckId")
	if err != nil {
		s.writeError(w, "compareDeepChecks", err)
		return
	}
	currentRaw, err := explicitString(body, "currentCheckId")
	if err != nil {
		s.writeError(w, "compareDeepChecks", err)
		return
	}
	if !uuidRE.MatchString(baseRaw) || !uuidRE.MatchString(currentRaw) {
		s.writeError(w, "compareDeepChecks", errInvalidInput)
		return
	}
	baseID, currentID := strings.ToLower(baseRaw), strings.ToLower(currentRaw)
	if baseID == currentID {
		s.writeError(w, "compareDeepChecks", errInvalidInput)
		return
	}
	base, err := s.store.getDeepCheck(r.Context(), unitID, ownerID, taskID, baseID)
	if err != nil {
		s.writeError(w, "compareDeepChecks-base", err)
		return
	}
	current, err := s.store.getDeepCheck(r.Context(), unitID, ownerID, taskID, currentID)
	if err != nil {
		s.writeError(w, "compareDeepChecks-current", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, compareDeepChecks(base, current))
}
