package filingassistant

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestRefreshResourceVersionPostgresEncryptedAuditOldArtifactsAndReplay(t *testing.T) {
	h, pool := newPostgresHarness(t)
	protector := newFilingTestProtector(t)
	enableFilingEncryption(h, protector)
	fake := newFakeAssistant(t)
	fake.currentRV = generationRVOld
	archive, _, _ := deepArchive(t, "refresh-old-form", "refresh-old-report", true)
	fake.archive = archive
	deepReviewer := newFakeDeepReviewer(t)
	deepReviewer.set(deepSuccessEvents(t, true), 0, "application/x-ndjson")
	h.service.assistant = fake.client()
	h.service.deepReviewer = deepReviewer.gateway()
	created := h.create(t, "op-pg-refresh-create", "真实刷新资源版本", generationContent, generationRVOld)
	baseTask := "/api/operator/filing-assistant/tasks/" + created.TaskID
	refreshPath := refreshResourcePath(created.TaskID)
	before := h.getTask(t, created.TaskID)
	// 先归档旧版本导出、深度自查、送审清单；刷新后必须仍是旧快照。
	oldExport := h.do(http.MethodPost, baseTask+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if oldExport.Code != http.StatusOK {
		t.Fatalf("准备旧导出失败: %d %s", oldExport.Code, oldExport.Body.String())
	}
	oldCheckID := oldExport.Header().Get("X-Filing-Check-Id")
	oldDeepResp := h.do(http.MethodPost, baseTask+"/deep-checks", deepRequestBody(t, 1, nil))
	if oldDeepResp.Code != http.StatusCreated {
		t.Fatalf("准备旧深度自查失败: %d %s", oldDeepResp.Code, oldDeepResp.Body.String())
	}
	var oldDeep deepCheckView
	_ = json.Unmarshal(oldDeepResp.Body.Bytes(), &oldDeep)
	oldHandoffResp := h.do(http.MethodPost, handoffPath(created.TaskID), deepRequestBody(t, 1, nil))
	if oldHandoffResp.Code != http.StatusCreated {
		t.Fatalf("准备旧handoff失败: %d %s", oldHandoffResp.Code, oldHandoffResp.Body.String())
	}
	var oldHandoff handoffView
	_ = json.Unmarshal(oldHandoffResp.Body.Bytes(), &oldHandoff)
	oldExportRow := func() string {
		var row string
		if err := pool.QueryRow(t.Context(), `SELECT row_to_json(x)::text FROM (SELECT id,kind,task_id,revision,object_index,resource_version,input_digest,result_digest,created_at FROM filing_task_checks WHERE id=$1) x`, oldCheckID).Scan(&row); err != nil {
			t.Fatal(err)
		}
		return row
	}()
	oldDeepRow := func() string {
		var row string
		if err := pool.QueryRow(t.Context(), `SELECT row_to_json(x)::text FROM (SELECT id,revision,object_index,resource_version,status,result_digest,encryption,created_at FROM filing_task_deep_checks WHERE id=$1) x`, oldDeep.CheckID).Scan(&row); err != nil {
			t.Fatal(err)
		}
		return row
	}()
	oldHandoffRow := func() string {
		var row string
		if err := pool.QueryRow(t.Context(), `SELECT row_to_json(x)::text FROM (SELECT id,revision,object_index,resource_version,export_check_id,result_digest,encryption,created_at FROM filing_task_handoffs WHERE id=$1) x`, oldHandoff.HandoffID).Scan(&row); err != nil {
			t.Fatal(err)
		}
		return row
	}()
	// 助手已发布新版本，旧任务仍固定旧版本；刷新后仅派生同一内容新修订并绑定新版本。
	fake.currentRV = refreshLatestRV
	response := h.do(http.MethodPost, refreshPath, refreshBody(t, 1, "op-pg-refresh-v1"))
	want := resourceRefreshResult{TaskID: created.TaskID, Revision: 2, PreviousResourceVersion: generationRVOld, ResourceVersion: refreshLatestRV, Changed: true}
	decodeRefreshResponse(t, response.Code, response.Body.Bytes(), want)
	after := h.getTask(t, created.TaskID)
	if after.CurrentRevision != 2 || after.ResourceVersion != refreshLatestRV || after.ContentDigest != before.ContentDigest || !reflect.DeepEqual(before.Content, after.Content) {
		t.Fatalf("真实刷新必须保留正文与原摘要: before=%+v after=%+v", before, after)
	}
	var source, mode string
	var parent int64
	var contentNull, summaryNull, summaryCipherNull bool
	var digestSame bool
	var newCipher, summaryCipher []byte
	if err := pool.QueryRow(t.Context(), `SELECT parent_revision, source, change_summary IS NULL, change_summary_ciphertext IS NULL, change_summary_ciphertext, encryption, content IS NULL, content_ciphertext, content_digest=(SELECT content_digest FROM filing_task_revisions WHERE task_id=$1 AND revision=1) FROM filing_task_revisions WHERE task_id=$1 AND revision=2`, created.TaskID).Scan(&parent, &source, &summaryNull, &summaryCipherNull, &summaryCipher, &mode, &contentNull, &newCipher, &digestSame); err != nil {
		t.Fatal(err)
	}
	if parent != 1 || source != sourceResourceRefresh || !summaryNull || summaryCipherNull || mode != encryptionModeEncrypted || !contentNull || len(newCipher) == 0 || len(summaryCipher) == 0 || !digestSame || bytes.Contains(newCipher, []byte("生成测试大学")) || bytes.Contains(summaryCipher, []byte(refreshSummary)) {
		t.Fatalf("真实刷新修订错误: parent=%d source=%s summaryNull=%v summaryCipherNull=%v mode=%s null=%v len=%d same=%v", parent, source, summaryNull, summaryCipherNull, mode, contentNull, len(newCipher), digestSame)
	}
	var oldCipher []byte
	if err := pool.QueryRow(t.Context(), `SELECT content_ciphertext FROM filing_task_revisions WHERE task_id=$1 AND revision=1`, created.TaskID).Scan(&oldCipher); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(oldCipher, newCipher) {
		t.Fatal("刷新必须使用新修订作用域重新加密，而非复制密文")
	}
	if oldVersion := h.do(http.MethodGet, baseTask+"/versions/1", ""); oldVersion.Code != http.StatusOK || oldVersion.Body.String() == "" {
		t.Fatal("刷新后旧修订仍应可解密读取")
	}
	var action, operationID, auditSource string
	var changed bool
	var baseRevision, resultRevision int64
	if err := pool.QueryRow(t.Context(), `SELECT action, operation_id, base_revision, result_revision, changed, source FROM filing_task_audit WHERE task_id=$1 AND operation_id=$2`, created.TaskID, "op-pg-refresh-v1").Scan(&action, &operationID, &baseRevision, &resultRevision, &changed, &auditSource); err != nil {
		t.Fatal(err)
	}
	if action != actionSave || operationID != "op-pg-refresh-v1" || baseRevision != 1 || resultRevision != 2 || !changed || auditSource != sourceResourceRefresh {
		t.Fatalf("刷新审计不符: %s %s %d->%d changed=%v source=%s", action, operationID, baseRevision, resultRevision, changed, auditSource)
	}
	var auditJSON, requestJSON string
	if err := pool.QueryRow(t.Context(), `SELECT row_to_json(a)::text FROM filing_task_audit a WHERE operation_id=$1 AND task_id=$2`, "op-pg-refresh-v1", created.TaskID).Scan(&auditJSON); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT row_to_json(r)::text FROM filing_task_requests r WHERE operation_id=$1 AND task_id=$2`, "op-pg-refresh-v1", created.TaskID).Scan(&requestJSON); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(auditJSON, "生成测试大学") || strings.Contains(requestJSON, "生成测试大学") {
		t.Fatal("刷新审计/请求摘要不得含正文")
	}
	// 旧导出/深度自查/handoff行原样保留旧revision+旧resourceVersion；不会被静默重绑或删除。
	if oldExportRow != func() string {
		var row string
		_ = pool.QueryRow(t.Context(), `SELECT row_to_json(x)::text FROM (SELECT id,kind,task_id,revision,object_index,resource_version,input_digest,result_digest,created_at FROM filing_task_checks WHERE id=$1) x`, oldCheckID).Scan(&row)
		return row
	}() {
		t.Fatal("旧导出归档被刷新修改")
	}
	if oldDeepRow != func() string {
		var row string
		_ = pool.QueryRow(t.Context(), `SELECT row_to_json(x)::text FROM (SELECT id,revision,object_index,resource_version,status,result_digest,encryption,created_at FROM filing_task_deep_checks WHERE id=$1) x`, oldDeep.CheckID).Scan(&row)
		return row
	}() {
		t.Fatal("旧深度自查归档被刷新修改")
	}
	if oldHandoffRow != func() string {
		var row string
		_ = pool.QueryRow(t.Context(), `SELECT row_to_json(x)::text FROM (SELECT id,revision,object_index,resource_version,export_check_id,result_digest,encryption,created_at FROM filing_task_handoffs WHERE id=$1) x`, oldHandoff.HandoffID).Scan(&row)
		return row
	}() {
		t.Fatal("旧handoff归档被刷新修改")
	}
	if oldRead := h.do(http.MethodGet, handoffPath(created.TaskID)+"/"+oldHandoff.HandoffID, ""); oldRead.Code != http.StatusOK || oldRead.Body.String() != oldHandoffResp.Body.String() {
		t.Fatal("旧handoff刷新后应原样可读且仍标旧版本")
	}
	if oldDeepRead := h.do(http.MethodGet, baseTask+"/deep-checks/"+oldDeep.CheckID, ""); oldDeepRead.Code != http.StatusOK || oldDeepRead.Body.String() != oldDeepResp.Body.String() {
		t.Fatal("旧深度自查刷新后应原样可读")
	}
	// 新修订/新版本不会复用旧版本导出作为自己的送审前置。
	assertCode(t, h.do(http.MethodPost, handoffPath(created.TaskID), deepRequestBody(t, 2, nil)), http.StatusConflict, "export_required")
	newExport := h.do(http.MethodPost, baseTask+"/exports", mustEncode(t, map[string]any{"expectedRevision": 2}))
	if newExport.Code != http.StatusOK {
		t.Fatalf("新版本导出失败: %d %s", newExport.Code, newExport.Body.String())
	}
	newHandoffResp := h.do(http.MethodPost, handoffPath(created.TaskID), deepRequestBody(t, 2, nil))
	if newHandoffResp.Code != http.StatusCreated {
		t.Fatalf("新版本handoff失败: %d %s", newHandoffResp.Code, newHandoffResp.Body.String())
	}
	var newHandoff handoffView
	_ = json.Unmarshal(newHandoffResp.Body.Bytes(), &newHandoff)
	if newHandoff.Revision != 2 || newHandoff.ResourceVersion != refreshLatestRV || newHandoff.HandoffID == oldHandoff.HandoffID || newHandoff.ExportCheckID != newExport.Header().Get("X-Filing-Check-Id") {
		t.Fatalf("新handoff应绑定新修订/新版本/新导出: %+v", newHandoff)
	}
	// 幂等：任务已前进/助手之后又更新，旧操作仍返回原版本结果，计数不变。
	counts := func() (int, int, int) {
		t.Helper()
		var revs, reqs, audits int
		if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM filing_task_revisions WHERE task_id=$1),(SELECT count(*) FROM filing_task_requests WHERE task_id=$1),(SELECT count(*) FROM filing_task_audit WHERE task_id=$1)`, created.TaskID).Scan(&revs, &reqs, &audits); err != nil {
			t.Fatal(err)
		}
		return revs, reqs, audits
	}
	revsBefore, reqsBefore, auditsBefore := counts()
	fake.currentRV = refreshNextRV
	replay := h.do(http.MethodPost, refreshPath, refreshBody(t, 1, "op-pg-refresh-v1"))
	decodeRefreshResponse(t, replay.Code, replay.Body.Bytes(), want)
	if revs, reqs, audits := counts(); revs != revsBefore || reqs != reqsBefore || audits != auditsBefore {
		t.Fatalf("旧刷新重放不得写入: %d/%d/%d -> %d/%d/%d", revsBefore, reqsBefore, auditsBefore, revs, reqs, audits)
	}
	// 同号异请求冲突。
	assertCode(t, h.do(http.MethodPost, refreshPath, refreshBody(t, 2, "op-pg-refresh-v1")), http.StatusConflict, "operation_conflict")
	if revs, reqs, audits := counts(); revs != revsBefore || reqs != reqsBefore || audits != auditsBefore {
		t.Fatal("同号异请求不得写入")
	}
	// 新op推进到下一版本，再验证旧op仍原样重放。
	nextResp := h.do(http.MethodPost, refreshPath, refreshBody(t, 2, "op-pg-refresh-v2"))
	decodeRefreshResponse(t, nextResp.Code, nextResp.Body.Bytes(), resourceRefreshResult{TaskID: created.TaskID, Revision: 3, PreviousResourceVersion: refreshLatestRV, ResourceVersion: refreshNextRV, Changed: true})
	if got := h.getTask(t, created.TaskID); got.CurrentRevision != 3 || got.ResourceVersion != refreshNextRV || !reflect.DeepEqual(got.Content, after.Content) || got.ContentDigest != after.ContentDigest {
		t.Fatal("第二次刷新应再次保留同内容/摘要并加密写入")
	}
	decodeRefreshResponse(t, h.do(http.MethodPost, refreshPath, refreshBody(t, 1, "op-pg-refresh-v1")).Code, h.do(http.MethodPost, refreshPath, refreshBody(t, 1, "op-pg-refresh-v1")).Body.Bytes(), want)
	// 已为最新：changed=false且不增修订/回执/审计。
	revsBefore, reqsBefore, auditsBefore = counts()
	noChange := h.do(http.MethodPost, refreshPath, refreshBody(t, 3, "op-pg-refresh-noop"))
	decodeRefreshResponse(t, noChange.Code, noChange.Body.Bytes(), resourceRefreshResult{TaskID: created.TaskID, Revision: 3, PreviousResourceVersion: refreshNextRV, ResourceVersion: refreshNextRV, Changed: false})
	if revs, reqs, audits := counts(); revs != revsBefore || reqs != reqsBefore || audits != auditsBefore {
		t.Fatal("真实已最新刷新必须完全无写入")
	}
}
