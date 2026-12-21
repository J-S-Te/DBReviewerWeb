package filingassistant

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"grade-business/internal/httpx"
)

// confirmFact 对固定资源版本发布的事实分组逐字段用助手本地规则校验，全部通过后复用 save 事务原子写入同一值。
func (s *Service) confirmFact(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "confirmFact", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "confirmFact", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "confirmFact", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "confirmFact", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "operationId", "fact", "value", "objectIndex") != nil {
		s.writeError(w, "confirmFact", errInvalidInput)
		return
	}
	expectedRevision, err := parseExpectedRevision(body)
	if err != nil {
		s.writeError(w, "confirmFact", err)
		return
	}
	operationRaw, err := explicitString(body, "operationId")
	if err != nil {
		s.writeError(w, "confirmFact", err)
		return
	}
	operationID, err := normalizeOperationID(operationRaw)
	if err != nil {
		s.writeError(w, "confirmFact", err)
		return
	}
	fact, err := explicitString(body, "fact")
	if err != nil || !guideFactRE.MatchString(fact) || utf8.RuneCountInString(fact) > maxFactNameRunes {
		s.writeError(w, "confirmFact", errInvalidInput)
		return
	}
	value, err := explicitString(body, "value")
	if err != nil || utf8.RuneCountInString(value) > maxValueRunes || strings.ContainsRune(value, '\x00') {
		s.writeError(w, "confirmFact", errInvalidInput)
		return
	}
	requestedIndex, err := parseOptionalObjectIndex(body)
	if err != nil {
		s.writeError(w, "confirmFact", err)
		return
	}
	detail, err := s.store.get(r.Context(), unitID, ownerID, taskID)
	if err != nil {
		s.writeError(w, "confirmFact", err)
		return
	}
	if s.assistant == nil {
		s.writeError(w, "confirmFact", errAssistantUnavailable)
		return
	}
	// 只有固定资源版本发布的 guides 才能决定事实存在性、目标字段与校验规则；不按名称猜字段。
	guides, err := s.assistant.getGuides(r.Context(), detail.ResourceVersion)
	if err != nil {
		s.writeError(w, "confirmFact", err)
		return
	}
	content, err := decodeStoredContent(detail.Content)
	if err != nil {
		s.writeError(w, "confirmFact", errInvalidDraftContent)
		return
	}
	group, err := factGuideGroup(guides, fact)
	if err != nil {
		s.writeError(w, "confirmFact", err)
		return
	}
	objectIndex := content.Selected
	if fact == "unit" {
		objectIndex = 0 // unit 全体同步，不按对象定位；客户端可省略或传合法非负下标但忽略。
	} else if requestedIndex != nil {
		if *requestedIndex < 0 || *requestedIndex >= len(content.Objects) {
			s.writeError(w, "confirmFact", errInvalidInput)
			return
		}
		objectIndex = *requestedIndex
	} else if objectIndex < 0 || objectIndex >= len(content.Objects) {
		s.writeError(w, "confirmFact", errInvalidDraftContent)
		return
	}
	// 组内每个字段都调用助手本地校验；只接受未经裁剪的原值且所有字段 valid=true，任何失败零写入。
	for _, guide := range group {
		validation, err := s.assistant.validateField(r.Context(), detail.ResourceVersion, guide.FieldID, value)
		if err != nil {
			s.writeError(w, "confirmFact-validate", err)
			return
		}
		if !validation.Valid {
			s.writeError(w, "confirmFact-validate", errFactValueInvalid)
			return
		}
	}
	_, canonical, digest, affected, err := applyFactConfirmation(content, group, fact, value, objectIndex)
	if err != nil {
		s.writeError(w, "confirmFact", err)
		return
	}
	requestDigest, err := factRequestFingerprint(taskID, expectedRevision, fact, value, objectIndex)
	if err != nil {
		s.writeError(w, "confirmFact", err)
		return
	}
	receipt, err := s.store.save(r.Context(), unitID, ownerID, saveCommand{TaskID: taskID, ExpectedRevision: expectedRevision,
		OperationID: operationID, Content: canonical, ContentDigest: digest, Source: sourceFactConfirm, ChangeSummary: factConfirmSummary,
		ResourceVersion: detail.ResourceVersion, RequestDigest: requestDigest})
	if err != nil {
		s.writeError(w, "confirmFact-save", err)
		return
	}
	httpx.JSON(w, http.StatusOK, factConfirmResponse{TaskID: receipt.TaskID, Revision: receipt.Revision, Fact: fact, AffectedFieldIDs: affected})
}
