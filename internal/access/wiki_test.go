package access

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestWikiAccess 用途 核对只有维护人员可进入管理端，未登录请求必须由会话中间件拦截。
// 参数 t 为权限边界测试。
// 返回值 无，错误放行或角色映射错误时失败。
func TestWikiAccess(t *testing.T) {
	const path = "/knowledge-wiki/"
	for _, role := range []Role{Regulator, SystemAdmin, Operator, OrgAdmin, ""} {
		if allowed(Principal{Role: role}, path) != (role == Regulator || role == SystemAdmin) {
			t.Errorf("角色 %s 的知识维护权限不符", role)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	h := New(nil, Options{}).Protect(mux)
	for _, suffix := range []string{"manage", "app.js", "api/v1/session", "api/v1/management/clauses"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path+suffix, nil))
		if suffix == "manage" {
			if w.Code != 303 || w.Header().Get("Location") != "/login?redirect=%2Fknowledge-wiki%2Fmanage" {
				t.Fatal("未重定向到平台登录")
			}
			continue
		}
		if w.Code != 401 {
			t.Errorf("匿名访问 %s 返回 %d", suffix, w.Code)
		}
	}
}
