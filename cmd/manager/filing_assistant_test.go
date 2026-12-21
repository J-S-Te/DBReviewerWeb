package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"grade-business/internal/access"
	"grade-business/internal/app"
	"grade-business/internal/cases"
	"grade-business/internal/precheck"
	"grade-business/migrations"
)

const assistantPath = "/api/operator/filing-assistant/"

// TestAssistantOnIsolatedPostgres 用途 使用本次发布的独立数据库与同机助手验证平台路由与预检权限。
// 参数 t 为联调上下文，仅允许发布脚本指定本次临时 Unix 套接字，不读取业务库连接。
// 返回值 无，登录、会话隔离、审计或材料回填错误时终止发布。
func TestAssistantOnIsolatedPostgres(t *testing.T) {
	socket := os.Getenv("GRADE_ASSISTANT_TEST_SOCKET")
	if socket == "" {
		t.Skip("需要独立填报联调容器")
	}
	if !filepath.IsAbs(socket) || filepath.Base(socket) != "assistant-pg" ||
		strings.ContainsAny(socket, " \t\r\n'\\") {
		t.Fatal("无效的临时数据库目录")
	}
	db := accessTestSchema(t, "host="+socket+" port=5432 user=postgres dbname=assistant_test sslmode=disable")
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	unit, _, institution, _ := accessSubjects(t, db)
	records, err := cases.New(db, t.TempDir(), "填报联调")
	if err != nil {
		t.Fatal(err)
	}
	cfg := settings{address: "127.0.0.1:18549", assistantURL: os.Getenv("FILING_ASSISTANT_URL"),
		assistantToken: os.Getenv("FILING_ASSISTANT_TOKEN"),
		reviewWindows:  app.ReviewWindows{FilingDays: 3, FilingFinalDays: 5}}
	if cfg.assistantURL != "http://127.0.0.1:8082" || cfg.assistantToken == "" {
		t.Fatal("缺少同机助手配置")
	}
	handler := routes(cfg, db, records, precheck.New(db, materialSource(records)), http.NotFoundHandler())
	hit := accessRequest(t, handler)
	hit(nil, "GET", assistantPath+"guides", nil, http.StatusUnauthorized)
	hit(nil, "POST", assistantPath+"preflight", map[string]any{"fieldValues": map[string]string{}}, 401)
	for _, account := range []access.AccountInput{
		{Username: "assistant-org", Name: "联调机构", Role: access.OrgAdmin, SubjectID: institution},
		{Username: "assistant-unit", Name: "联调运营者", Role: access.Operator, SubjectID: unit},
	} {
		account.Password = testInitialPassword
		if _, err := access.Provision(t.Context(), db, account); err != nil {
			t.Fatal(err)
		}
	}
	org := accessLogin(t, hit, "assistant-org")
	hit(org, "GET", assistantPath+"guides", nil, http.StatusForbidden)
	hit(org, "POST", assistantPath+"preflight", map[string]any{"fieldValues": map[string]string{}}, 403)
	operator := accessLogin(t, hit, "assistant-unit")
	checkAssistantRequests(t, hit, operator, handler)
	var logged bool
	err = db.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM system_audit_events
		WHERE route_pattern=$1 AND status_code=403 AND role_code=$2
		AND payload->>'external_processing_authorized'='false'
		AND payload::text NOT LIKE '%联调占位文字%')`, access.AssistantAssist, string(access.Operator)).Scan(&logged)
	if err != nil || !logged {
		t.Fatalf("缺少已拒绝外发的脱敏审计记录，数据库错误 %v", err)
	}
	t.Log("匿名 401、机构 403、运营者登录、字段查询、单空校验、全量预检与冲突定位、拒绝外发审计、条件联动、平台证明及三份 Word 文件通过")
}

// 用途 在隔离会话中核验条件项、冲突及代理权限，模型操作只验证未授权拒绝。
// 参数 t 为测试上下文，hit 为平台请求器，operator 为隔离账号登录后的 Cookie，handler 为真实平台路由。
// 返回值 无，菜单、下游结果或导出材料不符合约定时失败。
func checkAssistantRequests(t *testing.T, hit requestAccess, operator *http.Cookie, handler http.Handler) {
	t.Helper()
	session := hit(operator, "GET", "/api/v1/auth/session", nil, 200)
	if !strings.Contains(session.Body.String(), `"/operator/workbench/filing-assistant"`) {
		t.Fatal("缺少运营者填报入口")
	}
	guides := hit(operator, "GET", assistantPath+"guides?docType=filing%5Fform", nil, 200)
	var list []struct {
		DocType string `json:"docType"`
	}
	if json.Unmarshal(guides.Body.Bytes(), &list) != nil || len(list) != 183 || list[0].DocType != "filing_form" {
		t.Fatal("备案表指引数量或归属不正确")
	}
	const id = "form_t1_13_industry"
	for _, value := range []string{"37", "37；60"} {
		body := map[string]string{"fieldId": id, "value": value}
		got := hit(operator, "POST", assistantPath+"validate", body, 200)
		var result struct {
			Valid *bool `json:"valid"`
		}
		if json.Unmarshal(got.Body.Bytes(), &result) != nil || result.Valid == nil || *result.Valid != (value == "37") {
			t.Fatal("行业类别单选校验不符")
		}
	}
	hit(operator, "POST", assistantPath+"assist", map[string]string{
		"action": "check", "fieldId": "form_cover_unit_name", "currentText": "联调占位文字",
	}, 403)
	fields := map[string]string{id: "37", "report_title_name": "联调标题",
		"form_t1_11_affiliation": "3", "form_t1_11_affiliation_other": "改选后仅保留草稿",
		"form_t1_12_unit_type": "9",
		"form_cover_date":      "2026-02-30", "form_t3_03_level": "第二级", "report_summary_level": "第三级"}
	preflight := hit(operator, "POST", assistantPath+"preflight", map[string]any{"fieldValues": fields}, 200)
	var report struct {
		CheckedCount int
		Issues       []struct {
			FieldID, Code   string
			RelatedFieldIDs []string
		}
	}
	if json.Unmarshal(preflight.Body.Bytes(), &report) != nil || report.CheckedCount != 212 {
		t.Fatal("全量预检范围不正确")
	}
	var date, level, required bool
	for _, issue := range report.Issues {
		if issue.FieldID == "form_t1_11_affiliation_other" {
			t.Fatal("收起的旧值仍影响预检")
		}
		if issue.FieldID == "form_t1_12_unit_type_other" && issue.Code == "missing" &&
			len(issue.RelatedFieldIDs) == 1 && issue.RelatedFieldIDs[0] == "form_t1_12_unit_type" {
			required = true
		}
		if issue.FieldID == "form_cover_date" && issue.Code == "format" {
			date = true
		}
		if issue.FieldID == "form_t3_03_level" && issue.Code == "level" &&
			len(issue.RelatedFieldIDs) == 1 && issue.RelatedFieldIDs[0] == "report_summary_level" {
			level = true
		}
	}
	if !required {
		t.Fatal("未定位适用的其他说明")
	}
	if !date || !level {
		t.Fatal("未定位错误日期或报告等级冲突")
	}
	fields["form_t4_cloud_used"] = "是"
	fields["form_t4_cloud_role"] = "云服务客户"
	const proof = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	res := hit(operator, "POST", assistantPath+"export", map[string]any{
		"fieldValues": fields, "formFormat": "doc+docx", "proofImages": map[string]string{"form_t4_cloud_proof": proof},
	}, 200)
	if res.Header().Get("Content-Type") != "application/zip" || res.Header().Get("Content-Disposition") == "" {
		t.Fatal("材料包响应头错误")
	}
	checkAssistantBundle(t, res.Body.Bytes())
	checkOperatorTools(t, handler, operator, res.Body.Bytes(), proof)
}

// 用途 验证同机部署的新能力经过真实鉴权并保持自查与监管审核分离。
// 参数 t 为测试，handler 为平台路由，operator 为隔离运营者，bundle 为合成材料，proof 为纯色小图。
// 返回值 无，鉴权、回读、预览或识别不符合预期时停止。
func checkOperatorTools(t *testing.T, handler http.Handler, operator *http.Cookie, bundle []byte, proof string) {
	t.Helper()
	hit := accessRequest(t, handler)
	for _, path := range []string{"import", "preview?kind=report", "ocr"} {
		hit(nil, "POST", assistantPath+path, map[string]string{}, http.StatusUnauthorized)
	}
	hit(operator, "POST", assistantPath+"assist", map[string]any{
		"action": "selfcheck", "contextValues": map[string]string{"report_r03_business": "联调占位文字"},
	}, 403)
	req := httptest.NewRequest("POST", "http://127.0.0.1:18549"+assistantPath+"import", bytes.NewReader(bundle))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.AddCookie(operator)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	var imported struct{ FieldValues, ProofImages map[string]string }
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &imported) != nil ||
		imported.FieldValues["report_title_name"] != "联调标题" ||
		!strings.HasPrefix(imported.ProofImages["form_t4_cloud_proof"], "data:image/") {
		t.Fatalf("未能通过运营者会话导回报告标题及证明，状态 %d", res.Code)
	}
	preview := hit(operator, "POST", assistantPath+"preview?kind=report", map[string]any{
		"fieldValues": map[string]string{"report_title_name": "联调标题"},
	}, 200)
	if !bytes.HasPrefix(preview.Body.Bytes(), []byte("%PDF-")) ||
		preview.Header().Get("Content-Type") != "application/pdf" || preview.Header().Get("X-Layout-Warnings") == "" {
		t.Fatal("报告 PDF 预览或版式信息缺失")
	}
	ocr := hit(operator, "POST", assistantPath+"ocr", map[string]string{
		"fieldId": "form_t4_cloud_proof", "image": proof,
	}, 200)
	var result struct {
		Text     string
		Warnings []string
	}
	if json.Unmarshal(ocr.Body.Bytes(), &result) != nil || result.Text != "" || len(result.Warnings) == 0 {
		t.Fatal("空白证明未提示人工核实")
	}
	t.Log("已验证运营者材料回读、报告 PDF 预览、空白证明识别与自查外发拒绝")
}

// 用途 核对 Word 选框及报告标题，确认收起的旧值未写入两份文档。
// 参数 t 为测试上下文，raw 为本次导出的 ZIP 文件。
// 返回值 无，材料缺失、损坏或填写位不正确时失败。
func checkAssistantBundle(t *testing.T, raw []byte) {
	t.Helper()
	bundle, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(bundle.File) != 3 {
		t.Fatal("材料包损坏")
	}
	legacy, err := bundle.Open("1_网络安全等级保护备案表.doc")
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	var header [8]byte
	if _, err := io.ReadFull(legacy, header[:]); err != nil || header != [8]byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1} {
		t.Fatal("缺少原格式 DOC 备案表")
	}
	for name, expected := range map[string]string{
		"1_网络安全等级保护备案表.docx":    "☑",
		"2_信息系统安全等级保护定级报告.docx": "联调标题",
	} {
		file, err := bundle.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(file)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		doc, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
		if err != nil {
			t.Fatal(err)
		}
		xml, err := doc.Open("word/document.xml")
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(xml)
		xml.Close()
		if strings.HasPrefix(name, "1_") && !bytes.Contains(text, []byte("img_form_t4_cloud_proof")) {
			t.Fatal("缺少平台备案证明图")
		}
		if bytes.Contains(text, []byte("改选后仅保留草稿")) {
			t.Fatal("收起的说明仍被写入材料")
		}
		if err != nil || !bytes.Contains(text, []byte(expected)) {
			t.Fatalf("%s 回填失败", name)
		}
	}
}
