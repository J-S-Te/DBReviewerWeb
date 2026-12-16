package access

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"grade-business/internal/geoarea"
	"grade-business/internal/httpx"
)

const institutionAccountPattern = "POST /api/v1/institution-accounts"

type institutionAccountInput struct {
	InstitutionID string `json:"institutionId"`
	Username      string `json:"username"`
	Name          string `json:"name"`
}

type institutionAccountReceipt struct {
	ID                string `json:"id"`
	Username          string `json:"username"`
	TemporaryPassword string `json:"temporaryPassword"`
	CityCode          string `json:"cityCode,omitempty"`
}

// institutionAccountInScope 限制区县监管员只能为本辖区机构开户。
// 参数 ctx 为当前认证上下文，institutionID 为拟开户机构。
// 返回值 系统管理员或监管范围内时为真。
func (s *Service) institutionAccountInScope(ctx context.Context, institutionID string) (bool, error) {
	actor, ok := Current(ctx)
	if !ok || actor.Role != Regulator {
		return true, nil
	}
	districts := Districts(ctx)
	if districts == nil {
		return false, nil
	}
	var district string
	err := s.db.QueryRow(ctx, `SELECT COALESCE(district,'')
		FROM directory_parties WHERE id=$1 AND kind='institution'`, institutionID).Scan(&district)
	if err != nil {
		return false, err
	}
	if district != "" {
		code := geoarea.ActiveAreaCode(district)
		return code != "" && slices.Contains(districts, code) || slices.Contains(districts, district), nil
	}
	var allowed bool
	err = s.db.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM directory_unit_memberships m JOIN directory_parties u ON u.id=m.unit_id
		WHERE m.institution_id=$1 AND btrim(u.district)=ANY($2::text[])
	) OR EXISTS (
		SELECT 1 FROM business_cases f JOIN directory_parties u ON u.id=f.directory_unit_id
		WHERE f.directory_institution_id=$1 AND f.kind='filing' AND f.discarded_at IS NULL
		  AND u.kind='unit' AND btrim(u.district)=ANY($2::text[])
	)`, institutionID, districts).Scan(&allowed)
	return allowed, err
}

// createInstitutionAccount 为在册机构开通唯一账号，并仅在本次响应中交接临时口令。
// 参数 w、r 为 HTTP 响应及超级管理员或监管员发送的开户请求。
// 返回值 无。
func (s *Service) createInstitutionAccount(w http.ResponseWriter, r *http.Request) {
	var input institutionAccountInput
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if r.URL.RawQuery != "" || httpx.Decode(w, r, &input) != nil ||
		strings.IndexFunc(input.Name, unicode.IsControl) >= 0 {
		httpx.Error(w, 400, "invalid_institution_account", "请核对机构、账号和负责人姓名。")
		return
	}
	actor, _ := Current(r.Context())
	if actor.Role == Regulator {
		allowed, scopeErr := s.institutionAccountInScope(r.Context(), input.InstitutionID)
		if scopeErr != nil {
			httpx.Error(w, 400, "invalid_institution_account", "请核对机构、账号和负责人姓名。")
			return
		}
		if !allowed {
			httpx.Error(w, 403, "institution_out_of_scope", "只能为当前辖区内的机构开通账号。")
			return
		}
	}
	password, passwordErr := temporaryPassword()
	if passwordErr != nil {
		slog.Error("机构账号临时口令生成失败", "operatorId", actor.ID)
		httpx.Error(w, 503, "institution_account_unavailable", "暂时无法开通机构账号，请稍后重试。")
		return
	}
	account := AccountInput{
		Role: OrgAdmin, SubjectID: input.InstitutionID, Name: input.Name,
		Username: strings.ToLower(strings.TrimSpace(input.Username)), Password: password,
	}
	id, err := provisionAccount(r.Context(), s.db, account, actor)
	switch {
	case errors.Is(err, errAccountInput):
		httpx.Error(w, 400, "invalid_institution_account", "请核对机构、账号和负责人姓名。")
	case errors.Is(err, errProvision):
		httpx.Error(w, 409, "institution_account_conflict", "账号已被占用、机构已有账号或机构资质无效。")
	case err != nil:
		slog.Error("机构账号开通失败", "operatorId", actor.ID)
		httpx.Error(w, 503, "institution_account_unavailable", "暂时无法开通机构账号，请稍后重试。")
	default:
		s.record(r.Context(), actor, "account_provisioned", id)
		receipt := institutionAccountReceipt{ID: id, Username: account.Username, TemporaryPassword: account.Password}
		var district string
		if cityErr := s.db.QueryRow(r.Context(), `SELECT COALESCE(district,'')
			FROM directory_parties WHERE id=$1`, input.InstitutionID).Scan(&district); cityErr == nil {
			receipt.CityCode = geoarea.CityCodeForArea(district)
		}
		if receipt.CityCode == "" {
			if inferred, cityErr := s.inferredCityForOrgAdmin(r.Context(),
				&Principal{Role: OrgAdmin, SubjectID: input.InstitutionID}); cityErr == nil {
				receipt.CityCode = inferred
			}
		}
		httpx.JSON(w, 201, receipt)
	}
}
