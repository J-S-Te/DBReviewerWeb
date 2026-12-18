package operator

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"grade-business/internal/access"
)

const prefix = "/api/operator/filing-assistant/"
const consentHeader = "X-Authorize-External-Processing"

// 用途 为受保护路由组构造单次前端请求，故意携带不应下传的浏览器信息。
// 参数 proxy 为待测代理，route 是相对接口名，consent 是授权头列表。
// 返回值 代理实际返回的响应记录。
func perform(proxy *AssistantProxy, route string, consent ...string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	proxy.Register(mux)
	method := "POST"
	if strings.HasPrefix(route, "guides") || strings.HasPrefix(route, "resources") {
		method = "GET"
	}
	req := httptest.NewRequest(method, prefix+route, strings.NewReader(`{"fieldId":"当前空"}`))
	req.Header.Set("Authorization", "Bearer browser")
	req.Header.Set("Cookie", "session=private")
	req.Header.Set("Content-Type", "application/json")
	for _, v := range consent {
		req.Header.Add(consentHeader, v)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

// TestDisabled 用途 检查未配置及不安全配置只影响填报接口。
// 参数 t 为测试上下文。
// 返回值 无，错误状态或提示不符合约定时失败。
func TestDisabled(t *testing.T) {
	for _, config := range [][2]string{{"", ""}, {"http://127.0.0.1", ""}, {"file:///tmp/config", "token"}, {"https://user@example.org", "token"}} {
		w := perform(NewAssistantProxy(config[0], config[1]), "guides")
		if w.Code != 503 || strings.TrimSpace(w.Body.String()) != `{"error":"备案填报智能体服务未启用"}` {
			t.Fatalf("响应错误 %d %s", w.Code, w.Body)
		}
	}
}

// TestProxy 用途 验证填报路径、查询字符串、服务令牌、请求隔离与响应字节。
// 参数 t 为测试上下文。
// 返回值 无，下传了会话、遗漏授权或修改响应时失败。
func TestProxy(t *testing.T) {
	for _, tc := range []struct {
		route, target, content, body string
		status                       int
	}{
		{"guides?docType=filing%5Fform", "/v1/guides?docType=filing%5Fform", "application/json", `[{"fieldId":"字段"}]`, 200},
		{"resources", "/v1/resources", "application/json", `{"resourceVersion":"rv1-test"}`, 200},
		{"validate", "/v1/fields/validate", "application/json; charset=utf-8", `{"error":{"code":"invalid_json"}}`, 400},
		{"assist", "/v1/fields/assist", "application/json", `{"pass":true}`, 200},
		{"preflight", "/v1/documents/preflight", "application/json", `{"checkedCount":212,"issues":[]}`, 200},
		{"import", "/v1/documents/import", "application/json", `{"fieldValues":{}}`, 200},
		{"ocr", "/v1/documents/ocr", "application/json", `{"text":"示例"}`, 200},
		{"preview?kind=doc", "/v1/documents/preview?kind=doc", "application/pdf", "%PDF-1.7", 200},
		{"export", "/v1/documents/export", "application/zip", "PK\x03\x04\x00\xff\x10", 200},
	} {
		t.Run(tc.route, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != tc.target || r.Header.Get("Authorization") != "Bearer internal" || r.Header.Get("Cookie") != "" {
					t.Error("下游路由或鉴权不正确")
				}
				if (r.Header.Get(consentHeader) == "true") != (tc.route == "assist") {
					t.Error("外发授权范围错误")
				}
				b, err := io.ReadAll(r.Body)
				if err != nil || r.Method == "POST" && string(b) != `{"fieldId":"当前空"}` || r.Method == "GET" && len(b) != 0 {
					t.Error("请求体错误")
				}
				w.Header().Set("Content-Type", tc.content)
				w.Header().Set("Set-Cookie", "unexpected")
				if tc.route == "export" {
					w.Header().Set("Content-Disposition", "attachment; filename=materials.zip")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer up.Close()
			p := NewAssistantProxy(up.URL+"/", "internal")
			if p.client.Timeout != 45*time.Second {
				t.Fatal("超时配置错误")
			}
			w := perform(p, tc.route, "true")
			if w.Code != tc.status || w.Header().Get("Content-Type") != tc.content || !bytes.Equal(w.Body.Bytes(), []byte(tc.body)) || w.Header().Get("Set-Cookie") != "" {
				t.Errorf("透传错误 %d %s", w.Code, w.Body)
			}
			if tc.route == "export" && w.Header().Get("Content-Disposition") != "attachment; filename=materials.zip" {
				t.Error("缺少附件头")
			}
		})
	}
}

// TestConsentAndRedirect 用途 验证授权默认拒绝，重定向不能转发用户文本或凭据。
// 参数 t 为测试上下文。
// 返回值 无，未授权或重定向触发外发时失败。
func TestConsentAndRedirect(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/guides" {
			t.Error("到达了非预期下游")
		}
		http.Redirect(w, r, "/redirect", 307)
	}))
	defer up.Close()
	p := NewAssistantProxy(up.URL, "internal")
	for _, values := range [][]string{nil, {"false"}, {"1"}, {"true", "true"}} {
		if w := perform(p, "assist", values...); w.Code != 403 {
			t.Errorf("应拒绝外发 %d", w.Code)
		}
	}
	w := perform(p, "guides")
	if w.Code != 307 || w.Header().Get("Location") != "" {
		t.Error("重定向越界")
	}
	if w := perform(p, "export/extra"); w.Code != 404 {
		t.Error("路由越界")
	}
}

// TestUnauthenticated 用途 确认平台先校验会话，访客不能探测服务配置或调用模型。
// 参数 t 为测试上下文。
// 返回值 无，任一操作未触发会话门禁时失败。
func TestUnauthenticated(t *testing.T) {
	mux := http.NewServeMux()
	NewAssistantProxy("", "").Register(mux)
	protected := access.New(nil).Protect(mux)
	for _, route := range []string{"guides", "resources", "validate", "assist", "export"} {
		method := http.MethodPost
		if route == "guides" || route == "resources" {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, prefix+route, nil)
		req.Header.Set(consentHeader, "true")
		w := httptest.NewRecorder()
		protected.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s 未拒绝匿名请求，状态码 %d", route, w.Code)
		}
	}
}

// TestAssistantProofLimit 用途 仅给导出开放两张证明图的容量，保留普通请求边界。
// 参数 t 为代理测试上下文。
// 返回值 无，预检放宽或导出超过限制未被拒绝时失败。
func TestAssistantProofLimit(t *testing.T) {
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer destination.Close()
	mux := http.NewServeMux()
	NewAssistantProxy(destination.URL, "fixture").Register(mux)
	for _, tc := range []struct {
		route   string
		n, code int
	}{
		{"export", 2 << 20, 200}, {"export", 4<<20 + 1, 413}, {"preflight", 1<<20 + 1, 413},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", prefix+tc.route, strings.NewReader(strings.Repeat("a", tc.n)))
		mux.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("%s %d 字节返回 %d", tc.route, tc.n, w.Code)
		}
	}
}
