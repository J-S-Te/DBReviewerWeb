package operator

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	"grade-business/internal/access"
)

const (
	wikiToken    = "abababababababababababababababababababababababababababababababab"
	wikiPath     = prefix + "knowledge/"
	wikiID       = "11111111-1111-4111-8111-111111111111"
	wikiQuestion = `{"operationId":"question-1","question":"如何填写？","fieldId":"form_t6_07_records"}`
	wikiFeedback = `{"operationId":"feedback-1","kind":"outdated","detail":"版本需核对",` +
		`"pageKey":"records","revision":1,"clauseId":"` + wikiID + `","releaseId":"` + wikiID + `"}`
)

// 用途 以隔离的回环服务代替知识库，只替换平台数据库会话读取。
// 参数 t 为测试上下文，upstream 为知识服务的应答逻辑。
// 返回值 使用测试账号及单位的真实知识客户端。
func testFilingWiki(t *testing.T, upstream http.HandlerFunc) *FilingWiki {
	t.Helper()
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	client, err := NewFilingWiki(server.URL, wikiToken)
	if err != nil {
		t.Fatal(err)
	}
	client.principal = func(context.Context) (access.Principal, bool) {
		return access.Principal{ID: "account", SubjectID: "unit", Role: access.Operator}, true
	}
	return client
}

// TestFilingWikiOpenAPI 用途 确保平台公开的知识请求字段与服务端闭合输入一致。
// 参数 t 为读取并解析接口契约的测试上下文。
// 返回值 无，遗漏入参、暴露额外字段或允许任意附加字段时失败。
func TestFilingWikiOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]any `yaml:"properties"`
				Additional *bool          `yaml:"additionalProperties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for name, input := range map[string]any{
		"FilingKnowledgeQuestion": wikiQuestionInput{},
		"FilingKnowledgeFeedback": wikiFeedbackInput{},
	} {
		fields := reflect.TypeOf(input)
		schema := doc.Components.Schemas[name]
		if schema.Additional == nil || *schema.Additional || len(schema.Properties) != fields.NumField() {
			t.Errorf("%s 未按请求字段限制公开契约", name)
			continue
		}
		for i := 0; i < fields.NumField(); i++ {
			key, _, _ := strings.Cut(fields.Field(i).Tag.Get("json"), ",")
			if _, ok := schema.Properties[key]; !ok {
				t.Errorf("%s 缺少请求字段 %s", name, key)
			}
		}
	}
}

// 用途 通过平台注册的知识路由模拟携带身份伪造头的前端请求。
// 参数 client 为知识客户端，path 为相对路径，body 为请求正文。
// 返回值 平台返回的 HTTP 状态、响应头和正文。
func wikiRequest(client *FilingWiki, path, body string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	client.Register(mux)
	method := http.MethodPost
	if strings.HasPrefix(path, "citations/") || path == "filing-topics" {
		method = http.MethodGet
	}
	r := httptest.NewRequest(method, wikiPath+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cookie", "platform-session=private")
	r.Header.Set("Authorization", "Bearer browser")
	r.Header.Set("X-KW-Operator", "foreign")
	r.Header.Set(consentHeader, "true")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

// TestFilingWikiRoutes 用途 核对固定下游路径、最小请求、身份头及不缓存的原样响应。
// 参数 t 为代理契约测试上下文。
// 返回值 无，转发浏览器信息、错误操作或改变响应时失败。
func TestFilingWikiRoutes(t *testing.T) {
	const expected = "f18d266ef11a9e7c3b0ad68cb90b3ac3cbb56277882ae79ff2ded8654cbad090"
	const answer = `{"answerId":"` + wikiID + `","modelStatus":"local","status":"insufficient",` +
		`"applicability":"unverified","catalogVersion":"v1","missing":["需核对"],"facts":[],` +
		`"answer":"","tokens":null,"citations":[]}`
	const citation = `{"id":"` + wikiID + `","quote":"原文","key":"records","revision":1,` +
		`"title":"示例","label":"S1","sourceId":"` + wikiID + `","sourceVersion":1,` +
		`"clauseId":"` + wikiID + `","locator":"示例页","number":"1","digest":"示例摘要",` +
		`"knowledgeReleaseId":"` + wikiID + `","catalogVersion":"v1"}`
	const receipt = `{"feedbackId":"` + wikiID + `","state":"new","version":1}`
	for _, tc := range []struct {
		method, path, input, output string
		status                      int
	}{
		{"GET", "filing-topics", "", `{"items":[],"catalogVersion":"2026.5"}`, 200},
		{"POST", "answers", wikiQuestion, answer, 200},
		{"GET", "citations/" + wikiID, "", citation, 200},
		{"POST", "feedback", wikiFeedback, receipt, 201},
	} {
		t.Run(tc.path, func(t *testing.T) {
			client := testFilingWiki(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != "/api/v1/wiki/"+tc.path || r.Method != tc.method ||
					r.Header.Get("Authorization") != "Bearer "+wikiToken ||
					r.Header.Get("X-KW-Operator") != expected || r.Header.Get("Cookie") != "" ||
					r.Header.Get(consentHeader) != "" {
					t.Error("下游地址、身份或请求头隔离错误")
				}
				checkWikiBody(t, r, tc.input)
				w.Header().Set("Set-Cookie", "private=test")
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.output)
			})
			w := wikiRequest(client, tc.path, tc.input)
			if w.Code != tc.status || w.Body.String() != tc.output ||
				w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Set-Cookie") != "" {
				t.Errorf("知识响应不符合预期，状态码 %d", w.Code)
			}
		})
	}
}

// TestFilingWikiOwner 用途 验证切换账号或单位后不能沿用原来的引用身份。
// 参数 t 为运营者隔离测试上下文。
// 返回值 无，身份未变化或错误回显内部消息时失败。
func TestFilingWikiOwner(t *testing.T) {
	for _, tc := range []struct{ account, unit, expected string }{
		{"account2", "unit", "c5c2e3a1cad4b22243ca0855c765e4b9140e662ffed26d044a86ee925ff39922"},
		{"account", "other", "6c1026c08039f6596e265c9eceeae98b0b4b006589ebfe89c55b8cc4b9be4a5e"},
	} {
		client := testFilingWiki(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-KW-Operator") != tc.expected {
				t.Error("未使用与账号及单位绑定的身份")
			}
			http.Error(w, "private", 404)
		})
		client.principal = func(context.Context) (access.Principal, bool) {
			return access.Principal{ID: tc.account, SubjectID: tc.unit, Role: access.Operator}, true
		}
		w := wikiRequest(client, "citations/"+wikiID, "")
		if w.Code != 404 || strings.Contains(w.Body.String(), "private") {
			t.Error("应隐藏其他账号和单位的引用信息")
		}
	}
}

// 用途 验证只有提问新增服务端限定的业务范围和本地模式。
// 参数 t 为测试上下文，r 为下游请求，input 为对应前端有效输入。
// 返回值 无，正文多传、缺失或请求格式错误时失败。
func checkWikiBody(t *testing.T, r *http.Request, input string) {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil || input == "" && len(body) != 0 {
		t.Error("读取失败或引用接口收到正文")
		return
	}
	if input == "" {
		return
	}
	var want, got map[string]any
	if r.Header.Get("Content-Type") != "application/json" ||
		json.Unmarshal([]byte(input), &want) != nil || json.Unmarshal(body, &got) != nil {
		t.Error("下游请求不是预期 JSON")
		return
	}
	if input == wikiQuestion {
		want["action"] = "filing"
		want["mode"] = "local"
	}
	if !reflect.DeepEqual(got, want) {
		t.Error("请求内容或本地模式不符合约定")
	}
}

// TestFilingWikiRejectsInvalidInputs 用途 阻止操作号越界、模型调用、业务材料和非授权定位。
// 参数 t 为请求边界测试上下文。
// 返回值 无，非法字段、请求体或路径被转发时失败。
func TestFilingWikiRejectsInvalidInputs(t *testing.T) {
	client := testFilingWiki(t, func(http.ResponseWriter, *http.Request) { t.Error("非法请求到达知识库") })
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"filing-topics", `{"draft":"不应传入"}`, 400},
		{"answers", `{"operationId":"short","question":"问"}`, 400},
		{"answers", `{"operationId":"question-1","fieldId":"form_t6_07_records"}`, 400},
		{"answers", strings.Replace(wikiQuestion, "如何填写？", strings.Repeat("答", 501), 1), 400},
		{"answers", strings.Replace(wikiQuestion, "如何填写？", `第一行\n第二行`, 1), 400},
		{"answers", strings.Replace(wikiQuestion, "form_t6_07_records", strings.Repeat("a", 161), 1), 400},
		{"answers", wikiQuestion + "{}", 400},
		{"answers", strings.Repeat(" ", 12<<10) + wikiQuestion, 413},
		{"feedback", strings.Replace(wikiFeedback, "outdated", "review", 1), 400},
		{"feedback", strings.Replace(wikiFeedback, wikiID, "bad-id", 1), 400},
		{"feedback", strings.Replace(wikiFeedback, "版本需核对", strings.Repeat("文", 501), 1), 400},
		{"feedback", strings.Replace(wikiFeedback, `"pageKey":"records",`, "", 1), 400},
		{"feedback", strings.Replace(wikiFeedback, `"revision":1`, `"revision":1000001`, 1), 400},
		{"feedback", strings.Replace(wikiFeedback, "pageKey", "checkpoint", 1), 400},
		{"citations/bad-id", "", 404},
		{"citations/%2Fother", "", 404},
		{"citations/" + wikiID, wikiQuestion, 400},
		{"search", wikiQuestion, 404},
	} {
		if w := wikiRequest(client, tc.path, tc.body); w.Code != tc.status {
			t.Errorf("%s 返回 %d，期望 %d", tc.path, w.Code, tc.status)
		}
	}
	for _, field := range []string{
		"mode", "action", "allowExternal", "question", "unitId", "operator", "fieldValues",
	} {
		body := strings.TrimSuffix(wikiQuestion, "}") + `,"` + field + `":"model"}`
		if w := wikiRequest(client, "answers", body); w.Code != 400 {
			t.Errorf("未拦截 %s", field)
		}
	}
}

// TestFilingWikiFailures 用途 防止下游越界跳转、异常响应和身份错误泄漏给平台。
// 参数 t 为失败分支测试上下文。
// 返回值 无，异常被当作成功或下游凭据错误导致平台退出时失败。
func TestFilingWikiFailures(t *testing.T) {
	for _, tc := range []struct {
		status, want int
		body         string
	}{
		{307, 502, ""}, {401, 502, ""}, {403, 502, ""}, {400, 400, ""}, {404, 404, ""},
		{409, 409, ""}, {429, 429, ""}, {500, 502, ""}, {200, 502, "{"}, {200, 502, "[]"},
		{200, 502, `{"large":"` + strings.Repeat("a", 1<<20) + `"}`},
	} {
		client := testFilingWiki(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/wiki/answers" {
				t.Error("知识请求发生重定向")
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Location", "/redirect")
			w.WriteHeader(tc.status)
			if tc.body == "" {
				io.WriteString(w, `{"message":"private"}`)
				return
			}
			io.WriteString(w, tc.body)
		})
		w := wikiRequest(client, "answers", wikiQuestion)
		if w.Code != tc.want || !strings.Contains(w.Body.String(), `"code":`) ||
			strings.Contains(w.Body.String(), "private") || w.Header().Get("Location") != "" {
			t.Errorf("下游状态 %d 时平台响应异常，状态码 %d", tc.status, w.Code)
		}
	}
}

// TestFilingWikiTimeoutAndDisabled 用途 核对超时取消、未启用降级及匿名访问优先拒绝。
// 参数 t 为服务可用性测试上下文。
// 返回值 无，未启用状态外泄、降级失败或未取消超时请求时失败。
func TestFilingWikiTimeoutAndDisabled(t *testing.T) {
	client := testFilingWiki(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	})
	client.client.Timeout = 50 * time.Millisecond
	if w := wikiRequest(client, "answers", wikiQuestion); w.Code != 504 {
		t.Errorf("知识库超时返回 %d", w.Code)
	}
	disabled, err := NewFilingWiki("", "")
	if err != nil || wikiRequest(disabled, "answers", wikiQuestion).Code != 503 {
		t.Error("未启用时应降级")
	}
	mux := http.NewServeMux()
	client.Register(mux)
	protected := access.New(nil).Protect(mux)
	w := httptest.NewRecorder()
	protected.ServeHTTP(w, httptest.NewRequest("POST", wikiPath+"answers", nil))
	if w.Code != 401 {
		t.Error("匿名请求应先校验会话")
	}
}
