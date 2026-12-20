package filingassistant

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"grade-business/internal/access"
	"grade-business/internal/cases"
)

// TestFormalHandoffSubmission 用途 通过真实登录、加密清单与双件首报验证关联和重试的原子性。
// 参数 t 为隔离 PostgreSQL 和临时原件目录，助手导出使用本地替身。
// 返回值 无。
func TestFormalHandoffSubmission(t *testing.T) {
	h, pool, _, _, original := newPGImportJobHarness(t, true)
	dir := t.TempDir()
	records, err := cases.New(pool, dir, "合成办理")
	if err != nil {
		t.Fatal(err)
	}
	seedHistoryImport(t, pool, dir, original)
	h.service.principal = access.Current
	records.SetFilingHandoffBinder(h.service)
	mux := http.NewServeMux()
	h.service.Register(mux)
	records.RegisterOperatorFilingRoutes(mux)
	handler := access.New(pool).Protect(mux)
	cookie := historyOperatorSession(t, pool, handler)
	h.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(cookie)
		handler.ServeHTTP(w, r)
	})
	task := h.create(t, "op-handoff-formal-test", "正式提交验证", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + task.TaskID
	export := h.do("POST", base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if export.Code != 200 {
		t.Fatal(export.Body.String())
	}
	response := h.do("POST", handoffPath(task.TaskID), deepRequestBody(t, 1, nil))
	var view handoffView
	if response.Code != 201 || json.Unmarshal(response.Body.Bytes(), &view) != nil {
		t.Fatal(response.Body.String())
	}
	requestID := testUUID()
	// 清单生成后任务可能被归档，必须在实际提交时重新核实。
	if _, err := pool.Exec(t.Context(),
		"UPDATE filing_tasks SET status='archived',archived_at=clock_timestamp() WHERE id=$1", task.TaskID); err != nil {
		t.Fatal(err)
	}
	blocked := postHandoffPair(t, h, requestID, task.TaskID, view.Manifest.ObjectName, view.HandoffID)
	if blocked.Code != http.StatusConflict {
		t.Fatalf("已归档的任务未被拒绝，响应 %d", blocked.Code)
	}
	if _, err := pool.Exec(t.Context(),
		"UPDATE filing_tasks SET status='active',archived_at=NULL WHERE id=$1", task.TaskID); err != nil {
		t.Fatal(err)
	}
	// 提交前清单与对象尚未形成任何在办记录。
	for _, check := range []struct {
		id, system, handoff string
		status              int
	}{
		{requestID, "其他系统", view.HandoffID, 409},
		{requestID, view.Manifest.ObjectName, testUUID(), 404},
		{requestID, view.Manifest.ObjectName, view.HandoffID, 201},
		{requestID, view.Manifest.ObjectName, view.HandoffID, 201},
		{requestID, view.Manifest.ObjectName, testUUID(), 409},
		{testUUID(), view.Manifest.ObjectName, view.HandoffID, 409},
	} {
		result := postHandoffPair(t, h, check.id, task.TaskID, check.system, check.handoff)
		if result.Code != check.status {
			t.Fatalf("提交预期 %d，实得 %d %s", check.status, result.Code, result.Body.String())
		}
	}
	var linked, casesCount int
	err = pool.QueryRow(t.Context(), `SELECT count(*),(SELECT count(*) FROM business_cases WHERE id<>$1)
  FROM filing_handoff_submissions s JOIN filing_task_formal_links l ON l.id=s.link_id
  JOIN case_review_events e ON (e.case_id,e.version)=(s.case_id,s.event_version)
  WHERE s.handoff_id=$2 AND l.task_id=$3 AND l.object_index=0 AND l.filing_id=$4
  AND e.action='submit' AND e.submission_snapshot->>'materialRevision'='2'`, historyFilingID, view.HandoffID, task.TaskID, requestID).Scan(&linked, &casesCount)
	if err != nil || linked != 1 || casesCount != 1 {
		t.Fatalf("未原子关联原案 %d/%d %v", linked, casesCount, err)
	}
}

// postHandoffPair 用途 模拟运营者在办理页上传两类独立合成原件并明确引用选择的冻结清单。
// 参数 t 为测试上下文，h 为登录环境，id 是首报请求号，task、system、handoff 为任务、系统名和清单号。
// 返回值 正式提交 HTTP 响应。
func postHandoffPair(t *testing.T, h *testHarness, id, task, system, handoff string) *httptest.ResponseRecorder {
	t.Helper()
	var data bytes.Buffer
	writer := multipart.NewWriter(&data)
	for key, value := range map[string]string{"requestId": id, "systemName": system, "level": "2", "taskId": task, "handoffId": handoff} {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, field := range []string{"filingForm", "classificationReport"} {
		part, err := writer.CreateFormFile(field, field+".pdf")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write([]byte("%PDF-1.7\n% " + field + "\n%%EOF")); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return h.doMultipart("/api/v1/operator/filings/submissions", &data, writer.FormDataContentType())
}
