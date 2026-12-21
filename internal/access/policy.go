package access

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type Role string

const (
	SystemAdmin Role = "ROLE_SYS_ADMIN"
	Regulator   Role = "ROLE_REGULATOR"
	OrgAdmin    Role = "ROLE_ORG_ADMIN"
	Operator    Role = "ROLE_OPERATOR"
)

type Principal struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Role            Role      `json:"roleCode"`
	AreaCode        string    `json:"areaCode,omitempty"`
	CityCode        string    `json:"cityCode,omitempty"`
	SubjectID       string    `json:"subjectId,omitempty"`
	Subject         string    `json:"subjectName,omitempty"`
	MustChange      bool      `json:"mustChangePassword"`
	SubjectDistrict string    `json:"-"`
	SessionID       string    `json:"-"`
	LoginAt         time.Time `json:"-"`
}

type principalKey struct{}

// Current 从已验证的会话上下文读取账号身份。
// 参数 ctx 为业务请求上下文。
// 返回值 可信身份以及会话是否已由权限网关验证。
func Current(ctx context.Context) (Principal, bool) {
	value, ok := ctx.Value(principalKey{}).(Principal)
	return value, ok
}

const aiReviewContextPattern = "GET /api/v1/ai-review/context"
const ScreenWatermarkPath = "/api/v1/screen-watermark"
const reportAuditRoute = "/reports/{id}/review-actions"
const reportAuditPattern = "POST /api/v1" + reportAuditRoute
const reportAuditPermission = "admin.grade.report.audit"

const (
	knowledgeEditPermission      = "admin.agent.kb.edit"
	monitorRuleConfigPermission  = "admin.monitor.rule.config"
	caseEditPermission           = "admin.grade.case.edit"
	filingAuditPermission        = "admin.grade.filing.audit"
	userManagementEditPermission = "admin.sys.user.edit"
)

// isAIReviewPattern 仅匹配固定的审核入口、任务及结果接口。
func isAIReviewPattern(pattern string) bool {
	switch pattern {
	case aiReviewContextPattern, "GET /api/v1/reports/{id}/attachments/{attachmentId}/pdf-stream",
		"GET /api/v1/ai-review/uploads", "GET /api/v1/ai-review/uploads/{id}", "GET /api/v1/ai-review/uploads/{id}/pdf",
		"GET /api/v1/reports/{id}/ai-review/runs/latest",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/page-view", "GET /review/{$}", "GET /review/{asset...}", "GET /review",
		"GET /api/v1/ai-review/capabilities",
		"GET /api/v1/reports/{id}/ai-review/runs", "POST /api/v1/reports/{id}/ai-review/runs",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}",
		"POST /api/v1/reports/{id}/ai-review/runs/{runId}/cancel",
		"POST /api/v1/reports/{id}/ai-review/runs/{runId}/decisions",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/result",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/findings",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/checks",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/gaps",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/evidence/{sourceId}",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/original",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/markdown",
		"GET /api/v1/reports/{id}/ai-review/runs/{runId}/events":
		return true
	default:
		return false
	}
}

const directoryOptions = "/api/v1/directory/options"

// allowed 用途 按实际匹配的服务端路由与方法判断角色授权。
// 参数 actor 为当前会话身份，pattern 为 ServeMux 解析的路由模式。
// 返回值 当前角色能进入该业务路由时为真。
func allowed(actor Principal, pattern string) bool {
	role := actor.Role
	if assistantPattern(pattern) {
		return role == Operator
	}
	if _, path, ok := strings.Cut(pattern, " "); ok && strings.HasPrefix(path, "/api/v1/admin/dataset/") {
		return role == SystemAdmin
	}
	switch pattern {
	case WikiPrefix:
		return !actor.MustChange && (role == Regulator || role == SystemAdmin) &&
			slices.Contains(view(actor).Permissions, knowledgeEditPermission)
	case "POST /api/filings/{id}/reviews/batch-confirm":
		return role == SystemAdmin || role == Regulator
	case "GET /api/v1/admin/benchmark-samples", "GET /api/v1/admin/benchmark-samples/export":
		return role == SystemAdmin
	case "GET " + ScreenWatermarkPath:
		return role == SystemAdmin || role == Regulator || role == OrgAdmin || role == Operator
	case "PUT " + ScreenWatermarkPath:
		return role == SystemAdmin || role == Regulator
	}
	if pattern == "POST /api/v1/ai-review/uploads" {
		return role == SystemAdmin || role == Regulator
	}
	if isAIReviewPattern(pattern) {
		pattern = reportAuditPattern
	}
	if pattern == institutionAccountPattern {
		return role == SystemAdmin || role == Regulator
	}
	if pattern == "GET "+adminUsersPattern || pattern == "POST "+adminUsersPattern ||
		pattern == "PATCH "+adminUsersPattern+"/{id}" || pattern == "GET "+adminUserOptionsPattern {
		return role == SystemAdmin
	}
	if pattern == registrationListPattern || pattern == registrationReviewPattern {
		return role == SystemAdmin || role == Regulator
	}
	method, path, ok := strings.Cut(pattern, " ")
	if !ok || !strings.HasPrefix(path, "/api/v1/") {
		return false
	}
	if path == directoryOptions {
		return method == "GET" && (role == SystemAdmin || role == Regulator || role == OrgAdmin || role == Operator)
	}
	switch {
	case strings.HasPrefix(path, "/api/v1/institution/"):
		if strings.HasSuffix(path, "/review-actions") {
			return role == OrgAdmin && (path == "/api/v1/institution/filings/{id}/review-actions" ||
				path == "/api/v1/institution/filing-applications/{id}/review-actions")
		}
		return role == OrgAdmin
	case strings.HasPrefix(path, "/api/v1/operator/"):
		return role == Operator
	case role == SystemAdmin:
		return true
	case role == Regulator:
		// 监管员的角色能力与系统管理员一致；业务数据范围仍由辖区过滤兜底。
		return true
	default:
		return false
	}
}

// bindSubject 用途 将已认证的主体名称绑定到迁移前已实现数据隔离的接口。
// 参数 r 为待处理的请求，actor 为当前账号，pattern 为匹配接口。
// 返回值 请求范围与可信主体一致或已从会话自动补齐时为真。
func bindSubject(r *http.Request, actor Principal, pattern string) bool {
	if assistantKnowledgePattern(pattern) {
		return actor.Role == Operator && strings.TrimSpace(actor.ID) != "" &&
			strings.TrimSpace(actor.SubjectID) != "" && r.URL.RawQuery == ""
	}
	if actor.Role != OrgAdmin && actor.Role != Operator {
		return true
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return false
	}
	if assistantTaskPattern(pattern) {
		if actor.Role != Operator || strings.TrimSpace(actor.SubjectID) == "" {
			return false
		}
		if pattern == AssistantTasks || pattern == AssistantTaskDeepCheckList {
			// 任务/深度自查列表只允许分页参数；主体必须来自会话，不能由查询改写。
			for name, values := range query {
				if (name != "cursor" && name != "limit") || len(values) != 1 {
					return false
				}
			}
			return true
		}
		if pattern == AssistantTaskImportList {
			// 导入历史额外允许最小服务端筛选集合；每名只能一个非空值，具体枚举/游标绑定由处理器校验。
			for name, values := range query {
				switch name {
				case "cursor", "limit", "materialKind", "extractionStatus", "adoptionStatus", "objectIndex":
				default:
					return false
				}
				if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
					return false
				}
			}
			return true
		}
		return len(query) == 0
	}
	if actor.Subject == "" {
		return false
	}
	key, other := "institution", "organization"
	if actor.Role == Operator {
		key, other = other, key
	}
	if query.Has(other) || query.Has(key) &&
		(len(query[key]) != 1 || query.Get(key) != actor.Subject) {
		return false
	}
	if assistantPattern(pattern) {
		// 填报服务只认文档查询参数，禁止下传用户控制的单位名。
		return actor.Role == Operator && !query.Has(key)
	}
	if pattern == "GET "+directoryOptions && actor.Role == Operator {
		return !query.Has(key) && len(query["kind"]) == 1 && query.Get("kind") == "institution"
	}
	if actor.Role == OrgAdmin && query.Get("review") == "assigned" {
		return pattern == "GET /api/v1/institution/filings" ||
			pattern == "GET /api/v1/institution/filing-applications"
	}
	query.Set(key, actor.Subject)
	r.URL.RawQuery = query.Encode()
	return true
}

// WikiPrefix 指定需要登录且有知识编辑权限的同源入口。
const WikiPrefix = "/knowledge-wiki/"

// 用途 仅在本节点已配置同机知识服务且账号可维护时返回入口。
// 参数 actor 为平台当前会话对应的人员。
// 返回值 包含可用功能的会话视图。
func (s *Service) sessionView(actor Principal) sessionView {
	data := view(actor)
	data.WikiManagement = s.options.WikiManagement != nil && allowed(actor, WikiPrefix)
	return data
}

type sessionView struct {
	WikiManagement bool `json:"wikiManagement,omitempty"`
	Principal
	Portal      string         `json:"portal"`
	DataScope   string         `json:"dataScope"`
	Home        string         `json:"home"`
	Pages       []string       `json:"pages"`
	Menu        []string       `json:"menu"`
	Permissions []string       `json:"permissions"`
	Dashboard   *dashboardArea `json:"dashboardArea,omitempty"`
}

// businessPermissionCodes 返回业务角色共享的操作码；用户管理仍为平台超级管理员专属，
// 不能把 admin.sys.user.edit 作为通用业务码下发，否则权限码会宣称一个未开放的页面。
// 系统管理员在此清单外额外获得 userManagementEditPermission。
// 参数 无。
// 返回值 新的权限码切片，调用方修改不会影响其他账号。
func businessPermissionCodes() []string {
	return []string{knowledgeEditPermission, monitorRuleConfigPermission,
		caseEditPermission, filingAuditPermission, registrationPermission}
}

// view 用途 提供当前角色可用的数据范围、页面、菜单和操作权限。
// 参数 actor 为已验证的账号信息。
// 返回值 三端路由守卫与导航可直接使用的会话权限视图。
func view(actor Principal) sessionView {
	data := sessionView{Principal: actor, Portal: "admin", DataScope: "ALL", Home: "/",
		Permissions: []string{}}
	switch actor.Role {
	case SystemAdmin:
		data.Menu = []string{"home", "grade", "archive", "monitor", "agent", "screen", "system"}
		data.Pages = []string{"/", "/flow", "/filings", "/filing-applications", "/filing-material-policy",
			"/implementations", "/reports", "/remediations", "/hazards", "/archives", "/alerts",
			"/supervisions", "/material-expiries", "/assessment-dues", "/monitor/publications",
			"/knowledge", "/dashboard", "/audit", "/workday-calendar", "/tag-catalog", "/institution-accounts",
			"/operator-registrations", "/screen-watermark", "/system/users", "/system/benchmark-samples", "/system/dataset"}
		data.Permissions = append(businessPermissionCodes(), userManagementEditPermission)
	case Regulator:
		data.DataScope, data.Home = "AREA", "/filings"
		data.Menu = []string{"home", "grade", "archive", "monitor", "agent", "system"}
		data.Pages = []string{"/", "/flow", "/filings", "/filing-applications", "/filing-material-policy",
			"/implementations", "/reports", "/remediations", "/hazards", "/archives",
			"/archives/directory", "/archives/systems", "/alerts", "/supervisions",
			"/material-expiries", "/assessment-dues", "/monitor/publications", "/knowledge",
			"/dashboard", "/audit", "/workday-calendar", "/tag-catalog",
			"/operator-registrations", "/screen-watermark", "/institution-accounts"}
		if data.Dashboard = quzhouDashboard(actor.AreaCode); data.Dashboard != nil {
			data.Menu = append(data.Menu, "screen")
		}
		data.Permissions = businessPermissionCodes()
	case OrgAdmin:
		data = scopedView(data, "institution", "ORG", []string{"workbench", "filings", "implementations",
			"reports", "hazards", "directory", "publications", "alerts", "feedback"},
			[]string{"filing-applications", "material-expiries", "assessment-dues"})
	case Operator:
		data = scopedView(data, "operator", "UNIT", []string{"workbench", "workbench/filing-assistant", "filings",
			"hazards", "remediations", "assessment-history", "supervisions", "feedback", "alerts",
			"publications"}, []string{"filing-applications", "material-expiries", "assessment-dues"})
	}
	if allowed(actor, reportAuditPattern) {
		data.Menu = append(data.Menu, "ai-review")
		data.Pages = append(data.Pages, "/review")
		data.Permissions = append(data.Permissions, reportAuditPermission, "admin.ai-review.view")
	}
	return data
}

// scopedView 生成主体端的首页及有权进入的办事页面。
// 参数 data 为会话视图，portal、scope 为办理端及范围，menu、extra 为导航和关联页。
// 返回值 当前主体端的完整导航权限。
func scopedView(data sessionView, portal, scope string, menu, extra []string) sessionView {
	data.Portal, data.DataScope, data.Home = portal, scope, "/"+portal+"/workbench"
	data.Menu = menu
	for _, key := range append(append([]string{}, menu...), extra...) {
		data.Pages = append(data.Pages, "/"+portal+"/"+key)
	}
	return data
}
