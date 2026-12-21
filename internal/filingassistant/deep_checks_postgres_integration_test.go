package filingassistant

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestDeepCheckPostgresArchiveAuditProjectionAndReadOnly(t *testing.T) {
	h, pool := newPostgresHarness(t)
	archive, _, _ := deepArchive(t, "postgres-deep-form-original", "postgres-deep-report-original", true)
	assistant := newFakeAssistant(t)
	assistant.archive = archive
	reviewer := newFakeDeepReviewer(t)
	reviewer.set(deepSuccessEvents(t, true), 0, "application/x-ndjson")
	h.service.assistant = assistant.client()
	h.service.deepReviewer = reviewer.gateway()
	created := h.create(t, "op-pg-deep-create", "真实深度自查", generationContent, generationRV)
	path := deepCheckPath(created.TaskID)
	var createdUpdatedAt, beforeDigest string
	if err := pool.QueryRow(t.Context(), `SELECT updated_at::text, encode(r.content_digest,'hex') FROM filing_tasks t JOIN filing_task_revisions r ON r.task_id=t.id AND r.revision=t.current_revision WHERE t.id=$1`, created.TaskID).Scan(&createdUpdatedAt, &beforeDigest); err != nil {
		t.Fatal(err)
	}
	countRows := func(table string) int {
		t.Helper()
		var count int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM `+table).Scan(&count); err != nil {
			t.Fatalf("统计%s失败: %v", table, err)
		}
		return count
	}
	requestBefore, auditBefore := countRows("filing_task_requests"), countRows("filing_task_audit")
	casesBefore, prechecksBefore := countRows("business_cases"), countRows("filing_prechecks")
	response := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if response.Code != http.StatusCreated {
		t.Fatalf("真实归档失败: %d %s", response.Code, response.Body.String())
	}
	var view deepCheckView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Status != deepCheckComplete || view.Revision != 1 || view.ObjectIndex != 0 || len(view.Conclusions) != 1 || len(view.Issues) != 1 {
		t.Fatalf("真实检查投影错误: %+v", view)
	}
	var unitID, ownerID, taskID, resourceVersion, inputDigest, resultDigest, status, coverage, conclusions, issues string
	var revision int64
	var objectIndex int
	if err := pool.QueryRow(t.Context(), `SELECT unit_id::text, owner_user_id::text, task_id::text, revision, object_index, resource_version,
		encode(input_digest,'hex'), encode(result_digest,'hex'), status, coverage::text, conclusions::text, issues::text
		FROM filing_task_deep_checks WHERE id=$1`, view.CheckID).Scan(&unitID, &ownerID, &taskID, &revision, &objectIndex, &resourceVersion, &inputDigest, &resultDigest, &status, &coverage, &conclusions, &issues); err != nil {
		t.Fatal(err)
	}
	if unitID != unitA || ownerID != ownerA || taskID != created.TaskID || revision != 1 || objectIndex != 0 || resourceVersion != generationRV || inputDigest != view.InputDigest || resultDigest != view.ResultDigest || status != deepCheckComplete {
		t.Fatalf("库内归属、版本或摘要不符: %s/%s/%s r%d o%d rv%s in%s out%s status%s", unitID, ownerID, taskID, revision, objectIndex, resourceVersion, inputDigest, resultDigest, status)
	}
	for _, stored := range []string{coverage, conclusions, issues} {
		for _, forbidden := range []string{"INTERNAL_", "postgres-deep-form-original", "postgres-deep-report-original", "rawModel", "relationWindows", "ruleExecutions", "usage", "modelContent", "prompt"} {
			if strings.Contains(stored, forbidden) {
				t.Fatalf("真实归档包含内部过程、未发布项或原文 %s: %s", forbidden, stored)
			}
		}
	}
	var storedCoverage deepCheckCoverage
	var storedConclusions []deepCheckConclusion
	var storedIssues []deepCheckIssue
	if err := json.Unmarshal([]byte(coverage), &storedCoverage); err != nil || json.Unmarshal([]byte(conclusions), &storedConclusions) != nil || json.Unmarshal([]byte(issues), &storedIssues) != nil || storedCoverage.Status != deepCheckComplete || len(storedConclusions) != 1 || len(storedIssues) != 1 {
		t.Fatalf("归档投影不能回读: %v %s %s %s", err, coverage, conclusions, issues)
	}
	var forbiddenColumns int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='filing_task_deep_checks' AND column_name IN ('original_bytes','original','proposal','extraction','raw_stream','raw_ndjson','checks','usage','model_content','content','prompt')`).Scan(&forbiddenColumns); err != nil || forbiddenColumns != 0 {
		t.Fatalf("检查表不得保存原件、完整提取、模型过程或提示词列: %d %v", forbiddenColumns, err)
	}
	if requestBefore != countRows("filing_task_requests") || auditBefore+1 != countRows("filing_task_audit") || casesBefore != countRows("business_cases") || prechecksBefore != countRows("filing_prechecks") {
		t.Fatal("深度自查应只新增一条元数据审计，不创建请求回执、正式案件或预审记录")
	}
	var action, operationID, source string
	var actorID, auditTask string
	var changed bool
	var baseRevision, resultRevision int64
	if err := pool.QueryRow(t.Context(), `SELECT action, operation_id, actor_user_id::text, task_id::text, base_revision, result_revision, changed, source FROM filing_task_audit WHERE action='deep_check' AND task_id=$1`, created.TaskID).Scan(&action, &operationID, &actorID, &auditTask, &baseRevision, &resultRevision, &changed, &source); err != nil {
		t.Fatal(err)
	}
	if action != "deep_check" || operationID != view.CheckID || actorID != ownerA || auditTask != created.TaskID || baseRevision != 1 || resultRevision != 1 || changed || source != "deep_selfcheck" {
		t.Fatalf("深度自查审计不符: %s %s %s %s %d %d %v %s", action, operationID, actorID, auditTask, baseRevision, resultRevision, changed, source)
	}
	var afterUpdatedAt, afterDigest string
	var current int64
	var revisions int
	if err := pool.QueryRow(t.Context(), `SELECT t.updated_at::text, t.current_revision, encode(r.content_digest,'hex'), (SELECT count(*) FROM filing_task_revisions WHERE task_id=t.id) FROM filing_tasks t JOIN filing_task_revisions r ON r.task_id=t.id AND r.revision=t.current_revision WHERE t.id=$1`, created.TaskID).Scan(&afterUpdatedAt, &current, &afterDigest, &revisions); err != nil {
		t.Fatal(err)
	}
	if afterUpdatedAt != createdUpdatedAt || beforeDigest != afterDigest || current != 1 || revisions != 1 {
		t.Fatal("深度自查不得改任务更新时间、草稿内容或修订链")
	}
	// 任务前进不改变历史：旧检查仍按原归属读取，库中status不变。
	if saved := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/save", saveBody(t, "op-pg-deep-save", 1, contentB, "manual", "后续修改", generationRV)); saved.Code != http.StatusOK {
		t.Fatalf("任务后续保存失败: %d %s", saved.Code, saved.Body.String())
	}
	old := h.do(http.MethodGet, path+"/"+view.CheckID, "")
	if old.Code != http.StatusOK || old.Body.String() != response.Body.String() {
		t.Fatalf("真实数据库旧检查应不可变可读: %d %s", old.Code, old.Body.String())
	}
	if err := pool.QueryRow(t.Context(), `SELECT status FROM filing_task_deep_checks WHERE id=$1`, view.CheckID).Scan(&status); err != nil || status != deepCheckComplete {
		t.Fatalf("任务前进后检查记录状态被改变: %s %v", status, err)
	}
	h.setActor(accessPrincipal(ownerB, unitA))
	assertCode(t, h.do(http.MethodGet, path+"/"+view.CheckID, ""), http.StatusNotFound, "not_found")
	h.setActor(accessPrincipal(ownerA, unitB))
	assertCode(t, h.do(http.MethodGet, path+"/"+view.CheckID, ""), http.StatusNotFound, "not_found")
}

func TestDeepCheckPostgresQuotaAuthority(t *testing.T) {
	h, pool := newPostgresHarness(t)
	archive, _, _ := deepArchive(t, "quota-form", "quota-report", false)
	assistant := newFakeAssistant(t)
	assistant.archive = archive
	reviewer := newFakeDeepReviewer(t)
	reviewer.set(deepSuccessEvents(t, false), 0, "application/x-ndjson")
	h.service.assistant = assistant.client()
	h.service.deepReviewer = reviewer.gateway()
	created := h.create(t, "op-pg-deep-quota", "真实配额", generationContent, generationRV)
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_deep_checks (task_id,unit_id,owner_user_id,revision,object_index,resource_version,input_digest,result_digest,status,coverage,conclusions,issues)
		SELECT $1,$2,$3,1,0,$4,decode(repeat('00',32),'hex'),decode(repeat('00',32),'hex'),'partial','{"status":"partial","gaps":[],"limitations":[],"reviewed":0,"unresolved":0}'::jsonb,'[]'::jsonb,'[]'::jsonb FROM generate_series(1,100)`, created.TaskID, unitA, ownerA, generationRV); err != nil {
		t.Fatal(err)
	}
	var auditsBefore int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_audit WHERE task_id=$1`, created.TaskID).Scan(&auditsBefore); err != nil {
		t.Fatal(err)
	}
	assertQuotaResponse(t, h.do(http.MethodPost, deepCheckPath(created.TaskID), deepRequestBody(t, 1, nil)), quotaDimensionDeepChecks, maxDeepChecksPerTask)
	if assistant.count(http.MethodPost, "/v1/documents/export") != 0 || reviewer.count() != 0 {
		t.Fatal("真实配额满额应在调用助手导出与审核前拒绝")
	}
	_, err := h.service.store.createDeepCheck(t.Context(), unitA, ownerA, storedDeepCheck{TaskID: created.TaskID, Revision: 1, ObjectIndex: 0, ResourceVersion: generationRV, InputDigest: digestBytes([]byte("input")), ResultDigest: digestBytes([]byte("result")), Result: deepCheckResult{Status: deepCheckPartial, Coverage: deepCheckCoverage{Status: deepCheckPartial}}})
	var exceeded *quotaExceeded
	if !errors.As(err, &exceeded) || exceeded.Dimension != quotaDimensionDeepChecks || exceeded.Limit != maxDeepChecksPerTask {
		t.Fatalf("真实事务内必须再次拒绝配额，实际%v", err)
	}
	var count, auditsAfter int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1`, created.TaskID).Scan(&count); err != nil || count != maxDeepChecksPerTask {
		t.Fatalf("配额拒绝不得插入记录: %d %v", count, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_audit WHERE task_id=$1`, created.TaskID).Scan(&auditsAfter); err != nil || auditsAfter != auditsBefore {
		t.Fatalf("配额拒绝不得留审计: %d/%d %v", auditsBefore, auditsAfter, err)
	}
}
