package filingassistant

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func assertFilingJSONSemanticEqual(t *testing.T, label string, before, after []byte) {
	t.Helper()
	var left, right any
	if err := json.Unmarshal(before, &left); err != nil {
		t.Fatalf("%s回填前JSON非法: %v", label, err)
	}
	if err := json.Unmarshal(after, &right); err != nil {
		t.Fatalf("%s回填后JSON非法: %v", label, err)
	}
	if !reflect.DeepEqual(left, right) {
		t.Fatalf("%s回填前后API语义不一致", label)
	}
}

func TestFilingEncryptionPostgresBackfillReentrantAndConsistency(t *testing.T) {
	h, pool := newPostgresHarness(t)
	reviewer := newFakeReviewer(t)
	assistant := newFakeAssistant(t)
	assistant.rawProposal = importTestProposals(t, generationRV)
	archive, _, _ := deepArchive(t, "backfill-form-original", "backfill-report-original", true)
	assistant.archive = archive
	deepReviewer := newFakeDeepReviewer(t)
	deepReviewer.set(deepSuccessEvents(t, true), 0, "application/x-ndjson")
	h.service.assistant = assistant.client()
	h.service.reviewer = reviewer.client()
	h.service.deepReviewer = deepReviewer.gateway()
	created := h.create(t, "op-backfill-create", "回填一致性", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	if response := h.do(http.MethodPost, base+"/save", saveBody(t, "op-backfill-save", 1, contentB, "manual", "旧明文第二版", generationRV)); response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	original := testDOCX(t, "backfill-original-secret-marker")
	imported := mustImportView(t, uploadImport(t, h, created.TaskID, importRequestJSON(2, "filing_form", nil), "backfill-source.docx", original))
	if response := postImportAction(t, h, created.TaskID, imported.ImportID, "apply", applyRequestBody(t, 2, "op-backfill-apply", "p-data-name", 0)); response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	if response := postImportAction(t, h, created.TaskID, imported.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 3, "operationId": "op-backfill-undo"})); response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	deepResp := h.do(http.MethodPost, base+"/deep-checks", deepRequestBody(t, 4, nil))
	if deepResp.Code != http.StatusCreated {
		t.Fatal(deepResp.Code, deepResp.Body.String())
	}
	var deep deepCheckView
	_ = json.Unmarshal(deepResp.Body.Bytes(), &deep)
	if response := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 4})); response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	handoffResp := h.do(http.MethodPost, handoffPath(created.TaskID), deepRequestBody(t, 4, nil))
	if handoffResp.Code != http.StatusCreated {
		t.Fatal(handoffResp.Code, handoffResp.Body.String())
	}
	var handoff handoffView
	_ = json.Unmarshal(handoffResp.Body.Bytes(), &handoff)
	beforeTask := h.do(http.MethodGet, base, "")
	beforeVersion := h.do(http.MethodGet, base+"/versions/1", "")
	beforeImport := h.do(http.MethodGet, base+"/imports/"+imported.ImportID, "")
	beforeList := h.do(http.MethodGet, base+"/imports", "")
	beforeOriginal := h.do(http.MethodGet, base+"/imports/"+imported.ImportID+"/original", "")
	beforeDeep := h.do(http.MethodGet, base+"/deep-checks/"+deep.CheckID, "")
	beforeHandoff := h.do(http.MethodGet, handoffPath(created.TaskID)+"/"+handoff.HandoffID, "")
	beforeArchiveDownload := h.do(http.MethodGet, base+"/exports/"+handoff.ExportCheckID+"/download", "")
	if beforeArchiveDownload.Code != http.StatusOK || beforeArchiveDownload.Body.Len() == 0 {
		t.Fatalf("明文导出归档下载夹具失败: %d", beforeArchiveDownload.Code)
	}
	protector := newFilingTestProtector(t)
	enableFilingEncryption(h, protector)
	// 回填前已有钥匙也能兼容读取旧明文行，不要求停机切明文/密文。
	if mixed := h.do(http.MethodGet, base, ""); mixed.Code != http.StatusOK {
		t.Fatalf("混合模式读取旧明文失败: %d %s", mixed.Code, mixed.Body.String())
	}
	report, err := EncryptStoredFilingData(t.Context(), pool, protector)
	if err != nil {
		t.Fatalf("回填失败: %v", err)
	}
	if report.Tasks != 1 || report.Revisions != 4 || report.Imports != 1 || report.Applications != 1 || report.DeepChecks != 1 || report.Handoffs != 1 || report.ExportArchives != 1 {
		t.Fatalf("回填计数不符: %+v", report)
	}
	again, err := EncryptStoredFilingData(t.Context(), pool, protector)
	if err != nil || again != (EncryptionBackfillReport{}) {
		t.Fatalf("重复回填必须幂等跳过已密文: %+v %v", again, err)
	}
	for _, tc := range []struct {
		table, where string
		expected     int
	}{
		{"filing_tasks", "id=$1", 1}, {"filing_task_revisions", "task_id=$1", 4}, {"filing_task_imports", "task_id=$1", 1}, {"filing_task_import_applications", "task_id=$1", 1}, {"filing_task_deep_checks", "task_id=$1", 1}, {"filing_task_handoffs", "task_id=$1", 1}, {"filing_task_export_archives", "task_id=$1", 1},
	} {
		var total, done int
		condition := "encryption='encrypted_v1'"
		switch tc.table {
		case "filing_tasks":
			condition += " AND title IS NULL AND title_ciphertext IS NOT NULL"
		case "filing_task_revisions":
			condition += " AND content IS NULL AND content_ciphertext IS NOT NULL AND change_summary IS NULL AND change_summary_ciphertext IS NOT NULL"
		case "filing_task_imports":
			condition += " AND original_bytes IS NULL AND extraction IS NULL AND proposal IS NULL AND counts IS NULL AND file_name IS NULL AND original_bytes_ciphertext IS NOT NULL AND extraction_ciphertext IS NOT NULL AND proposal_ciphertext IS NOT NULL AND counts_ciphertext IS NOT NULL AND file_name_ciphertext IS NOT NULL"
		case "filing_task_import_applications":
			condition += " AND changes IS NULL AND changes_ciphertext IS NOT NULL"
		case "filing_task_deep_checks":
			condition += " AND coverage IS NULL AND conclusions IS NULL AND issues IS NULL AND coverage_ciphertext IS NOT NULL AND conclusions_ciphertext IS NOT NULL AND issues_ciphertext IS NOT NULL"
		case "filing_task_handoffs":
			condition += " AND manifest IS NULL AND manifest_ciphertext IS NOT NULL"
		case "filing_task_export_archives":
			condition += " AND archive_bytes IS NULL AND archive_ciphertext IS NOT NULL"
		}
		if err := pool.QueryRow(t.Context(), `SELECT count(*), count(*) FILTER (WHERE `+condition+`) FROM `+tc.table+` WHERE `+tc.where, created.TaskID).Scan(&total, &done); err != nil || total != tc.expected || done != tc.expected {
			t.Fatalf("%s回填比例不符: %d/%d err=%v", tc.table, done, total, err)
		}
	}
	// 回填后所有 API 的语义/原件字节与旧明文读取保持一致，摘要不变。
	afterTask := h.do(http.MethodGet, base, "")
	if afterTask.Code != http.StatusOK {
		t.Fatal(afterTask.Code, afterTask.Body.String())
	}
	assertFilingJSONSemanticEqual(t, "任务详情", beforeTask.Body.Bytes(), afterTask.Body.Bytes())
	afterVersion := h.do(http.MethodGet, base+"/versions/1", "")
	if afterVersion.Code != http.StatusOK {
		t.Fatal(afterVersion.Code, afterVersion.Body.String())
	}
	assertFilingJSONSemanticEqual(t, "历史版本", beforeVersion.Body.Bytes(), afterVersion.Body.Bytes())
	afterImport := h.do(http.MethodGet, base+"/imports/"+imported.ImportID, "")
	if afterImport.Code != http.StatusOK {
		t.Fatal(afterImport.Code, afterImport.Body.String())
	}
	assertFilingJSONSemanticEqual(t, "导入详情", beforeImport.Body.Bytes(), afterImport.Body.Bytes())
	afterList := h.do(http.MethodGet, base+"/imports", "")
	if afterList.Code != http.StatusOK {
		t.Fatal(afterList.Code, afterList.Body.String())
	}
	assertFilingJSONSemanticEqual(t, "导入历史计数", beforeList.Body.Bytes(), afterList.Body.Bytes())
	afterOriginal := h.do(http.MethodGet, base+"/imports/"+imported.ImportID+"/original", "")
	if afterOriginal.Code != http.StatusOK || !bytes.Equal(beforeOriginal.Body.Bytes(), afterOriginal.Body.Bytes()) {
		t.Fatal("回填后原件字节不一致")
	}
	afterDeep := h.do(http.MethodGet, base+"/deep-checks/"+deep.CheckID, "")
	if afterDeep.Code != http.StatusOK {
		t.Fatal(afterDeep.Code, afterDeep.Body.String())
	}
	assertFilingJSONSemanticEqual(t, "深度自查", beforeDeep.Body.Bytes(), afterDeep.Body.Bytes())
	afterHandoff := h.do(http.MethodGet, handoffPath(created.TaskID)+"/"+handoff.HandoffID, "")
	if afterHandoff.Code != http.StatusOK {
		t.Fatal(afterHandoff.Code, afterHandoff.Body.String())
	}
	assertFilingJSONSemanticEqual(t, "送审清单", beforeHandoff.Body.Bytes(), afterHandoff.Body.Bytes())
	afterArchiveDownload := h.do(http.MethodGet, base+"/exports/"+handoff.ExportCheckID+"/download", "")
	if afterArchiveDownload.Code != http.StatusOK || !bytes.Equal(beforeArchiveDownload.Body.Bytes(), afterArchiveDownload.Body.Bytes()) {
		t.Fatal("导出ZIP归档回填前后下载字节不一致")
	}
	// 摘要列保持明文时计算结果不变。
	var c1, c2 string
	_ = pool.QueryRow(t.Context(), `SELECT max(encode(content_digest,'hex')) FILTER (WHERE revision=1), max(encode(content_digest,'hex')) FILTER (WHERE revision=4) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID).Scan(&c1, &c2)
	if c1 == "" || c2 == "" || c1 == c2 {
		t.Fatal("修订摘要应保留且随明文内容变化")
	}
	var resultDigest string
	if err := pool.QueryRow(t.Context(), `SELECT encode(result_digest,'hex') FROM filing_task_deep_checks WHERE id=$1`, deep.CheckID).Scan(&resultDigest); err != nil || !strings.Contains(afterDeep.Body.String(), resultDigest) {
		t.Fatal("深度自查摘要未保持绑定")
	}
	if err := pool.QueryRow(t.Context(), `SELECT encode(result_digest,'hex') FROM filing_task_handoffs WHERE id=$1`, handoff.HandoffID).Scan(&resultDigest); err != nil || !strings.Contains(afterHandoff.Body.String(), resultDigest) {
		t.Fatal("handoff摘要未保持绑定")
	}
	// 摘要核对失败：整批回滚并保留旧明文，不留下半加密或清空旧列；修正后重跑可完成。
	enableFilingEncryption(h, nil)
	bad := h.create(t, "op-backfill-bad-digest", "故意摘要不符", contentA, generationRVOld)
	var originalDigest []byte
	if err := pool.QueryRow(t.Context(), `SELECT content_digest FROM filing_task_revisions WHERE task_id=$1 AND revision=1`, bad.TaskID).Scan(&originalDigest); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_revisions SET content_digest=decode(repeat('00',32),'hex') WHERE task_id=$1 AND revision=1`, bad.TaskID); err != nil {
		t.Fatal(err)
	}
	enableFilingEncryption(h, protector)
	failedReport, err := EncryptStoredFilingData(t.Context(), pool, protector)
	if err == nil || failedReport.Revisions != 0 {
		t.Fatalf("摘要不符必须拒绝该批且不报告完成: %+v %v", failedReport, err)
	}
	var contentNull, cipherNull, summaryNull, summaryCipherNull bool
	var mode, summaryText string
	if err := pool.QueryRow(t.Context(), `SELECT content IS NULL, content_ciphertext IS NULL, change_summary IS NULL, change_summary_ciphertext IS NULL, change_summary, encryption FROM filing_task_revisions WHERE task_id=$1 AND revision=1`, bad.TaskID).Scan(&contentNull, &cipherNull, &summaryNull, &summaryCipherNull, &summaryText, &mode); err != nil || contentNull || !cipherNull || summaryNull || !summaryCipherNull || summaryText != "创建填报任务" || mode != encryptionModePlaintext {
		t.Fatalf("失败回填必须整批保留content/change_summary旧明文: null=%v/%v/%v/%v summary=%q mode=%s err=%v", contentNull, cipherNull, summaryNull, summaryCipherNull, summaryText, mode, err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_revisions SET content_digest=$2 WHERE task_id=$1 AND revision=1`, bad.TaskID, originalDigest); err != nil {
		t.Fatal(err)
	}
	recovered, err := EncryptStoredFilingData(t.Context(), pool, protector)
	if err != nil || recovered.Revisions != 1 {
		t.Fatalf("修正后重跑应只加密剩余1行: %+v %v", recovered, err)
	}
}
