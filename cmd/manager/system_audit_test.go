package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"grade-business/internal/access"
	"grade-business/internal/audittrail"
	"grade-business/internal/sysaudit"
	"grade-business/migrations"
)

const (
	auditChromeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	auditIphoneUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1"
)

var auditTestHMACSalt = []byte("0123456789abcdef0123456789abcdef")

type auditActivityResponse struct {
	Items []struct {
		Category     string  `json:"category"`
		Action       string  `json:"action"`
		ActionLabel  string  `json:"actionLabel"`
		Outcome      string  `json:"outcome"`
		Operator     string  `json:"operator"`
		OccurredAt   string  `json:"occurredAt"`
		LoginAt      string  `json:"loginAt"`
		LogoutAt     *string `json:"logoutAt"`
		SourceIP     string  `json:"sourceIp"`
		Browser      string  `json:"browser"`
		OS           string  `json:"os"`
		DeviceType   string  `json:"deviceType"`
		Method       string  `json:"method"`
		RoutePattern string  `json:"routePattern"`
		StatusCode   int     `json:"statusCode"`
	} `json:"items"`
}

// TestSystemAuditCapturesSessionAndOperation 验证登录、写操作、登出和失败登录进入审计活动接口。
func TestSystemAuditCapturesSessionAndOperation(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	auditService, err := sysaudit.New(db, sysaudit.Options{HMACSalt: auditTestHMACSalt})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := auditService.Close(); err != nil {
			t.Error(err)
		}
	})
	const username = "system-audit-test"
	if _, err := access.Provision(t.Context(), db, access.AccountInput{
		Username: username, Name: "系统审计测试", Role: access.SystemAdmin, PersonKey: username,
		Password: testInitialPassword,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), `UPDATE access_accounts SET must_change_password=false WHERE username=$1`, username); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	audittrail.New(db).Register(mux)
	mux.HandleFunc("POST /api/v1/system-audit-probe", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := access.New(db, access.Options{TrustedProxy: netip.MustParseAddr("127.0.0.1"),
		AuthAudit: auditService, RequestMiddleware: auditService.Middleware()}).Protect(mux)
	request := func(method, path, body string, cookie *http.Cookie, ua string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:54321"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Real-IP", "203.0.113.7")
		r.Header.Set("X-Forwarded-For", "198.51.100.99")
		r.Header.Set("User-Agent", ua)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	loginBody := fmt.Sprintf(`{"username":%q,"password":%q}`, username, testInitialPassword)
	login := request(http.MethodPost, "/api/v1/auth/login", loginBody, nil, auditChromeUA)
	if login.Code != http.StatusOK || len(login.Result().Cookies()) != 1 {
		t.Fatalf("登录状态 = %d: %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]

	probe := request(http.MethodPost, "/api/v1/system-audit-probe", "", cookie, auditChromeUA)
	if probe.Code != http.StatusNoContent {
		t.Fatalf("写操作状态 = %d: %s", probe.Code, probe.Body.String())
	}

	activityBody := activity(t, request, cookie, "/api/v1/audit?limit=50")
	var page auditActivityResponse
	if err := json.Unmarshal(activityBody.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	loginSeen := false
	operationSeen := false
	for _, item := range page.Items {
		if item.Category == "auth" && item.Action == "login" && item.Operator == "系统审计测试" {
			loginSeen = true
			if item.SourceIP != "203.0.113.7" || item.DeviceType != "pc" || !strings.HasPrefix(item.Browser, "Chrome") {
				t.Errorf("登录审计设备字段错误: %+v", item)
			}
			if item.LoginAt == "" || item.Outcome != "success" || item.OS != "Windows 10" {
				t.Errorf("登录审计时间/结果/系统错误: %+v", item)
			}
		}
		if item.Category == "operation" && item.RoutePattern == "POST /api/v1/system-audit-probe" {
			operationSeen = true
			if item.SourceIP != "203.0.113.7" || item.DeviceType != "pc" || item.StatusCode != 204 {
				t.Errorf("操作审计字段错误: %+v", item)
			}
			if item.ActionLabel == "" || item.LoginAt == "" || item.Outcome != "success" {
				t.Errorf("操作审计标签/时间/结果错误: %+v", item)
			}
		}
	}
	if !loginSeen || !operationSeen {
		t.Fatalf("审计活动缺少登录或操作记录: %s", activityBody.Body.String())
	}
	var auditPayload []byte
	if err := db.QueryRow(t.Context(), `SELECT payload_text FROM system_audit_events
		WHERE event_type='auth_event' AND action='login' AND actor_name='系统审计测试' ORDER BY id LIMIT 1`).Scan(&auditPayload); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(auditPayload, []byte(`"_hmac"`)) {
		t.Fatal("系统审计事件缺少 HMAC 签名")
	}
	if valid, err := sysaudit.VerifyPayloadHMAC(auditPayload, auditTestHMACSalt); err != nil || !valid {
		t.Fatalf("系统审计 HMAC 验签失败: valid=%v err=%v payload=%s", valid, err, string(auditPayload))
	}
	if valid, err := sysaudit.VerifyPayloadHMAC(bytes.Replace(auditPayload,
		[]byte("系统审计测试"), []byte("系统审计测试X"), 1), auditTestHMACSalt); err != nil || valid {
		t.Fatalf("被改写的系统审计事件不应通过 HMAC 验签: valid=%v err=%v", valid, err)
	}
	for _, item := range page.Items {
		if item.Method == http.MethodGet {
			t.Errorf("普通审计列表读取不应写入操作审计: %+v", item)
		}
	}
	export := request(http.MethodGet, "/api/v1/audit/export?category=auth", "", cookie, auditChromeUA)
	if export.Code != http.StatusOK || !strings.HasPrefix(export.Header().Get("Content-Type"), "text/csv") ||
		!strings.Contains(export.Body.String(), "操作人,操作事件,成功与否,发生时间") ||
		!strings.Contains(export.Body.String(), "系统审计测试") {
		t.Fatalf("统一审计导出不完整: %d %s", export.Code, export.Body.String())
	}
	readPageBody := activity(t, request, cookie, "/api/v1/audit?category=operation&limit=100")
	var readPage auditActivityResponse
	if err := json.Unmarshal(readPageBody.Body.Bytes(), &readPage); err != nil {
		t.Fatal(err)
	}
	readSeen := false
	for _, item := range readPage.Items {
		if item.Category == "operation" && item.Method == http.MethodGet &&
			item.RoutePattern == "GET /api/v1/audit/export" && item.ActionLabel == "导出审计日志" {
			readSeen = true
			if item.StatusCode != http.StatusOK || item.Outcome != "success" {
				t.Errorf("敏感读取审计结果错误: %+v", item)
			}
		}
	}
	if !readSeen {
		t.Fatalf("敏感读取未进入操作审计: %s", readPageBody.Body.String())
	}

	logout := request(http.MethodPost, "/api/v1/auth/logout", "", cookie, auditChromeUA)
	if logout.Code != http.StatusNoContent {
		t.Fatalf("登出状态 = %d: %s", logout.Code, logout.Body.String())
	}
	bad := request(http.MethodPost, "/api/v1/auth/login", fmt.Sprintf(`{"username":%q,"password":"wrong-password"}`, username), nil, auditIphoneUA)
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("失败登录状态 = %d", bad.Code)
	}

	var logoutAt *string
	var device, browser, sourceIP, outcome, operator string
	if err := db.QueryRow(t.Context(), `SELECT s.logout_at::text, e.device_type, e.browser_name, e.source_ip, e.outcome, e.actor_name
		FROM system_audit_events e JOIN access_sessions s ON s.session_id=e.session_id
		WHERE e.event_type='auth_event' AND e.action='login' AND e.actor_name='系统审计测试'
		ORDER BY e.occurred_at LIMIT 1`).Scan(&logoutAt, &device, &browser, &sourceIP, &outcome, &operator); err != nil {
		t.Fatal(err)
	}
	if logoutAt == nil || device != "pc" || browser != "Chrome" || sourceIP != "203.0.113.7" || outcome != "success" {
		t.Errorf("登录审计未记录完整会话: logoutAt=%v device=%s browser=%s ip=%s outcome=%s", logoutAt, device, browser, sourceIP, outcome)
	}
	var failed struct {
		Outcome, DeviceType, BrowserName, SourceIP, ActorName, OSName string
	}
	if err := db.QueryRow(t.Context(), `SELECT outcome,device_type,browser_name,source_ip,actor_name,os_name
		FROM system_audit_events WHERE event_type='auth_event' AND action='login_failed'
		ORDER BY occurred_at DESC LIMIT 1`).Scan(&failed.Outcome, &failed.DeviceType, &failed.BrowserName, &failed.SourceIP, &failed.ActorName, &failed.OSName); err != nil {
		t.Fatal(err)
	}
	if failed.Outcome != "failure" || failed.DeviceType != "mobile" || !strings.HasPrefix(failed.BrowserName, "Safari") ||
		failed.SourceIP != "203.0.113.7" || failed.ActorName != "系统审计测试" || failed.OSName != "iOS 18.1" {
		t.Errorf("失败登录设备审计错误: %+v", failed)
	}

	second := request(http.MethodPost, "/api/v1/auth/login", loginBody, nil, auditChromeUA)
	if second.Code != http.StatusOK || len(second.Result().Cookies()) != 1 {
		t.Fatalf("第二次登录状态 = %d", second.Code)
	}
	page = auditActivityResponse{}
	if err := json.Unmarshal(activity(t, request, second.Result().Cookies()[0], "/api/v1/audit?category=auth&limit=100").Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	for _, item := range page.Items {
		if item.Action == "login" && item.LogoutAt != nil {
			goto logoutVerified
		}
	}
	t.Fatalf("审计活动未补全登出时间: %+v", page.Items)
logoutVerified:
}

func activity(t *testing.T, request func(string, string, string, *http.Cookie, string) *httptest.ResponseRecorder, cookie *http.Cookie, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := request(http.MethodGet, path, "", cookie, auditChromeUA)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s 状态 = %d: %s", path, w.Code, w.Body.String())
	}
	return w
}

// TestSystemAuditActivityScope 验证区县监管员只能看到本区县审计，超级管理员才能看到全部。
func TestSystemAuditActivityScope(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	auditService, err := sysaudit.New(db, sysaudit.Options{HMACSalt: auditTestHMACSalt})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := auditService.Close(); err != nil {
			t.Error(err)
		}
	})
	accounts := []struct {
		username, name string
		role           access.Role
		area           string
	}{
		{"audit-scope-admin", "审计全量管理员", access.SystemAdmin, ""},
		{"audit-scope-haishu", "海曙审计员", access.Regulator, "330203"},
		{"audit-scope-jiangbei", "江北审计员", access.Regulator, "330205"},
	}
	for _, account := range accounts {
		if _, err := access.Provision(t.Context(), db, access.AccountInput{
			Username: account.username, Name: account.name, Role: account.role, AreaCode: account.area,
			PersonKey: account.username, Password: testInitialPassword,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(t.Context(), `UPDATE access_accounts SET must_change_password=false`); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	audittrail.New(db).Register(mux)
	handler := access.New(db, access.Options{TrustedProxy: netip.MustParseAddr("127.0.0.1"),
		AuthAudit: auditService, RequestMiddleware: auditService.Middleware()}).Protect(mux)
	request := func(method, path, body string, cookie *http.Cookie, ua string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:54321"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Real-IP", "203.0.113.7")
		r.Header.Set("User-Agent", ua)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	cookies := map[string]*http.Cookie{}
	for _, account := range accounts {
		credentials := map[string]string{"username": account.username, "password": testInitialPassword}
		if account.area != "" {
			credentials["areaCode"] = account.area
		}
		loginBody, err := json.Marshal(credentials)
		if err != nil {
			t.Fatal(err)
		}
		w := request(http.MethodPost, "/api/v1/auth/login", string(loginBody), nil, auditChromeUA)
		if w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 {
			t.Fatalf("%s 登录状态 = %d: %s", account.username, w.Code, w.Body.String())
		}
		cookies[account.username] = w.Result().Cookies()[0]
	}
	pageFor := func(username string) auditActivityResponse {
		w := activity(t, request, cookies[username], "/api/v1/audit?category=auth&limit=100")
		var page auditActivityResponse
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	haishu, jiangbei, admin := pageFor("audit-scope-haishu"), pageFor("audit-scope-jiangbei"), pageFor("audit-scope-admin")
	for _, item := range haishu.Items {
		if item.Operator == "江北审计员" || item.Operator == "审计全量管理员" {
			t.Errorf("海曙监管员看到了辖区外审计: %+v", item)
		}
	}
	for _, item := range jiangbei.Items {
		if item.Operator == "海曙审计员" || item.Operator == "审计全量管理员" {
			t.Errorf("江北监管员看到了辖区外审计: %+v", item)
		}
	}
	seen := map[string]bool{}
	for _, item := range admin.Items {
		seen[item.Operator] = true
	}
	if !seen["海曙审计员"] || !seen["江北审计员"] || !seen["审计全量管理员"] {
		t.Errorf("超级管理员应看到全部辖区登录审计: %+v", seen)
	}
	haishuCSV := request(http.MethodGet, "/api/v1/audit/export?category=auth", "", cookies["audit-scope-haishu"], auditChromeUA).Body.String()
	if !strings.Contains(haishuCSV, "海曙审计员") || strings.Contains(haishuCSV, "江北审计员") {
		t.Errorf("海曙监管员审计导出范围错误: %s", haishuCSV)
	}
	adminCSV := request(http.MethodGet, "/api/v1/audit/export?category=auth", "", cookies["audit-scope-admin"], auditChromeUA).Body.String()
	if !strings.Contains(adminCSV, "海曙审计员") || !strings.Contains(adminCSV, "江北审计员") {
		t.Errorf("超级管理员审计导出应包含全部辖区: %s", adminCSV)
	}
}

// TestSystemAuditOutboxRetry 验证 outbox 中待投递事件可由后台运行器补投并清除。
func TestSystemAuditOutboxRetry(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	auditService, err := sysaudit.New(db, sysaudit.Options{HMACSalt: auditTestHMACSalt})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = auditService.Close() })
	auditService.RecordAuth(t.Context(), access.AuthAuditEvent{
		Event: "login", Outcome: "success", Actor: access.Principal{Name: "审计重试测试"},
	})
	var payload []byte
	if err := db.QueryRow(t.Context(), `SELECT payload_text FROM system_audit_events
		WHERE actor_name='审计重试测试' ORDER BY id DESC LIMIT 1`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var outboxID int64
	if err := db.QueryRow(t.Context(), `INSERT INTO audit_outbox(payload,payload_text) VALUES($1::jsonb,$2) RETURNING id`,
		string(payload), string(payload)).Scan(&outboxID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { auditService.Run(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var delivered, remaining int
		if err := db.QueryRow(t.Context(), `SELECT
			(SELECT count(*) FROM system_audit_events WHERE outbox_id=$1),
			(SELECT count(*) FROM audit_outbox WHERE id=$1)`, outboxID).Scan(&delivered, &remaining); err != nil {
			cancel()
			<-done
			t.Fatal(err)
		}
		if delivered == 1 && remaining == 0 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf("outbox 未在期限内补投: delivered=%d remaining=%d", delivered, remaining)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	// 将已投递事件改为 400 天前，下一次运行首轮清理应按 365 天保留期删除。
	if _, err := db.Exec(t.Context(), `UPDATE system_audit_events
		SET occurred_at=clock_timestamp()-interval '400 days' WHERE outbox_id=$1`, outboxID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	done = make(chan struct{})
	go func() { auditService.Run(ctx); close(done) }()
	deadline = time.Now().Add(3 * time.Second)
	for {
		var remainingOld int
		if err := db.QueryRow(t.Context(), `SELECT count(*) FROM system_audit_events WHERE outbox_id=$1`,
			outboxID).Scan(&remainingOld); err != nil {
			cancel()
			<-done
			t.Fatal(err)
		}
		if remainingOld == 0 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("超过 365 天的系统审计事件未被清理")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
}
