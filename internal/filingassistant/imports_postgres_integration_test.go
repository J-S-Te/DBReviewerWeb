package filingassistant

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

// TestImportPostgresLifecycle 核对迁移151、原件受保护存储、原子采纳、幂等、审计和撤销冲突的真实数据库语义。
// 参数 t 需要隔离 PostgreSQL 测试上下文；未配置 DSN 时跳过。
// 返回值 无，SQL/约束/归档/撤回与内存行为不一致时失败。
func TestImportPostgresLifecycle(t *testing.T) {
	h, pool := newPostgresHarness(t)
	reviewer := newFakeReviewer(t)
	assistant := newFakeAssistant(t)
	assistant.rawProposal = importTestProposals(t, generationRV)
	h.service.reviewer = reviewer.client()
	h.service.assistant = assistant.client()
	original := testDOCX(t, "postgres-original")
	created := h.create(t, "op-pg-import-create-1", "真实导入", importTaskContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	view := mustImportView(t, uploadImport(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "真实备案表.docx", original))
	if view.FileName != "真实备案表.docx" || view.FileDigest != digestBytes(original) {
		t.Fatalf("真实导入返回元数据错误: %+v", view)
	}
	var originalSize int
	var storedDigest, extractionStatus, reviewerRevision, resourceVersion, guideVersion, mappingVersion, extractionRawStatus, proposalRawVersion, countsRaw string
	if err := pool.QueryRow(t.Context(), `SELECT octet_length(original_bytes), encode(file_digest,'hex'), extraction_status, reviewer_revision,
		resource_version, guide_version, mapping_version, extraction->>'status', proposal->>'resourceVersion', counts::text
		FROM filing_task_imports WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`,
		view.ImportID, created.TaskID, unitA, ownerA).Scan(&originalSize, &storedDigest, &extractionStatus, &reviewerRevision,
		&resourceVersion, &guideVersion, &mappingVersion, &extractionRawStatus, &proposalRawVersion, &countsRaw); err != nil {
		t.Fatal(err)
	}
	if originalSize != len(original) || storedDigest != digestBytes(original) || extractionStatus != "extracted" || reviewerRevision != "review-build-test-01" ||
		resourceVersion != generationRV || guideVersion != "2026.2" || mappingVersion != "2026.12.1" || extractionRawStatus != "extracted" || proposalRawVersion != generationRV {
		t.Fatalf("导入归档列不符: %d %s %s %s %s %s %s %s %s", originalSize, storedDigest, extractionStatus, reviewerRevision, resourceVersion, guideVersion, mappingVersion, extractionRawStatus, proposalRawVersion)
	}
	var counts extractionProposalCounts
	if err := json.Unmarshal([]byte(countsRaw), &counts); err != nil || counts.Total != 10 || counts.Ready != 8 {
		t.Fatalf("真实 counts 归档不符: %s %v", countsRaw, err)
	}
	// 查询与原件的正常鉴权路径均不额外泄露内部来源；原件二进制与摘要一致。
	loaded := h.do(http.MethodGet, base+"/imports/"+view.ImportID, "")
	if loaded.Code != http.StatusOK || bytes.Contains(loaded.Body.Bytes(), []byte("postgres-original")) {
		t.Fatalf("真实导入读取异常或泄露原件内容: %d", loaded.Code)
	}
	orig := h.do(http.MethodGet, base+"/imports/"+view.ImportID+"/original", "")
	if orig.Code != http.StatusOK || !bytes.Equal(orig.Body.Bytes(), original) {
		t.Fatalf("真实原件下载不符: %d", orig.Code)
	}
	applyBody := applyRequestBody(t, 1, "op-pg-import-apply-1", "p-unit", "p-object", "p-data-category", 1, "p-data-name", 0)
	applied := postImportAction(t, h, created.TaskID, view.ImportID, "apply", applyBody)
	if applied.Code != http.StatusOK {
		t.Fatalf("真实采纳失败: %d %s", applied.Code, applied.Body.String())
	}
	var receipt Receipt
	_ = json.Unmarshal(applied.Body.Bytes(), &receipt)
	if receipt.Revision != 2 {
		t.Fatalf("真实采纳回执错误: %+v", receipt)
	}
	var currentRevision, revisionCount, requestCount, auditCount int64
	if err := pool.QueryRow(t.Context(), `SELECT current_revision FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&currentRevision); err != nil || currentRevision != 2 {
		t.Fatalf("真实任务未推进到2: %d %v", currentRevision, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID).Scan(&revisionCount); err != nil || revisionCount != 2 {
		t.Fatalf("真实修订数错误: %d %v", revisionCount, err)
	}
	var source string
	if err := pool.QueryRow(t.Context(), `SELECT source FROM filing_task_revisions WHERE task_id=$1 AND revision=2`, created.TaskID).Scan(&source); err != nil || source != actionExtractionApply {
		t.Fatalf("采纳来源错误: %s %v", source, err)
	}
	var proposalText, changesText string
	var beforeRev, resultRev int64
	if err := pool.QueryRow(t.Context(), `SELECT proposal_ids::text, changes::text, before_revision, result_revision
		FROM filing_task_import_applications WHERE import_id=$1 AND task_id=$2 AND undone_at IS NULL`, view.ImportID, created.TaskID).
		Scan(&proposalText, &changesText, &beforeRev, &resultRev); err != nil {
		t.Fatal(err)
	}
	var proposalIDs []string
	var changes []fieldChange
	if err := json.Unmarshal([]byte(proposalText), &proposalIDs); err != nil || len(proposalIDs) != 4 {
		t.Fatalf("真实采纳批次候选列表错误: %s %v", proposalText, err)
	}
	if err := json.Unmarshal([]byte(changesText), &changes); err != nil || len(changes) != 8 || beforeRev != 1 || resultRev != 2 {
		t.Fatalf("真实采纳批次变更错误: len=%d before=%d result=%d %v", len(changes), beforeRev, resultRev, err)
	}
	foundNewSheet := false
	foundUnitPropagation := 0
	for _, change := range changes {
		if change.Scope == "sheet" && change.FieldID == "form_t6_03_category" && change.Before == nil && change.After == "重要数据" && change.SheetIndex != nil && *change.SheetIndex == 1 {
			foundNewSheet = true
		}
		if change.Scope == "object" && change.FieldID == "report_sign_unit" && change.After == "新大学名称" {
			foundUnitPropagation++
		}
	}
	if !foundNewSheet || foundUnitPropagation != 2 {
		t.Fatalf("真实变更 before/after 或跨对象同步未持久化: %+v", changes)
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_requests WHERE task_id=$1 AND action=$2 AND operation_id=$3 AND result_revision=2`,
		created.TaskID, actionExtractionApply, "op-pg-import-apply-1").Scan(&requestCount); err != nil || requestCount != 1 {
		t.Fatalf("真实采纳幂等回执未持久化: %d %v", requestCount, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_audit WHERE task_id=$1 AND action=$2 AND operation_id=$3 AND base_revision=1 AND result_revision=2 AND changed=true`,
		created.TaskID, actionExtractionApply, "op-pg-import-apply-1").Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("真实采纳审计不符: %d %v", auditCount, err)
	}
	// 真实事务的相同请求重放与同号异内容。
	replay := postImportAction(t, h, created.TaskID, view.ImportID, "apply", applyBody)
	if replay.Code != http.StatusOK || replay.Body.String() != applied.Body.String() {
		t.Fatalf("真实采纳重放不一致: %d %s", replay.Code, replay.Body.String())
	}
	assertCode(t, postImportAction(t, h, created.TaskID, view.ImportID, "apply", applyRequestBody(t, 1, "op-pg-import-apply-1", "p-object")), http.StatusConflict, "operation_conflict")
	assertCode(t, postImportAction(t, h, created.TaskID, view.ImportID, "apply", applyRequestBody(t, 2, "op-pg-import-apply-stale", "p-data-name", 0)), http.StatusConflict, "import_stale")
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_import_applications WHERE import_id=$1`, view.ImportID).Scan(&requestCount); err != nil || requestCount != 1 {
		t.Fatalf("重放/冲突不得重复写批次: %d %v", requestCount, err)
	}
	// 撤销派生新修订、恢复精确旧内容并将批次标记为已撤销。
	undo := postImportAction(t, h, created.TaskID, view.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 2, "operationId": "op-pg-import-undo-1"}))
	if undo.Code != http.StatusOK {
		t.Fatalf("真实撤销失败: %d %s", undo.Code, undo.Body.String())
	}
	_ = json.Unmarshal(undo.Body.Bytes(), &receipt)
	if receipt.Revision != 3 || h.getTask(t, created.TaskID).Source != actionExtractionUndo {
		t.Fatalf("真实撤销回执或来源错误: %+v", receipt)
	}
	var undoneRevision int64
	var undoneOperation string
	if err := pool.QueryRow(t.Context(), `SELECT undone_by_revision, undone_operation_id FROM filing_task_import_applications WHERE import_id=$1 AND undone_at IS NOT NULL`,
		view.ImportID).Scan(&undoneRevision, &undoneOperation); err != nil || undoneRevision != 3 || undoneOperation != "op-pg-import-undo-1" {
		t.Fatalf("真实撤销批次标记不符: %d %s %v", undoneRevision, undoneOperation, err)
	}
	var contentRow string
	if err := pool.QueryRow(t.Context(), `SELECT content::text FROM filing_task_revisions WHERE task_id=$1 AND revision=3`, created.TaskID).Scan(&contentRow); err != nil {
		t.Fatal(err)
	}
	restoredContent, err := decodeStoredContent([]byte(contentRow))
	if err != nil || restoredContent.Objects[0].Sheets[1]["form_t6_03_category"] != "" || restoredContent.Shared["form_cover_unit_name"] != "旧大学名称" {
		t.Fatalf("真实撤销内容未恢复精确 before: %s %v", contentRow, err)
	}
	if replayUndo := postImportAction(t, h, created.TaskID, view.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 2, "operationId": "op-pg-import-undo-1"})); replayUndo.Code != http.StatusOK || replayUndo.Body.String() != undo.Body.String() {
		t.Fatalf("真实撤销重放不一致: %d %s", replayUndo.Code, replayUndo.Body.String())
	}
	assertCode(t, postImportAction(t, h, created.TaskID, view.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 3, "operationId": "op-pg-import-undo-empty"})), http.StatusConflict, "nothing_to_undo")
	// 第二个真实任务：采纳后用户修改了一个目标字段，撤销整批拒绝且数据库不写入。
	second := h.create(t, "op-pg-import-create-2", "撤销冲突", importTaskContent, generationRV)
	secondImport := mustImportView(t, uploadImport(t, h, second.TaskID, importRequestJSON(1, "filing_form", nil), "second.docx", original))
	secondBase := "/api/operator/filing-assistant/tasks/" + second.TaskID
	if response := postImportAction(t, h, second.TaskID, secondImport.ImportID, "apply", applyRequestBody(t, 1, "op-pg-import-apply-2", "p-object", "p-data-category", 1)); response.Code != http.StatusOK {
		t.Fatalf("第二任务采纳失败: %d %s", response.Code, response.Body.String())
	}
	_, modified := decodeTaskContent(t, h, second.TaskID)
	modified.Objects[0].Values["report_title_name"] = "数据库后续编辑"
	modified.Objects[0].Sheets[1]["form_t6_03_category"] = "数据库后续类别"
	saveModifiedContent(t, h, second.TaskID, 2, "op-pg-import-user-edit", modified)
	_, beforeConflict := decodeTaskContent(t, h, second.TaskID)
	conflict := assertCode(t, postImportAction(t, h, second.TaskID, secondImport.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 3, "operationId": "op-pg-import-undo-conflict"})), http.StatusConflict, "undo_conflict")
	conflicts, ok := conflict["conflicts"].([]any)
	if !ok || len(conflicts) != 2 {
		t.Fatalf("真实数据库 undo_conflict 定位错误: %v", conflict)
	}
	_, stillModified := decodeTaskContent(t, h, second.TaskID)
	if !reflect.DeepEqual(stillModified, beforeConflict) || h.getTask(t, second.TaskID).CurrentRevision != 3 {
		t.Fatal("真实数据库撤销冲突仍改写内容或修订")
	}
	var active int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_import_applications WHERE import_id=$1 AND undone_at IS NULL`, secondImport.ImportID).Scan(&active); err != nil || active != 1 {
		t.Fatalf("撤销冲突不得把批次标成已撤销: %d %v", active, err)
	}
	_ = secondBase
}
