package access

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestAssistantAccess 用途 验证仅运营者能通过填报服务路由，保持原始查询编码。
// 参数 t 为测试上下文。
// 返回值 无，角色越权、主体信息传往下游或新增通配授权时失败。
func TestAssistantAccess(t *testing.T) {
	const prefix = "/api/operator/filing-assistant/"
	actor := Principal{ID: "account", Role: Operator, Subject: "示例单位"}
	for _, pattern := range []string{"GET " + prefix + "guides", "POST " + prefix + "assist", "POST " + prefix + "validate", "POST " + prefix + "preflight", "POST " + prefix + "export", "POST " + prefix + "import", "POST " + prefix + "ocr", "POST " + prefix + "preview"} {
		for _, role := range []Role{SystemAdmin, Regulator, OrgAdmin, Operator} {
			if allowed(Principal{Role: role}, pattern) != (role == Operator) {
				t.Errorf("%s 权限错误 %s", role, pattern)
			}
		}
	}
	const q = "docType=filing%5Fform"
	r := httptest.NewRequest("GET", prefix+"guides?"+q, nil)
	if !bindSubject(r, actor, "GET "+prefix+"guides") || r.URL.RawQuery != q {
		t.Error("原始查询被修改")
	}
	r.URL.RawQuery = "organization=other"
	if bindSubject(r, actor, "GET "+prefix+"guides") || allowed(actor, "POST "+prefix+"unknown") {
		t.Error("未拦截越权访问")
	}
}

// TestAssistantTaskAccess 用途 验证任务持久化固定路由只允许具有单位主体的运营者，且分页参数不能改写归属。
// 参数 t 为测试上下文。
// 返回值 无，角色、主体、查询绑定或旧路由兼容性回归时失败。
func TestAssistantTaskAccess(t *testing.T) {
	const prefix = "/api/operator/filing-assistant"
	routes := []struct{ pattern, path string }{
		{AssistantSubmissionCheck, prefix + "/submission-checks"},
		{AssistantTasks, prefix + "/tasks"},
		{AssistantTaskCreate, prefix + "/tasks"},
		{AssistantTask, prefix + "/tasks/11111111-1111-4111-8111-111111111111"},
		{AssistantTaskSave, prefix + "/tasks/11111111-1111-4111-8111-111111111111/save"},
		{AssistantTaskVersions, prefix + "/tasks/11111111-1111-4111-8111-111111111111/versions"},
		{AssistantTaskVersion, prefix + "/tasks/11111111-1111-4111-8111-111111111111/versions/1"},
		{AssistantTaskRestore, prefix + "/tasks/11111111-1111-4111-8111-111111111111/restore"},
		{AssistantTaskPreflight, prefix + "/tasks/11111111-1111-4111-8111-111111111111/preflight"},
		{AssistantTaskExports, prefix + "/tasks/11111111-1111-4111-8111-111111111111/exports"},
		{AssistantTaskExportDownload, prefix + "/tasks/11111111-1111-4111-8111-111111111111/exports/22222222-2222-4222-8222-222222222222/download"},
		{AssistantTaskCheck, prefix + "/tasks/11111111-1111-4111-8111-111111111111/checks/22222222-2222-4222-8222-222222222222"},
		{AssistantTaskImportCreate, prefix + "/tasks/11111111-1111-4111-8111-111111111111/imports"},
		{AssistantTaskImportList, prefix + "/tasks/11111111-1111-4111-8111-111111111111/imports"},
		{AssistantTaskDeepCheckCreate, prefix + "/tasks/11111111-1111-4111-8111-111111111111/deep-checks"},
		{AssistantTaskDeepCheckList, prefix + "/tasks/11111111-1111-4111-8111-111111111111/deep-checks"},
		{AssistantTaskDeepCheck, prefix + "/tasks/11111111-1111-4111-8111-111111111111/deep-checks/22222222-2222-4222-8222-222222222222"},
		{AssistantTaskHandoffCreate, prefix + "/tasks/11111111-1111-4111-8111-111111111111/handoffs"},
		{AssistantTaskHandoff, prefix + "/tasks/11111111-1111-4111-8111-111111111111/handoffs/22222222-2222-4222-8222-222222222222"},
		{AssistantTaskFactConfirm, prefix + "/tasks/11111111-1111-4111-8111-111111111111/facts/confirm"},
		{AssistantTaskRefreshResourceVersion, prefix + "/tasks/11111111-1111-4111-8111-111111111111/refresh-resource-version"},
		{AssistantTaskGuidanceTurn, prefix + "/tasks/11111111-1111-4111-8111-111111111111/guidance/turn"},
		{AssistantTaskUnarchive, prefix + "/tasks/11111111-1111-4111-8111-111111111111/unarchive"},
		{AssistantTaskDeepCheckCompare, prefix + "/tasks/11111111-1111-4111-8111-111111111111/deep-checks/compare"},
		{AssistantTaskDeepCheckJobCreate, prefix + "/tasks/11111111-1111-4111-8111-111111111111/deep-check-jobs"},
		{AssistantTaskDeepCheckJobList, prefix + "/tasks/11111111-1111-4111-8111-111111111111/deep-check-jobs"},
		{AssistantTaskDeepCheckJob, prefix + "/tasks/11111111-1111-4111-8111-111111111111/deep-check-jobs/22222222-2222-4222-8222-222222222222"},
		{AssistantTaskDeepCheckJobCancel, prefix + "/tasks/11111111-1111-4111-8111-111111111111/deep-check-jobs/22222222-2222-4222-8222-222222222222/cancel"},
		{AssistantTaskFormalLinkCreate, prefix + "/tasks/11111111-1111-4111-8111-111111111111/formal-links"},
		{AssistantTaskFormalLinkList, prefix + "/tasks/11111111-1111-4111-8111-111111111111/formal-links"},
		{AssistantTaskImportJobCreate, prefix + "/tasks/11111111-1111-4111-8111-111111111111/import-jobs"},
		{AssistantTaskImportJobList, prefix + "/tasks/11111111-1111-4111-8111-111111111111/import-jobs"},
		{AssistantTaskImportJob, prefix + "/tasks/11111111-1111-4111-8111-111111111111/import-jobs/22222222-2222-4222-8222-222222222222"},
		{AssistantTaskImportJobCancel, prefix + "/tasks/11111111-1111-4111-8111-111111111111/import-jobs/22222222-2222-4222-8222-222222222222/cancel"},
		{AssistantTaskImport, prefix + "/tasks/11111111-1111-4111-8111-111111111111/imports/22222222-2222-4222-8222-222222222222"},
		{AssistantTaskImportOriginal, prefix + "/tasks/11111111-1111-4111-8111-111111111111/imports/22222222-2222-4222-8222-222222222222/original"},
		{AssistantTaskImportApply, prefix + "/tasks/11111111-1111-4111-8111-111111111111/imports/22222222-2222-4222-8222-222222222222/apply"},
		{AssistantTaskImportUndo, prefix + "/tasks/11111111-1111-4111-8111-111111111111/imports/22222222-2222-4222-8222-222222222222/undo"},
	}
	for _, route := range routes {
		for _, role := range []Role{SystemAdmin, Regulator, OrgAdmin, Operator, "ROLE_UNKNOWN"} {
			if allowed(Principal{Role: role}, route.pattern) != (role == Operator) {
				t.Errorf("%s 权限错误 %s", role, route.pattern)
			}
		}
		if !assistantPattern(route.pattern) || !assistantTaskPattern(route.pattern) {
			t.Errorf("未登记任务路由 %s", route.pattern)
		}
		request := httptest.NewRequest(http.MethodGet, route.path, nil)
		actor := Principal{ID: "account", Role: Operator, SubjectID: "unit-uuid"}
		if !bindSubject(request, actor, route.pattern) {
			t.Errorf("仅具单位 UUID 的运营者应可访问 %s", route.pattern)
		}
		for _, tc := range []struct {
			actor Principal
			want  bool
		}{
			{Principal{ID: "account", Role: Operator}, false},
			{Principal{ID: "account", Role: OrgAdmin, SubjectID: "unit-uuid", Subject: "示例单位"}, false},
			{Principal{ID: "account", Role: Operator, SubjectID: "unit-uuid", Subject: "示例单位"}, true},
		} {
			if bindSubject(httptest.NewRequest(http.MethodGet, route.path, nil), tc.actor, route.pattern) != tc.want {
				t.Errorf("%s 主体绑定错误 %+v", route.pattern, tc.actor)
			}
		}
		if route.pattern != AssistantTasks && route.pattern != AssistantTaskImportList && route.pattern != AssistantTaskDeepCheckList {
			for _, query := range []string{"?organization=other", "?cursor=x", "?limit=10", "?unitId=other"} {
				if bindSubject(httptest.NewRequest(http.MethodGet, route.path+query, nil), actor, route.pattern) {
					t.Errorf("%s 不应允许查询 %s", route.pattern, query)
				}
			}
		}
	}
	actor := Principal{ID: "account", Role: Operator, SubjectID: "unit-uuid"}
	const query = "cursor=abc&limit=10"
	list := httptest.NewRequest(http.MethodGet, prefix+"/tasks?"+query, nil)
	if !bindSubject(list, actor, AssistantTasks) || list.URL.RawQuery != query {
		t.Fatal("合法分页参数应原样保留")
	}
	for _, bad := range []string{"?organization=other", "?institution=other", "?unitId=other", "?unknown=x", "?limit=1&limit=2", "?cursor=a&cursor=b", "?limit=10&organization=other", "?%zz"} {
		if bindSubject(httptest.NewRequest(http.MethodGet, prefix+"/tasks"+bad, nil), actor, AssistantTasks) {
			t.Errorf("列表不应接受查询 %s", bad)
		}
	}
	importsList := httptest.NewRequest(http.MethodGet, prefix+"/tasks/11111111-1111-4111-8111-111111111111/imports?"+query, nil)
	if !bindSubject(importsList, actor, AssistantTaskImportList) || importsList.URL.RawQuery != query {
		t.Fatal("历史导入列表合法分页参数应原样保留")
	}
	for _, good := range []string{"?materialKind=filing_form", "?extractionStatus=ambiguous", "?adoptionStatus=never_applied", "?objectIndex=1", "?limit=10&materialKind=classification_report&extractionStatus=partial&adoptionStatus=undone&objectIndex=0&cursor=abc"} {
		if !bindSubject(httptest.NewRequest(http.MethodGet, prefix+"/tasks/11111111-1111-4111-8111-111111111111/imports"+good, nil), actor, AssistantTaskImportList) {
			t.Errorf("历史导入列表应允许筛选 %s", good)
		}
	}
	for _, bad := range []string{"?revision=1", "?owner=other", "?limit=1&limit=2", "?materialKind=filing_form&materialKind=filing_form", "?cursor=a&cursor=b", "?materialKind=", "?objectIndex=", "?limit=10&organization=other", "?%zz"} {
		if bindSubject(httptest.NewRequest(http.MethodGet, prefix+"/tasks/11111111-1111-4111-8111-111111111111/imports"+bad, nil), actor, AssistantTaskImportList) {
			t.Errorf("历史导入列表不应接受查询 %s", bad)
		}
	}
	deepList := httptest.NewRequest(http.MethodGet, prefix+"/tasks/11111111-1111-4111-8111-111111111111/deep-checks?"+query, nil)
	if !bindSubject(deepList, actor, AssistantTaskDeepCheckList) || deepList.URL.RawQuery != query {
		t.Fatal("深度自查历史列表合法分页参数应原样保留")
	}
	for _, bad := range []string{"?status=complete", "?revision=1", "?limit=1&limit=2", "?cursor=a&cursor=b", "?limit=10&organization=other", "?%zz"} {
		if bindSubject(httptest.NewRequest(http.MethodGet, prefix+"/tasks/11111111-1111-4111-8111-111111111111/deep-checks"+bad, nil), actor, AssistantTaskDeepCheckList) {
			t.Errorf("深度自查历史列表不应接受查询 %s", bad)
		}
	}
	if !allowed(actor, AssistantTasks) || !allowed(actor, AssistantTaskImportList) || !allowed(actor, AssistantTaskDeepCheckList) || allowed(actor, "POST "+prefix+"/tasks/unknown") {
		t.Fatal("任务路由应精确匹配，不能泛化授权")
	}
	// 旧八个操作保持原行为：仍要求 Subject 显示主体，不能用新任务主体规则放宽。
	old := Principal{Role: Operator, Subject: "示例单位"}
	if !bindSubject(httptest.NewRequest(http.MethodGet, prefix+"/guides", nil), old, AssistantGuides) {
		t.Fatal("旧指引路由兼容性被破坏")
	}
	if bindSubject(httptest.NewRequest(http.MethodGet, prefix+"/guides", nil), actor, AssistantGuides) {
		t.Fatal("旧路由不应放宽为仅 SubjectID")
	}
}

// TestAssistantKnowledgeScope 用途 校验知识接口只接受有单位的运营者及无查询参数的请求。
// 参数 t 为权限测试上下文。
// 返回值 无，任何越权、主体替换或合法账号被拒时失败。
func TestAssistantKnowledgeScope(t *testing.T) {
	const root = "/api/operator/filing-assistant/knowledge/"
	operator := Principal{ID: "account", Role: Operator, SubjectID: "unit"}
	for _, route := range []struct{ method, path string }{
		{"GET", "filing-topics"}, {"POST", "answers"}, {"GET", "citations/{id}"}, {"POST", "feedback"},
	} {
		pattern := route.method + " " + root + route.path
		request := httptest.NewRequest(route.method, root+route.path, nil)
		if !allowed(operator, pattern) || !bindSubject(request, operator, pattern) {
			t.Errorf("有效运营者应能访问 %s", pattern)
		}
		for _, role := range []Role{SystemAdmin, Regulator, OrgAdmin, "ROLE_UNKNOWN"} {
			if allowed(Principal{ID: "account", Role: role, SubjectID: "unit"}, pattern) {
				t.Errorf("%s 越权访问 %s", role, pattern)
			}
		}
		for _, actor := range []Principal{
			{ID: "account", Role: Operator, Subject: "仅有显示名称"},
			{Role: Operator, SubjectID: "unit"},
		} {
			if bindSubject(request, actor, pattern) {
				t.Errorf("主体信息缺失仍能访问 %s", pattern)
			}
		}
		for _, query := range []string{"?unitId=foreign", "?mode=model", "?operator=other"} {
			r := httptest.NewRequest(route.method, root+route.path+query, nil)
			if bindSubject(r, operator, pattern) {
				t.Errorf("%s 不应接受 %s", pattern, query)
			}
		}
	}
	if allowed(operator, "GET "+root+"feedback") || allowed(operator, "POST "+root+"search") {
		t.Error("知识服务不得通配授权")
	}
}
