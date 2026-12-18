package filingassistant

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestHandoffPostgresFreezeAuditImmutableAndIsolation(t *testing.T) {
	h, pool := newPostgresHarness(t)
	assistant := newFakeAssistant(t)
	h.service.assistant = assistant.client()
	created := h.create(t, "op-pg-handoff-main", "真实送审清单", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	path := handoffPath(created.TaskID)
	countRows := func(table string) int {
		t.Helper()
		var count int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM `+table).Scan(&count); err != nil {
			t.Fatalf("统计%s失败: %v", table, err)
		}
		return count
	}
	requestsBefore, auditsBefore := countRows("filing_task_requests"), countRows("filing_task_audit")
	casesBefore, prechecksBefore := countRows("business_cases"), countRows("filing_prechecks")
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusConflict, "export_required")
	if countRows("filing_task_handoffs") != 0 || auditsBefore != countRows("filing_task_audit") {
		t.Fatal("缺少真实导出不得留下handoff或审计")
	}
	export1 := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if export1.Code != http.StatusOK {
		t.Fatalf("真实导出失败: %d %s", export1.Code, export1.Body.String())
	}
	exportCheckID := export1.Header().Get("X-Filing-Check-Id")
	if exportCheckID == "" {
		t.Fatal("导出未返回归档编号")
	}
	var exportCheckDigest string
	if err := pool.QueryRow(t.Context(), `SELECT encode(result_digest,'hex') FROM filing_task_checks WHERE id=$1 AND kind='export'`, exportCheckID).Scan(&exportCheckDigest); err != nil {
		t.Fatal(err)
	}
	var updatedBefore, digestBefore string
	var currentBefore int64
	var revisionsBefore, checksBefore int
	if err := pool.QueryRow(t.Context(), `SELECT t.updated_at::text, t.current_revision, encode(r.content_digest,'hex'), (SELECT count(*) FROM filing_task_revisions WHERE task_id=t.id), (SELECT count(*) FROM filing_task_checks WHERE task_id=t.id) FROM filing_tasks t JOIN filing_task_revisions r ON r.task_id=t.id AND r.revision=t.current_revision WHERE t.id=$1`, created.TaskID).Scan(&updatedBefore, &currentBefore, &digestBefore, &revisionsBefore, &checksBefore); err != nil {
		t.Fatal(err)
	}
	// 导出归档已落库后，handoff生成不需要助手/审核提供方。
	h.service.assistant = nil
	response := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if response.Code != http.StatusCreated {
		t.Fatalf("真实冻结失败: %d %s", response.Code, response.Body.String())
	}
	var view handoffView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.HandoffID == "" || view.Kind != handoffKind || view.TaskID != created.TaskID || view.Revision != 1 || view.ObjectIndex != 0 || view.ResourceVersion != generationRV || view.ExportCheckID != exportCheckID || len(view.InputDigest) != 64 || len(view.ResultDigest) != 64 {
		t.Fatalf("真实冻结元数据错误: %+v", view)
	}
	if view.Manifest.ContractVersion != handoffContractVersion || view.Manifest.ObjectName != "教务系统" || view.Manifest.MaterialCount != 2 || view.Manifest.SheetCount != 2 || view.Manifest.ConfirmedLevel != "" || view.Manifest.Export.CheckID != exportCheckID || view.Manifest.Export.ResultDigest != exportCheckDigest || view.InputDigest != view.Manifest.Export.InputDigest {
		t.Fatalf("真实manifest快照不符: %+v digest=%s", view, exportCheckDigest)
	}
	canonical, _ := json.Marshal(view.Manifest)
	if view.ResultDigest != digestBytes(canonical) {
		t.Fatal("真实handoff结果摘要不匹配清单规范JSON")
	}
	var unitID, ownerID, taskID, exportID, inputDigest, resultDigest, manifestText string
	var revision int64
	var objectIndex int
	if err := pool.QueryRow(t.Context(), `SELECT unit_id::text, owner_user_id::text, task_id::text, revision, object_index, export_check_id::text, encode(input_digest,'hex'), encode(result_digest,'hex'), manifest::text FROM filing_task_handoffs WHERE id=$1`, view.HandoffID).Scan(&unitID, &ownerID, &taskID, &revision, &objectIndex, &exportID, &inputDigest, &resultDigest, &manifestText); err != nil {
		t.Fatal(err)
	}
	if unitID != unitA || ownerID != ownerA || taskID != created.TaskID || revision != 1 || objectIndex != 0 || exportID != exportCheckID || inputDigest != view.InputDigest || resultDigest != view.ResultDigest {
		t.Fatalf("真实归档归属、绑定或摘要不符: %s/%s/%s r%d o%d export%s", unitID, ownerID, taskID, revision, objectIndex, exportID)
	}
	var persisted handoffManifest
	if err := json.Unmarshal([]byte(manifestText), &persisted); err != nil || !reflect.DeepEqual(persisted, view.Manifest) {
		t.Fatalf("真实manifest回读不符: %s %v", manifestText, err)
	}
	for _, forbidden := range []string{"生成测试大学", "学生数据", "非法甲", "选课数据", "非法乙", "PK", "submitted", "submission", "accepted", "signed", "sealed", "approved", "proposal", "prompt", "issues", "original_bytes"} {
		if strings.Contains(manifestText, forbidden) || strings.Contains(response.Body.String(), forbidden) {
			t.Fatalf("清单归档或响应包含正文、文件、内部或正式状态: %s", forbidden)
		}
	}
	var forbiddenColumns int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='filing_task_handoffs' AND column_name IN ('submitted_at','submission_id','accepted_at','signed_at','sealed_at','approved_at','body','content','original_bytes','file_bytes','prompt','issues','conclusions')`).Scan(&forbiddenColumns); err != nil || forbiddenColumns != 0 {
		t.Fatalf("handoff表不应含正文、文件或正式办理状态列: %d %v", forbiddenColumns, err)
	}
	var auditAction, auditOperation, auditActor, auditSource string
	var auditTask string
	var changed bool
	var baseRevision, resultRevision int64
	if err := pool.QueryRow(t.Context(), `SELECT action, operation_id, actor_user_id::text, task_id::text, base_revision, result_revision, changed, source FROM filing_task_audit WHERE action='handoff' AND task_id=$1`, created.TaskID).Scan(&auditAction, &auditOperation, &auditActor, &auditTask, &baseRevision, &resultRevision, &changed, &auditSource); err != nil {
		t.Fatal(err)
	}
	if auditAction != "handoff" || auditOperation != view.HandoffID || auditActor != ownerA || auditTask != created.TaskID || baseRevision != 1 || resultRevision != 1 || changed || auditSource != "handoff_manifest" {
		t.Fatalf("handoff审计不符: %s %s %s %s %d %d %v %s", auditAction, auditOperation, auditActor, auditTask, baseRevision, resultRevision, changed, auditSource)
	}
	var updatedAfter, digestAfter string
	var current int64
	if err := pool.QueryRow(t.Context(), `SELECT t.updated_at::text, t.current_revision, encode(r.content_digest,'hex') FROM filing_tasks t JOIN filing_task_revisions r ON r.task_id=t.id AND r.revision=t.current_revision WHERE t.id=$1`, created.TaskID).Scan(&updatedAfter, &current, &digestAfter); err != nil {
		t.Fatal(err)
	}
	if updatedAfter != updatedBefore || current != 1 || digestAfter != digestBefore || countRows("filing_task_revisions") != revisionsBefore || countRows("filing_task_checks") != checksBefore || countRows("filing_task_requests") != requestsBefore || countRows("filing_task_audit") != auditsBefore+1 || countRows("business_cases") != casesBefore || countRows("filing_prechecks") != prechecksBefore {
		t.Fatal("handoff必须只新增归档和handoff元数据审计，不得改任务/修订/请求/检查/正式业务表")
	}
	// GET与POST同形且真实跨归属404。
	read := h.do(http.MethodGet, path+"/"+view.HandoffID, "")
	if read.Code != http.StatusOK || read.Body.String() != response.Body.String() {
		t.Fatalf("真实GET应与冻结响应同形: %d %s", read.Code, read.Body.String())
	}
	h.setActor(accessPrincipal(ownerB, unitA))
	assertCode(t, h.do(http.MethodGet, path+"/"+view.HandoffID, ""), http.StatusNotFound, "not_found")
	h.setActor(accessPrincipal(ownerA, unitB))
	assertCode(t, h.do(http.MethodGet, path+"/"+view.HandoffID, ""), http.StatusNotFound, "not_found")
	h.setActor(accessPrincipal(ownerA, unitA))
	// 修订推进后旧handoff原样可读；未导出新修订不得复用旧导出；再导出后冻结新修订不改旧记录。
	h.service.assistant = assistant.client()
	if saved := h.do(http.MethodPost, base+"/save", saveBody(t, "op-pg-handoff-save", 1, contentB, "manual", "后续修改", generationRV)); saved.Code != http.StatusOK {
		t.Fatalf("推进修订失败: %d %s", saved.Code, saved.Body.String())
	}
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 2, nil)), http.StatusConflict, "export_required")
	if old := h.do(http.MethodGet, path+"/"+view.HandoffID, ""); old.Body.String() != response.Body.String() {
		t.Fatal("真实旧handoff在新修订后必须不可变")
	}
	export2 := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 2}))
	if export2.Code != http.StatusOK || export2.Header().Get("X-Filing-Check-Id") == "" {
		t.Fatalf("新修订导出失败: %d %s", export2.Code, export2.Body.String())
	}
	secondResp := h.do(http.MethodPost, path, deepRequestBody(t, 2, nil))
	if secondResp.Code != http.StatusCreated {
		t.Fatal(secondResp.Code, secondResp.Body.String())
	}
	var second handoffView
	_ = json.Unmarshal(secondResp.Body.Bytes(), &second)
	if second.HandoffID == view.HandoffID || second.Revision != 2 || second.ExportCheckID != export2.Header().Get("X-Filing-Check-Id") {
		t.Fatalf("新修订应引用新导出且生成独立handoff: %+v", second)
	}
	if old := h.do(http.MethodGet, path+"/"+view.HandoffID, ""); old.Code != http.StatusOK || old.Body.String() != response.Body.String() {
		t.Fatal("真实新导出/新handoff不得改旧handoff内容")
	}
	// 同归属复合外键拒绝把taskA导出挂到taskB。
	other := h.create(t, "op-pg-handoff-other-task", "另一任务", generationContent, generationRV)
	_, err := pool.Exec(t.Context(), `INSERT INTO filing_task_handoffs (task_id,unit_id,owner_user_id,revision,object_index,resource_version,export_check_id,input_digest,result_digest,manifest) SELECT $1,unit_id,owner_user_id,1,object_index,resource_version,export_check_id,input_digest,result_digest,manifest FROM filing_task_handoffs WHERE id=$2`, other.TaskID, view.HandoffID)
	if err == nil {
		t.Fatal("复合外键必须拒绝跨任务/跨归属的导出关联")
	}
}

func TestHandoffPostgresQuotaAuthority(t *testing.T) {
	h, pool := newPostgresHarness(t)
	assistant := newFakeAssistant(t)
	h.service.assistant = assistant.client()
	created := h.create(t, "op-pg-handoff-quota", "真实冻结配额", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	export := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if export.Code != http.StatusOK {
		t.Fatal(export.Code, export.Body.String())
	}
	first := h.do(http.MethodPost, handoffPath(created.TaskID), deepRequestBody(t, 1, nil))
	if first.Code != http.StatusCreated {
		t.Fatal(first.Code, first.Body.String())
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_handoffs (task_id,unit_id,owner_user_id,revision,object_index,resource_version,export_check_id,input_digest,result_digest,manifest) SELECT task_id,unit_id,owner_user_id,revision,object_index,resource_version,export_check_id,input_digest,result_digest,manifest FROM filing_task_handoffs, generate_series(1,99) WHERE task_id=$1`, created.TaskID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_handoffs WHERE task_id=$1`, created.TaskID).Scan(&count); err != nil || count != maxHandoffsPerTask {
		t.Fatalf("配额准备应有100行: %d %v", count, err)
	}
	var auditsBefore int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_audit WHERE task_id=$1`, created.TaskID).Scan(&auditsBefore); err != nil {
		t.Fatal(err)
	}
	assertQuotaResponse(t, h.do(http.MethodPost, handoffPath(created.TaskID), deepRequestBody(t, 1, nil)), quotaDimensionHandoffs, maxHandoffsPerTask)
	_, err := h.service.store.createHandoff(t.Context(), unitA, ownerA, handoffCreateCommand{TaskID: created.TaskID, Revision: 1, ObjectIndex: 0, ResourceVersion: generationRV, ObjectName: "x", SheetCount: 2})
	var exceeded *quotaExceeded
	if !errors.As(err, &exceeded) || exceeded.Dimension != quotaDimensionHandoffs || exceeded.Limit != maxHandoffsPerTask {
		t.Fatalf("权威冻结事务必须拒绝配额: %v", err)
	}
	var after int
	var auditsAfter int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_handoffs WHERE task_id=$1`, created.TaskID).Scan(&after); err != nil || after != maxHandoffsPerTask {
		t.Fatalf("配额拒绝不得新增handoff: %d %v", after, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_audit WHERE task_id=$1`, created.TaskID).Scan(&auditsAfter); err != nil || auditsAfter != auditsBefore {
		t.Fatalf("配额拒绝不得新增审计: %d/%d %v", auditsBefore, auditsAfter, err)
	}
}
