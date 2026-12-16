package audittrail

import (
	"fmt"
	"log/slog"
	"net/http"

	"grade-business/internal/httpx"
)

// handleActivityList 读取登录与操作审计；筛选仅接受已校验的 category/outcome/q/游标。
func (s *Service) handleActivityList(w http.ResponseWriter, r *http.Request) {
	filters, err := parseActivityFilter(r.URL.RawQuery)
	if err != nil {
		httpx.Error(w, 400, "invalid_input", "请核对审计类别、结果、关键词和分页条件。")
		return
	}
	result, err := s.listActivity(r.Context(), filters)
	if err != nil {
		slog.Error("登录与操作审计读取失败", "error_type", fmt.Sprintf("%T", err))
		httpx.Error(w, 500, "internal_error", "暂时无法读取登录与操作审计，请稍后重试。")
		return
	}
	httpx.JSON(w, 200, result)
}
