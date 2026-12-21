package knowledge

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestWikiManagement 用途 验证代理只读白名单、凭据隔离和写入请求标识。
// 参数 t 为回环服务测试。
// 返回值 无，代理越权或凭据透传时失败。
func TestWikiManagement(t *testing.T) {
	key := strings.Repeat("b", 64)
	operator := strings.Repeat("a", 64)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key || r.Header.Get("Cookie") != "" ||
			r.Header.Get("X-KW-Role") != "" || r.Header.Get("X-KW-Account") != "" ||
			r.Header.Get("X-KW-Operator") != "" {
			t.Error("浏览器请求头越过代理边界")
		}
		w.Header().Set("Set-Cookie", "other=value")
		if r.URL.Path == "/api/v1/redirect" {
			http.Redirect(w, r, "/outside", 302)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer upstream.Close()
	for _, invalid := range []string{"short", operator} {
		if _, err := NewWikiManagement(upstream.URL, invalid, operator); err == nil {
			t.Fatal("接受错误凭据")
		}
	}
	if _, err := NewWikiManagement("http://example.invalid:18770", key, operator); err == nil {
		t.Fatal("接受外部目标")
	}
	h, err := NewWikiManagement(upstream.URL, key, operator)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/manage?platform", 200}, {"GET", "/healthz", 404}, {"GET", "/api/v1/redirect", 502},
		{"POST", "/api/v1/sources", 403}, {"POST", "/app.js", 405}, {"GET", "/management.js", 200},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		for _, name := range []string{"Authorization", "Cookie", "X-KW-Role", "X-KW-Account", "X-KW-Operator"} {
			r.Header.Set(name, "foreign")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("%s 响应 %d", tc.path, w.Code)
		}
	}
}
