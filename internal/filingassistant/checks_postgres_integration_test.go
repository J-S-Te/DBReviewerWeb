package filingassistant

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"grade-business/internal/access"
)

// TestTaskChecksPostgresArchive 核对真实迁移后的预检/导出留痕、跳过项绑定、正文排除与归属查询。
// 参数 t 需要隔离 PostgreSQL 的测试上下文；未配置 DSN 时跳过。
// 返回值 无，SQL 形状、摘要或归属不符时失败。
func TestTaskChecksPostgresArchive(t *testing.T) {
	h, pool := newPostgresHarness(t)
	fake := newFakeAssistant(t)
	fake.issues = []preflightIssue{
		{FieldID: "form_t6_02_grade", Code: "invalid_option", Message: "附加表选项无效", SheetIndex: 1},
	}
	h.service.assistant = fake.client()
	created := h.create(t, "op-pg-check-create", "真实归档", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	preflight := h.do(http.MethodPost, base+"/preflight", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if preflight.Code != http.StatusOK {
		t.Fatalf("真实数据库预检失败: %d %s", preflight.Code, preflight.Body.String())
	}
	var preflightView preflightCheckView
	if err := json.Unmarshal(preflight.Body.Bytes(), &preflightView); err != nil {
		t.Fatal(err)
	}
	archived := h.do(http.MethodGet, base+"/checks/"+preflightView.CheckID, "")
	if archived.Code != http.StatusOK {
		t.Fatalf("真实数据库读取预检归档失败: %d %s", archived.Code, archived.Body.String())
	}
	assertGoldenJSON(t, "数据库往返预检报告", archived.Body.Bytes(), preflight.Body.Bytes())
	export := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1,
		"skip": []map[string]any{{"fieldId": "form_t6_02_grade", "sheetIndex": 1}}}))
	if export.Code != http.StatusOK || export.Body.String() != string(fake.archive) {
		t.Fatalf("真实数据库导出失败: %d %s", export.Code, export.Body.String())
	}
	exportID := export.Header().Get("X-Filing-Check-Id")
	if !uuidRE.MatchString(exportID) || exportID == preflightView.CheckID {
		t.Fatalf("真实数据库导出归档编号错误: %s", exportID)
	}
	var kind string
	var taskID, resourceVersion, reportText, skipText, inputDigest, resultDigest string
	var revision int64
	var objectIndex int
	if err := pool.QueryRow(t.Context(), `SELECT kind, task_id::text, revision, object_index, resource_version,
		encode(input_digest,'hex'), encode(result_digest,'hex'), COALESCE(report::text,''), skip_items::text
		FROM filing_task_checks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3`, exportID, unitA, ownerA).
		Scan(&kind, &taskID, &revision, &objectIndex, &resourceVersion, &inputDigest, &resultDigest, &reportText, &skipText); err != nil {
		t.Fatal(err)
	}
	if kind != "export" || taskID != created.TaskID || revision != 1 || objectIndex != 0 || resourceVersion != generationRV ||
		inputDigest != digestBytes(fake.recorded(http.MethodPost, "/v1/documents/export")[0].Body) || resultDigest != digestBytes(fake.archive) || reportText != "" {
		t.Fatalf("真实导出归档列不符: %s/%s/%d/%d/%s/%s/%s/%s", kind, taskID, revision, objectIndex, resourceVersion, inputDigest, resultDigest, reportText)
	}
	var skipped []skipItem
	if err := json.Unmarshal([]byte(skipText), &skipped); err != nil || len(skipped) != 1 || skipped[0].FieldID != "form_t6_02_grade" || skipped[0].SheetIndex != 1 {
		t.Fatalf("真实跳过项归档错误: %s %v", skipText, err)
	}
	// 预检报告行应保留原报告，同时导出报告列为空；只允许约定的元数据/规则结果列。
	var reportPresent, skipForPreflight string
	if err := pool.QueryRow(t.Context(), `SELECT COALESCE(report::text,''), skip_items::text FROM filing_task_checks WHERE id=$1`, preflightView.CheckID).Scan(&reportPresent, &skipForPreflight); err != nil {
		t.Fatal(err)
	}
	var storedReport preflightReport
	if err := json.Unmarshal([]byte(reportPresent), &storedReport); err != nil || storedReport.CheckedCount != 6 || len(storedReport.Issues) != 1 || storedReport.Issues[0].SheetIndex != 1 {
		t.Fatalf("真实预检报告归档不符: %s %v", reportPresent, err)
	}
	if skipForPreflight != "[]" {
		t.Fatalf("预检不应存跳过项: %s", skipForPreflight)
	}
	rows, err := pool.Query(t.Context(), `SELECT column_name FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='filing_task_checks'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	allowed := map[string]bool{"id": true, "task_id": true, "unit_id": true, "owner_user_id": true, "revision": true,
		"object_index": true, "kind": true, "resource_version": true, "input_digest": true, "result_digest": true,
		"report": true, "skip_items": true, "created_at": true}
	columnCount := 0
	for rows.Next() {
		var column string
		if err := rows.Scan(&column); err != nil {
			t.Fatal(err)
		}
		columnCount++
		if !allowed[column] {
			t.Fatalf("归档表不应含正文或 ZIP 列: %s", column)
		}
	}
	if columnCount != len(allowed) {
		t.Fatalf("归档表列数不符: %d", columnCount)
	}
	// 同账号跨任务或跨账号读取真实归档都必须 404。
	h.setActor(access.Principal{ID: ownerA, Role: access.Operator, SubjectID: unitB})
	assertCode(t, h.do(http.MethodGet, base+"/checks/"+exportID, ""), http.StatusNotFound, "not_found")
	h.setActor(access.Principal{ID: ownerA, Role: access.Operator, SubjectID: unitA})
	other := h.create(t, "op-pg-check-other", "另一任务", generationContent, generationRV)
	assertCode(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+other.TaskID+"/checks/"+exportID, ""), http.StatusNotFound, "not_found")
	var exportCount int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_checks WHERE task_id=$1 AND kind='export'`, created.TaskID).Scan(&exportCount); err != nil || exportCount != 1 {
		t.Fatalf("一次导出只应归档一次，实际 %d，%v", exportCount, err)
	}
	if !strings.HasPrefix(export.Body.String(), "PK") {
		t.Fatal("导出体不是 ZIP 字节")
	}
}
