package audittrail

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/httpx"
)

// Service 读取 AxonOps 系统审计事件。
type Service struct {
	db *pgxpool.Pool
}

// New 创建只读系统审计服务。
func New(pool *pgxpool.Pool) *Service { return &Service{db: pool} }

// Register 挂载统一审计列表与导出接口。
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/audit", s.handleList)
	mux.HandleFunc("GET /api/v1/audit/export", s.handleExport)
}

// handleList 用途 校验统一审计列表和分页条件并返回结果。
// 参数 w 为响应，r 为携带访问范围与筛选条件的请求。
// 返回值 无，参数或读取异常通过 HTTP 状态和提示返回。
func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	filters, err := parseActivityFilter(r.URL.RawQuery, true)
	if err != nil {
		httpx.Error(w, 400, "invalid_input", "请核对审计筛选和分页条件，编号和关键词各不超过 120 个字符。")
		return
	}
	result, err := s.listActivity(r.Context(), filters)
	if err != nil {
		slog.Error("系统审计读取失败", "error_type", fmt.Sprintf("%T", err))
		httpx.Error(w, 500, "internal_error", "暂时无法读取审计日志，请稍后重试。")
		return
	}
	httpx.JSON(w, 200, result)
}
