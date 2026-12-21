package filingassistant

import (
	"context"
	"errors"
	"net/http"

	"grade-business/internal/httpx"
)

// latestReadableResources 只读取平台配置助手的最新资源并用该版本获取可解析 guides；若读取间隙发生发布切换，重新发现最新版本，最多3次。
// 返回值：最终稳定资源标识；持续不一致/不可用映射为assistant_unavailable，绝不把旧任务固定版本误当最新或把mismatch返回为刷新成功。
func (s *Service) latestReadableResources(ctx context.Context) (assistantResourceInfo, error) {
	for attempt := 0; attempt < maxRefreshRaceRetries; attempt++ {
		info, err := s.assistant.getResources(ctx)
		if err != nil {
			if errors.Is(err, errResourceVersionMismatch) {
				continue
			}
			return assistantResourceInfo{}, err
		}
		if _, err := s.assistant.getGuides(ctx, info.ResourceVersion); err != nil {
			if errors.Is(err, errResourceVersionMismatch) {
				continue
			}
			return assistantResourceInfo{}, err
		}
		return info, nil
	}
	return assistantResourceInfo{}, errAssistantUnavailable
}

// refreshResourceVersion 仅将任务绑定到平台配置助手当前发布的资源版本；内容原样同一修订派生，不信任客户端版本。
func (s *Service) refreshResourceVersion(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "refreshResourceVersion", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "refreshResourceVersion", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "refreshResourceVersion", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "refreshResourceVersion", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "operationId") != nil {
		s.writeError(w, "refreshResourceVersion", errInvalidInput)
		return
	}
	expectedRevision, err := parseExpectedRevision(body)
	if err != nil {
		s.writeError(w, "refreshResourceVersion", err)
		return
	}
	operationRaw, err := explicitString(body, "operationId")
	if err != nil {
		s.writeError(w, "refreshResourceVersion", err)
		return
	}
	operationID, err := normalizeOperationID(operationRaw)
	if err != nil {
		s.writeError(w, "refreshResourceVersion", err)
		return
	}
	detail, err := s.store.get(r.Context(), unitID, ownerID, taskID)
	if err != nil {
		s.writeError(w, "refreshResourceVersion", err)
		return
	}
	if _, err := decodeStoredContent(detail.Content); err != nil {
		s.writeError(w, "refreshResourceVersion", errInvalidDraftContent)
		return
	}
	if s.assistant == nil {
		s.writeError(w, "refreshResourceVersion", errAssistantUnavailable)
		return
	}
	info, err := s.latestReadableResources(r.Context())
	if err != nil {
		s.writeError(w, "refreshResourceVersion", err)
		return
	}
	requestDigest, err := resourceRefreshFingerprint(taskID, expectedRevision)
	if err != nil {
		s.writeError(w, "refreshResourceVersion", err)
		return
	}
	result, err := s.store.refreshResourceVersion(r.Context(), unitID, ownerID, resourceRefreshCommand{TaskID: taskID, ExpectedRevision: expectedRevision,
		OperationID: operationID, LatestResourceVersion: info.ResourceVersion, RequestDigest: requestDigest})
	if err != nil {
		s.writeError(w, "refreshResourceVersion-save", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, result)
}
