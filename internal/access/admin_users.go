package access

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"grade-business/internal/geoarea"
	"grade-business/internal/httpx"
)

const adminUsersPattern = "/api/v1/admin/users"
const adminUserOptionsPattern = "/api/v1/admin/user-options"

type adminUserCreateInput struct {
	Username     string `json:"username"`
	Name         string `json:"name"`
	RoleCode     string `json:"roleCode"`
	CityCode     string `json:"cityCode"`
	AreaCode     string `json:"areaCode"`
	SubjectID    string `json:"subjectId"`
	PersonKey    string `json:"personKey"`
	ValidityMode string `json:"validityMode"`
	ValidUntil   string `json:"validUntil"`
}

type adminUserUpdateInput struct {
	Enabled      *bool   `json:"enabled"`
	ValidityMode *string `json:"validityMode"`
	ValidUntil   *string `json:"validUntil"`
}

type adminUserView struct {
	ID                 string     `json:"id"`
	Username           string     `json:"username"`
	DisplayName        string     `json:"displayName"`
	RoleCode           Role       `json:"roleCode"`
	CityCode           string     `json:"cityCode,omitempty"`
	AreaCode           string     `json:"areaCode,omitempty"`
	SubjectID          string     `json:"subjectId,omitempty"`
	SubjectName        string     `json:"subjectName,omitempty"`
	Enabled            bool       `json:"enabled"`
	ValidityMode       string     `json:"validityMode"`
	ValidUntil         *time.Time `json:"validUntil,omitempty"`
	Status             string     `json:"status"`
	MustChangePassword bool       `json:"mustChangePassword"`
	CreatedAt          time.Time  `json:"createdAt"`
	LoginPath          string     `json:"loginPath"`
}

func adminLoginPath(city string) string {
	switch city {
	case geoarea.NingboCityCode:
		return "/login/ningbo"
	case geoarea.QuzhouCityCode:
		return "/login/quzhou"
	case "331000":
		return "/login/taizhou"
	default:
		return "/login"
	}
}

func adminCityCode(value string) string {
	return activeAreaCode(strings.TrimSpace(value))
}

func adminValidity(mode, until string, now time.Time) (*time.Time, string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "long_term"
	}
	switch mode {
	case "long_term":
		if strings.TrimSpace(until) != "" {
			return nil, "", errors.New("长期有效不能同时填写有效期")
		}
		return nil, "long_term", nil
	case "fixed_term":
		value := strings.TrimSpace(until)
		if value == "" {
			return nil, "", errors.New("固定有效期必须填写到期时间")
		}
		t, err := time.Parse(time.RFC3339, value)
		if err != nil || !t.After(now) {
			return nil, "", errors.New("有效期必须晚于当前时间")
		}
		return &t, "fixed_term", nil
	default:
		return nil, "", errors.New("不支持的有效期模式")
	}
}

func adminStatus(enabled bool, until *time.Time, now time.Time) string {
	if !enabled {
		return "disabled"
	}
	if until != nil && !until.After(now) {
		return "expired"
	}
	return "active"
}

func (s *Service) adminUserList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `
		SELECT a.id::text,a.username,a.display_name,a.role_code,COALESCE(a.area_code,''),
		       COALESCE(a.subject_id::text,''),COALESCE(p.scope_name,''),a.enabled,
		       a.valid_until,a.must_change_password,a.created_at
		FROM access_accounts a LEFT JOIN directory_parties p ON p.id=a.subject_id AND p.kind=a.subject_kind
		ORDER BY a.created_at DESC,a.id DESC LIMIT 500`)
	if err != nil {
		httpx.Error(w, 503, "user_list_unavailable", "暂时无法读取用户列表。")
		return
	}
	defer rows.Close()
	now := time.Now()
	items := make([]adminUserView, 0)
	for rows.Next() {
		var item adminUserView
		var until pgtype.Timestamptz
		if err := rows.Scan(&item.ID, &item.Username, &item.DisplayName, &item.RoleCode,
			&item.AreaCode, &item.SubjectID, &item.SubjectName, &item.Enabled, &until,
			&item.MustChangePassword, &item.CreatedAt); err != nil {
			httpx.Error(w, 503, "user_list_unavailable", "暂时无法读取用户列表。")
			return
		}
		if until.Valid {
			t := until.Time
			item.ValidUntil = &t
			item.ValidityMode = "fixed_term"
		} else {
			item.ValidityMode = "long_term"
		}
		item.Status = adminStatus(item.Enabled, item.ValidUntil, now)
		item.CityCode = geoarea.CityCodeForArea(item.AreaCode)
		if item.CityCode == "" {
			var district string
			if item.SubjectID != "" {
				// Directory district 的规范化在城市校验中已使用；列表只需查询字段。
				if scanErr := s.db.QueryRow(r.Context(), `SELECT COALESCE(district,'') FROM directory_parties WHERE id=$1`, item.SubjectID).Scan(&district); scanErr == nil {
					item.CityCode = geoarea.CityCodeForArea(district)
				}
			}
		}
		item.LoginPath = adminLoginPath(item.CityCode)
		items = append(items, item)
	}
	if rows.Err() != nil {
		httpx.Error(w, 503, "user_list_unavailable", "暂时无法读取用户列表。")
		return
	}
	httpx.JSON(w, 200, struct {
		Items []adminUserView `json:"items"`
	}{Items: items})
}

func (s *Service) adminUserOptions(w http.ResponseWriter, r *http.Request) {
	city := adminCityCode(r.URL.Query().Get("city"))
	role := Role(strings.TrimSpace(r.URL.Query().Get("role")))
	if city == "" {
		httpx.Error(w, 400, "invalid_city", "请选择宁波或衢州。")
		return
	}
	type areaOption struct {
		Code  string `json:"code"`
		Label string `json:"label"`
	}
	type subjectOption struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		District string `json:"district"`
	}
	response := struct {
		Areas    []areaOption    `json:"areas"`
		Subjects []subjectOption `json:"subjects"`
	}{Areas: []areaOption{}, Subjects: []subjectOption{}}
	for _, option := range geoarea.RegulatorAreaOptions() {
		if geoarea.CityCodeForArea(option.Code) == city {
			response.Areas = append(response.Areas, areaOption{Code: option.Code, Label: option.Label})
		}
	}
	if role == OrgAdmin || role == Operator {
		kind := "institution"
		if role == Operator {
			kind = "unit"
		}
		rows, err := s.db.Query(r.Context(), `
			SELECT id::text,name,COALESCE(district,'') FROM directory_parties
			WHERE kind=$1 AND status='active' AND merged_into_id IS NULL
			  AND (kind='unit' OR (valid_until IS NOT NULL AND valid_until >= (statement_timestamp() AT TIME ZONE 'Asia/Shanghai')::date))
			ORDER BY name,id LIMIT 500`, kind)
		if err != nil {
			httpx.Error(w, 503, "user_options_unavailable", "暂时无法读取机构或单位。")
			return
		}
		defer rows.Close()
		for rows.Next() {
			var item subjectOption
			if err := rows.Scan(&item.ID, &item.Name, &item.District); err != nil {
				httpx.Error(w, 503, "user_options_unavailable", "暂时无法读取机构或单位。")
				return
			}
			if geoarea.CityCodeForArea(item.District) == city {
				response.Subjects = append(response.Subjects, item)
			}
		}
	}
	httpx.JSON(w, 200, response)
}

func (s *Service) adminUserCreate(w http.ResponseWriter, r *http.Request) {
	var input adminUserCreateInput
	if httpx.Decode(w, r, &input) != nil {
		httpx.Error(w, 400, "invalid_input", "请核对用户资料。")
		return
	}
	input.Username = strings.ToLower(strings.TrimSpace(input.Username))
	input.Name = strings.TrimSpace(input.Name)
	input.RoleCode = strings.TrimSpace(input.RoleCode)
	input.PersonKey = strings.ToLower(strings.TrimSpace(input.PersonKey))
	role := Role(input.RoleCode)
	if role != SystemAdmin && role != Regulator && role != OrgAdmin && role != Operator {
		httpx.Error(w, 400, "invalid_role", "请选择有效角色。")
		return
	}
	city := adminCityCode(input.CityCode)
	area := geoarea.RegulatorAreaCode(input.AreaCode)
	if role == SystemAdmin {
		if city != "" || area != "" || input.SubjectID != "" {
			httpx.Error(w, 400, "invalid_scope", "超级管理员不绑定城市、区划或主体。")
			return
		}
	} else if role == Regulator {
		if area == "" || geoarea.CityCodeForArea(area) != city {
			httpx.Error(w, 400, "invalid_scope", "所选区划不属于所选城市。")
			return
		}
	} else {
		if area != "" {
			httpx.Error(w, 400, "invalid_scope", "机构或运营者账号不应提交区划。")
			return
		}
		subjectID := strings.TrimSpace(input.SubjectID)
		if subjectID == "" {
			httpx.Error(w, 400, "invalid_subject", "请选择机构或运营单位。")
			return
		}
		var district, kind string
		err := s.db.QueryRow(r.Context(), `SELECT kind,COALESCE(district,'') FROM directory_parties
			WHERE id=$1 AND status='active' AND merged_into_id IS NULL`, subjectID).Scan(&kind, &district)
		if err != nil || kind != map[Role]string{OrgAdmin: "institution", Operator: "unit"}[role] ||
			geoarea.CityCodeForArea(district) != city {
			httpx.Error(w, 400, "invalid_subject", "所选机构或单位不属于所选城市。")
			return
		}
		input.SubjectID = subjectID
	}
	validUntil, _, err := adminValidity(input.ValidityMode, input.ValidUntil, time.Now())
	if err != nil {
		httpx.Error(w, 400, "invalid_validity", err.Error())
		return
	}
	password, err := temporaryPassword()
	if err != nil {
		httpx.Error(w, 503, "user_create_unavailable", "暂时无法生成临时密码。")
		return
	}
	actor, _ := Current(r.Context())
	id, err := provisionAccount(r.Context(), s.db, AccountInput{
		Username: input.Username, Name: input.Name, PersonKey: input.PersonKey,
		AreaCode: area, SubjectID: input.SubjectID, Role: role, Password: password,
		ValidUntil: validUntil,
	}, actor)
	if err != nil {
		if errors.Is(err, errAccountInput) {
			httpx.Error(w, 400, "invalid_user", "请核对用户名、姓名、人员编号和角色资料。")
		} else if errors.Is(err, errProvision) {
			httpx.Error(w, 409, "user_conflict", "用户名、人员编号或主体已经绑定账号。")
		} else {
			httpx.Error(w, 503, "user_create_unavailable", "暂时无法创建用户。")
		}
		return
	}
	s.record(r.Context(), actor, "account_provisioned", id)
	response := struct {
		ID                 string     `json:"id"`
		Username           string     `json:"username"`
		RoleCode           Role       `json:"roleCode"`
		CityCode           string     `json:"cityCode,omitempty"`
		AreaCode           string     `json:"areaCode,omitempty"`
		SubjectID          string     `json:"subjectId,omitempty"`
		ValidityMode       string     `json:"validityMode"`
		ValidUntil         *time.Time `json:"validUntil,omitempty"`
		TemporaryPassword  string     `json:"temporaryPassword"`
		MustChangePassword bool       `json:"mustChangePassword"`
		LoginPath          string     `json:"loginPath"`
	}{ID: id, Username: input.Username, RoleCode: role, CityCode: city, AreaCode: area,
		SubjectID: input.SubjectID, ValidityMode: "long_term", ValidUntil: validUntil,
		TemporaryPassword: password, MustChangePassword: true,
		LoginPath: adminLoginPath(city)}
	if validUntil != nil {
		response.ValidityMode = "fixed_term"
	}
	httpx.JSON(w, 201, response)
}

func (s *Service) adminUserUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var parsed pgtype.UUID
	if err := parsed.Scan(id); err != nil || !parsed.Valid {
		httpx.Error(w, 400, "invalid_user", "用户标识无效。")
		return
	}
	var input adminUserUpdateInput
	if httpx.Decode(w, r, &input) != nil || input.Enabled == nil && input.ValidityMode == nil {
		httpx.Error(w, 400, "invalid_input", "请选择启用状态或有效期设置。")
		return
	}
	actor, _ := Current(r.Context())
	var role Role
	var enabled bool
	var until pgtype.Timestamptz
	err := s.db.QueryRow(r.Context(), `
		SELECT role_code,enabled,valid_until FROM access_accounts WHERE id=$1`, parsed).Scan(&role, &enabled, &until)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, 404, "user_not_found", "用户不存在。")
		return
	}
	if err != nil {
		httpx.Error(w, 503, "user_update_unavailable", "暂时无法读取用户。")
		return
	}
	newEnabled := enabled
	if input.Enabled != nil {
		newEnabled = *input.Enabled
	}
	newUntil := until
	if input.ValidityMode != nil {
		rawUntil := ""
		if input.ValidUntil != nil {
			rawUntil = *input.ValidUntil
		}
		value, _, err := adminValidity(*input.ValidityMode, rawUntil, time.Now())
		if err != nil {
			httpx.Error(w, 400, "invalid_validity", err.Error())
			return
		}
		newUntil = pgtype.Timestamptz{}
		if value != nil {
			newUntil = pgtype.Timestamptz{Time: *value, Valid: true}
		}
	}
	if actor.ID == id && !newEnabled {
		httpx.Error(w, 400, "cannot_disable_self", "不能停用当前登录的超级管理员。")
		return
	}
	if role == SystemAdmin && (!newEnabled || newUntil.Valid && !newUntil.Time.After(time.Now())) {
		var others int
		if err := s.db.QueryRow(r.Context(), `
			SELECT count(*) FROM access_accounts
			WHERE role_code='ROLE_SYS_ADMIN' AND id<>$1 AND enabled
			  AND (valid_until IS NULL OR valid_until > statement_timestamp())`, parsed).Scan(&others); err != nil {
			httpx.Error(w, 503, "user_update_unavailable", "暂时无法核对超级管理员状态。")
			return
		}
		if others == 0 {
			httpx.Error(w, 400, "cannot_disable_last_admin", "至少需要保留一个启用的超级管理员。")
			return
		}
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		httpx.Error(w, 503, "user_update_unavailable", "暂时无法更新用户。")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err := tx.Exec(r.Context(), `UPDATE access_accounts SET enabled=$2,valid_until=$3 WHERE id=$1`, parsed, newEnabled, newUntil); err != nil {
		httpx.Error(w, 503, "user_update_unavailable", "暂时无法更新用户。")
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE access_sessions
		SET logout_at=COALESCE(logout_at,clock_timestamp()),
		    logout_reason=CASE WHEN logout_at IS NULL THEN 'account_changed' ELSE logout_reason END
		WHERE account_id=$1`, parsed); err != nil {
		httpx.Error(w, 503, "user_update_unavailable", "暂时无法更新用户会话。")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		httpx.Error(w, 503, "user_update_unavailable", "暂时无法更新用户。")
		return
	}
	if input.Enabled != nil && *input.Enabled != enabled {
		event := "account_disabled"
		if *input.Enabled {
			event = "account_enabled"
		}
		s.record(r.Context(), actor, event, id)
	}
	if input.ValidityMode != nil {
		s.record(r.Context(), actor, "account_validity_updated", id)
	}
	httpx.JSON(w, 200, struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
		Status  string `json:"status"`
	}{ID: id, Enabled: newEnabled, Status: adminStatus(newEnabled, func() *time.Time {
		if newUntil.Valid {
			t := newUntil.Time
			return &t
		}
		return nil
	}(), time.Now())})
}
