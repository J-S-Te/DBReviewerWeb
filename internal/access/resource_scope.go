package access

import (
	"context"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"grade-business/internal/httpx"
)

// resourcePathID 用途 从受控路径取出报告或材料资源标识。
// 参数 path 为请求路径，resource 为资源类型。
// 返回值 规范 UUID 及是否匹配。
func resourcePathID(path, resource string) (string, bool) {
	if strings.HasPrefix(path, "/api/filings/") && strings.HasSuffix(path, "/reviews/batch-confirm") {
		path = "/api/v1/" + strings.TrimPrefix(path, "/api/")
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 4 || parts[0] != "api" || parts[1] != "v1" || parts[2] != resource {
		return "", false
	}
	id := parts[3]
	var parsed pgtype.UUID
	if len(id) != 36 || parsed.Scan(id) != nil || !parsed.Valid {
		return "", false
	}
	return id, true
}

// regulatorReportOrFilingInScope 用当前监管辖区核对报告或备案的归属。
func (s *Service) regulatorReportOrFilingInScope(ctx context.Context, resource, id string) (bool, error) {
	kind := "filing"
	if resource == "reports" {
		kind = "report"
	}
	var found bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM business_cases c
			JOIN business_cases f ON f.id=COALESCE(c.filing_id,c.id)
			JOIN directory_parties u ON u.id=f.directory_unit_id AND u.kind='unit'
			WHERE c.id=$1 AND c.kind=$2 AND btrim(u.district)=ANY($3::text[])
		)`, id, kind, Districts(ctx)).Scan(&found)
	return found, err
}

// guardRegulatorResourceScope 阻止区县监管员通过深层报告/备案地址读取其他辖区数据。
func (s *Service) guardRegulatorResourceScope(w http.ResponseWriter, r *http.Request, ctx context.Context, actor Principal) bool {
	if actor.Role != Regulator {
		return true
	}
	for _, resource := range []string{"reports", "filings"} {
		id, ok := resourcePathID(r.URL.Path, resource)
		if !ok {
			continue
		}
		allowed, err := s.regulatorReportOrFilingInScope(ctx, resource, id)
		if err != nil {
			httpx.Error(w, 503, "scope_unavailable", "暂时无法校验数据范围，请稍后重试。")
			return false
		}
		if !allowed {
			s.record(ctx, actor, "denied", "scope:"+resource)
			httpx.Error(w, 404, "not_found", "未找到该资源或当前账号无权访问。")
			return false
		}
		return true
	}
	return true
}
