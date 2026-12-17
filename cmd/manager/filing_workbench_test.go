package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/internal/cases"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/precheck"
	"grade-business/migrations"
)

// TestFilingWorkbenchReview 用途 通过真实会话和数据库校验批量复核的权限、原子性与回流。
// 参数 t 为隔离测试上下文。
// 返回值 无。
func TestFilingWorkbenchReview(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	first, second, org, _ := accessSubjects(t, db)
	own := accessFiling(t, db, "WORK-1", "权限单位甲", "权限机构甲", first, org)
	other := accessFiling(t, db, "WORK-2", "权限单位乙", "权限机构甲", second, org)
	dir := t.TempDir()
	records, err := cases.New(db, dir, "隔离测试")
	if err != nil {
		t.Fatal(err)
	}
	checks := precheck.New(db, materialSource(records))
	hit := accessRequest(t, routes(settings{address: "127.0.0.1:18549"}, db, records, checks, http.NotFoundHandler()))
	for _, actor := range []access.AccountInput{
		{Username: "batch-review", Name: "一线复核", Role: access.Regulator, AreaCode: "331002", PersonKey: "batch-one", Password: testInitialPassword},
		{Username: "batch-admin", Name: "样本管理", Role: access.SystemAdmin, PersonKey: "batch-two", Password: testInitialPassword},
	} {
		if _, err = access.Provision(t.Context(), db, actor); err != nil {
			t.Fatal(err)
		}
	}
	reviewer := accessLogin(t, hit, "batch-review", "331002")
	admin := accessLogin(t, hit, "batch-admin")
	job, form := workbenchBatch(t, db, dir, own)
	base := "/api/v1/filings/" + own
	batch := base + "/reviews/batch-confirm"
	hit(reviewer, "POST", "/api/v1/filings/"+other+"/reviews/batch-confirm", map[string]any{"conclusionIds": []string{"seal"}}, 404)
	for _, bad := range []string{"defect", "technical", "absent", "seal", "pending"} {
		hit(reviewer, "POST", batch, map[string]any{"conclusionIds": []string{"seal", bad}}, 400)
	}
	hit(reviewer, "POST", batch, map[string]any{"conclusionIds": []string{"seal"}, "materialRevision": 2}, 409)
	var n int
	if err = db.QueryRow(t.Context(), "SELECT count(*) FROM filing_precheck_conclusion_reviews").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	body := map[string]any{"conclusionIds": []string{"seal", "total"}, "comment": "线下查验完成"}
	hit(reviewer, "POST", "/api/filings/"+own+"/reviews/batch-confirm", body, 200)
	hit(reviewer, "POST", batch, body, 409)
	err = db.QueryRow(t.Context(), `SELECT count(*) FROM filing_precheck_conclusion_reviews
 WHERE decision='checked' AND reviewer_name='一线复核' AND remark='线下查验完成' AND version=1`).Scan(&n)
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if err = db.QueryRow(t.Context(), `SELECT count(*) FROM system_audit_events WHERE action_label='批量确认常规线下查验' AND outcome='success' AND actor_name='一线复核'`).Scan(&n); err != nil || n != 1 {
		t.Fatal("批量审计记录", n, err)
	}
	testCorrectionFlow(t, hit, base+"/prechecks/"+job, form, reviewer, admin, records)
	for i, kind := range []string{filingpolicy.DirectDocumentKind, filingpolicy.PackageKind} {
		id := accessFiling(t, db, []string{"WORK-3", "WORK-4"}[i], "权限单位甲", "权限机构甲", first, org)
		testArchivedInput(t, db, dir, id, kind, hit, reviewer, admin, records)
	}
}

// testArchivedInput 用途 通过真实写入、异步任务及导出核对直传合订件与材料包，禁止打包额外附件。
// 参数 t、db、dir 为测试隔离资源，id 和 kind 标识办件及上传形式。
// 参数 hit、reviewer、admin、records 为真实路由、审核和管理会话以及材料服务。
// 返回值 无，不能生成合法的单件或双件评测目录时失败。
func testArchivedInput(t *testing.T, db *pgxpool.Pool, dir, id, kind string, hit requestAccess, reviewer, admin *http.Cookie, records *cases.Service) {
	t.Helper()
	name, key, count := "原件.docx", strings.Repeat("d", 48), 2
	data := filingAuditWord(t, "网络安全等级保护备案表", "备案单位：保密样本甲", "表一 单位基本情况", "定级报告", "定级对象描述", "定级对象名称：示例系统")
	if kind == filingpolicy.PackageKind {
		name, key, count = "材料.zip", strings.Repeat("e", 48), 3
		var buf bytes.Buffer
		out := zip.NewWriter(&buf)
		for _, name := range []string{"备案表.docx", "定级报告.docx", "附件.docx"} {
			file, err := out.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = file.Write(data); err != nil {
				t.Fatal(err)
			}
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
		data = buf.Bytes()
	}
	job, attachment := archiveBatch(t, db, dir, id, filingpolicy.Material{Kind: kind, FileName: name}, key, data)
	path := "/api/v1/filings/" + id + "/prechecks/" + job + "/issues"
	hit(reviewer, "POST", path, map[string]any{"materialRevision": 0, "ruleId": "unit_information", "attachmentId": attachment,
		"message": "漏填单位", "location": "第1段", "markAsBenchmarkSample": true, "correctionCategory": "ai_false_negative"}, 201)
	checkArchivedExport(t, db, id, count, hit, admin, records)
}

// archiveBatch 用途 录入一件合成材料及对应的只读预审快照。
// 参数 t、db、dir、id 为测试、隔离库、文件目录和办件，m、key、data 为材料、存储键和内容。
// 返回值 任务和附件标识。
func archiveBatch(t *testing.T, db *pgxpool.Pool, dir, id string, m filingpolicy.Material, key string, data []byte) (string, string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, key), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(t.Context(), `INSERT INTO case_attachments(case_id,kind,file_name,file_key,size_bytes)
   VALUES($1,$2,$3,$4,$5) RETURNING id::text`, id, m.Kind, m.FileName, key, len(data)).Scan(&m.ID); err != nil {
		t.Fatal(err)
	}
	var job string
	if err := db.QueryRow(t.Context(), `INSERT INTO filing_prechecks(filing_id,revision,materials,status,audit_coverage,audit_issues,finished_at)
 VALUES($1,0,$2,'succeeded','{}','[]',clock_timestamp()) RETURNING id::text`, id, []filingpolicy.Material{m}).Scan(&job); err != nil {
		t.Fatal(err)
	}
	return job, m.ID
}

// checkArchivedExport 用途 验证异步任务完成后的 ZIP 中只包含应有的脱敏主件和断言。
// 参数 t、db、id、count 为测试、数据库、目标办件和预期文件数，hit、admin、records 为路由、管理会话和材料服务。
// 返回值 无。
func checkArchivedExport(t *testing.T, db *pgxpool.Pool, id string, count int, hit requestAccess, admin *http.Cookie, records *cases.Service) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		records.RunBenchmarkSamples(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	var sample, status string
	for status != "ready" {
		if err := db.QueryRow(ctx, "SELECT id,status FROM filing_benchmark_samples WHERE filing_id=$1", id).Scan(&sample, &status); err != nil || status == "failed" {
			t.Fatal(status, err)
		}
		if status != "ready" {
			time.Sleep(100 * time.Millisecond)
		}
	}
	data := hit(admin, "GET", "/api/v1/admin/benchmark-samples/export?ids="+sample, nil, 200).Body.Bytes()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(archive.File) != count {
		t.Fatal("样本结构错误", err)
	}
}

// workbenchBatch 用途 建立含常规、普通、技术待核及缺陷的合成审核批次。
// 参数 t、db、dir、id 为测试、隔离库、私有目录和办件标识。
// 返回值 批次及表单附件标识。
func workbenchBatch(t *testing.T, db *pgxpool.Pool, dir, id string) (string, string) {
	t.Helper()
	materials := []filingpolicy.Material{{Kind: "filing_form", FileName: "form.docx"}, {Kind: "classification_report", FileName: "report.docx"}}
	for i := range materials {
		m := &materials[i]
		key := strings.Repeat(string(rune('a'+i)), 48)
		payload := filingAuditWord(t, "单位名称：保密样本甲", "联系人：张三 13812345678", "系统名称：示例系统")
		if err := os.WriteFile(filepath.Join(dir, key), payload, 0600); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(t.Context(), `INSERT INTO case_attachments(case_id,kind,file_name,file_key,size_bytes)
   VALUES($1,$2,$3,$4,$5) RETURNING id::text`, id, m.Kind, m.FileName, key, len(payload)).Scan(&m.ID); err != nil {
			t.Fatal(err)
		}
	}
	const coverage = `{"conclusions":[
 {"id":"seal","reviewCategory":"routine_manual","reviewKind":"material","conclusion":"pending"},
 {"id":"total","reviewCategory":"routine_manual","reviewKind":"external","conclusion":"pending"},
 {"id":"technical","reviewKind":"technical","reviewCategory":"routine_manual","conclusion":"pending"},
 {"id":"pending","conclusion":"pending"},
 {"id":"defect","conclusion":"defect","ruleIds":["unit_information"],"checkKey":"filing_unit_name"}]}`
	var job string
	err := db.QueryRow(t.Context(), `INSERT INTO filing_prechecks(filing_id,revision,materials,status,audit_coverage,audit_issues,finished_at)
 VALUES($1,0,$2,'succeeded',$3,'[]',clock_timestamp()) RETURNING id::text`, id, materials, coverage).Scan(&job)
	if err != nil {
		t.Fatal(err)
	}
	return job, materials[0].ID
}

// testCorrectionFlow 用途 验证改判和补录均经异步脱敏后仅供系统管理员导出。
// 参数 t、hit 为测试与路由，path、form 为批次路径及附件，reviewer、admin 为会话，records 为材料服务。
// 返回值 无。
func testCorrectionFlow(t *testing.T, hit requestAccess, path, form string, reviewer, admin *http.Cookie, records *cases.Service) {
	t.Helper()
	target := path + "/conclusions/defect/review"
	payload := map[string]any{"expectedVersion": 0, "materialRevision": 0, "decision": "dismissed", "markAsBenchmarkSample": true, "correctionCategory": "ai_false_negative"}
	hit(reviewer, "PUT", target, payload, 400)
	payload["correctionCategory"] = "ai_false_positive"
	hit(reviewer, "PUT", target, payload, 200)
	hit(reviewer, "POST", path+"/issues", map[string]any{"materialRevision": 0, "ruleId": "unit_information", "attachmentId": form,
		"message": "保密样本甲漏填", "location": "第1段", "markAsBenchmarkSample": true, "correctionCategory": "ai_false_negative"}, 201)
	const root = "/api/v1/admin/benchmark-samples"
	hit(reviewer, "GET", root, nil, 403)
	hit(reviewer, "GET", root+"/export", nil, 403)
	var list struct{ Items []struct{ ID, Status string } }
	if err := json.Unmarshal(hit(admin, "GET", root, nil, 200).Body.Bytes(), &list); err != nil || len(list.Items) != 2 {
		t.Fatal(list, err)
	}
	hit(admin, "GET", root+"/export?ids="+list.Items[0].ID, nil, 409)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		records.RunBenchmarkSamples(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if err := json.Unmarshal(hit(admin, "GET", root, nil, 200).Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		if list.Items[0].Status == "ready" && list.Items[1].Status == "ready" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	data := hit(admin, "GET", root+"/export?ids="+list.Items[0].ID+","+list.Items[1].ID, nil, 200).Body.Bytes()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(archive.File) != 6 {
		t.Fatal("样本导出不完整", err)
	}
	labels := ""
	for _, file := range archive.File {
		if strings.HasSuffix(file.Name, "/expected.json") {
			stream, err := file.Open()
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(stream)
			stream.Close()
			if err != nil || !json.Valid(raw) {
				t.Fatal("断言非法", err)
			}
			labels += string(raw)
		}
	}
	hit(reviewer, "DELETE", target+"?expectedVersion=1", nil, 200)
	hit(admin, "GET", root+"/export?ids="+list.Items[0].ID+","+list.Items[1].ID, nil, 404)
	if !strings.Contains(labels, "must_not_hit") || !strings.Contains(labels, "unit_information") || strings.Contains(labels, "保密样本甲") {
		t.Fatal("断言缺失或包含原文")
	}
}
