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

// ReviewUploadScope 用途：限定独立上传的读取范围，管理员可读无辖区原件。
// 参数：districts 为固定 SQL 参数占位符，绑定已鉴权的 Districts 结果。
// 返回值：用于上传表别名 u 的条件，空数组拒绝所有记录。
func ReviewUploadScope(districts string) string {
	return "(" + districts + "::text[] IS NULL OR u.area_code = ANY(" + districts + "::text[]))"
}

// regulatorReportOrFilingInScope 用途：核对正式办件或独立审核原件的辖区。
// 参数：ctx 携带监管身份，resource 和 id 指定资源，pattern 为服务端匹配的路由。
// 返回值：资源在辖区内时返回真，数据库故障返回错误。
func (s *Service) regulatorReportOrFilingInScope(ctx context.Context, resource, id, pattern string) (bool, error) {
	kind := "filing"
	if resource == "reports" {
		kind = "report"
	}
	query := `
		SELECT EXISTS (
			SELECT 1 FROM business_cases c
			JOIN business_cases f ON f.id=COALESCE(c.filing_id,c.id)
			JOIN directory_parties u ON u.id=f.directory_unit_id AND u.kind='unit'
			WHERE c.id=$1 AND c.kind=$2 AND btrim(u.district)=ANY($3::text[])
		)`
	// 只有审核任务路由共用两种来源，上传标识不能代替正式报告办理或下载附件。
	if resource == "reports" && isAIReviewPattern(pattern) && strings.Contains(pattern, "/ai-review/runs") {
		query += ` OR EXISTS (SELECT 1 FROM report_ai_review_uploads u
			WHERE u.id=$1 AND ` + ReviewUploadScope("$3") + ")"
	}
	var found bool
	err := s.db.QueryRow(ctx, query, id, kind, Districts(ctx)).Scan(&found)
	return found, err
}

// guardRegulatorResourceScope 用途：拦截监管员对辖区外办件及审核子资源的访问。
// 参数：w 和 r 为响应与请求，ctx 携带身份，actor 为当前账号，pattern 为匹配路由。
// 返回值：允许继续处理时返回真，否则写入错误响应。
func (s *Service) guardRegulatorResourceScope(w http.ResponseWriter, r *http.Request, ctx context.Context, actor Principal, pattern string) bool {
	if actor.Role != Regulator {
		return true
	}
	for _, resource := range []string{"reports", "filings"} {
		id, ok := resourcePathID(r.URL.Path, resource)
		if !ok {
			continue
		}
		allowed, err := s.regulatorReportOrFilingInScope(ctx, resource, id, pattern)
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
