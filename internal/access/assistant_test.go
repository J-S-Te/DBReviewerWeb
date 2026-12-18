package access

import (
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
