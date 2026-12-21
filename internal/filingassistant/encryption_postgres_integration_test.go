package filingassistant

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestFilingEncryptionPostgresAllDomainsReadWriteConsistency(t *testing.T) {
	h, pool := newPostgresHarness(t)
	protector := newFilingTestProtector(t)
	enableFilingEncryption(h, protector)
	reviewer := newFakeReviewer(t)
	assistant := newFakeAssistant(t)
	assistant.rawProposal = importTestProposals(t, generationRV)
	archive, _, _ := deepArchive(t, "enc-depth-form", "enc-depth-report", true)
	assistant.archive = archive
	deepReviewer := newFakeDeepReviewer(t)
	deepReviewer.set(deepSuccessEvents(t, true), 0, "application/x-ndjson")
	h.service.assistant = assistant.client()
	h.service.reviewer = reviewer.client()
	h.service.deepReviewer = deepReviewer.gateway()
	created := h.create(t, "op-enc-create", "加密一致性-敏感标题-绝密项目", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	checkRevisionCipher := func(revision int64) []byte {
		t.Helper()
		var contentNull, cipherNull, summaryNull, summaryCipherNull bool
		var cipher, summaryCipher []byte
		var mode string
		if err := pool.QueryRow(t.Context(), `SELECT content IS NULL, content_ciphertext IS NULL, content_ciphertext, change_summary IS NULL, change_summary_ciphertext IS NULL, change_summary_ciphertext, encryption FROM filing_task_revisions WHERE task_id=$1 AND revision=$2`, created.TaskID, revision).Scan(&contentNull, &cipherNull, &cipher, &summaryNull, &summaryCipherNull, &summaryCipher, &mode); err != nil {
			t.Fatal(err)
		}
		if !contentNull || cipherNull || !summaryNull || summaryCipherNull || len(summaryCipher) == 0 || mode != encryptionModeEncrypted || len(cipher) <= len("{}") {
			t.Fatalf("修订%d必须以密文保存并清空content/change_summary旧明文: null=%v/%v/%v/%v mode=%s len=%d/%d", revision, contentNull, cipherNull, summaryNull, summaryCipherNull, mode, len(cipher), len(summaryCipher))
		}
		for _, marker := range [][]byte{[]byte("schemaVersion"), []byte("生成测试大学"), []byte("教务系统"), []byte("学生数据")} {
			if bytes.Contains(cipher, marker) {
				t.Fatalf("修订%d密文包含明文标记 %s", revision, marker)
			}
		}
		return cipher
	}
	detail := h.getTask(t, created.TaskID)
	if detail.CurrentRevision != 1 || !strings.Contains(string(detail.Content), "生成测试大学") {
		t.Fatal("加密后创建响应/读取明文语义错误")
	}
	rev1Cipher := checkRevisionCipher(1)
	if detail.ContentDigest == "" || detail.Title != "加密一致性-敏感标题-绝密项目" || detail.ChangeSummary != "创建填报任务" {
		t.Fatal("加密后标题/摘要/内容摘要必须正确解密并保留明文语义")
	}
	var titleNull, titleCipherNull bool
	var titleCipher []byte
	var taskMode string
	if err := pool.QueryRow(t.Context(), `SELECT title IS NULL, title_ciphertext IS NULL, title_ciphertext, encryption FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&titleNull, &titleCipherNull, &titleCipher, &taskMode); err != nil {
		t.Fatal(err)
	}
	if !titleNull || titleCipherNull || taskMode != encryptionModeEncrypted || len(titleCipher) == 0 || bytes.Contains(titleCipher, []byte("绝密项目")) {
		t.Fatal("任务标题必须以密文保存且旧明文列为NULL")
	}
	allTasks := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks", "")
	if allTasks.Code != http.StatusOK || !strings.Contains(allTasks.Body.String(), "加密一致性-敏感标题-绝密项目") {
		t.Fatal("任务列表标题未正确解密")
	}
	// 保存、幂等重放、无变化保存、恢复全部仍然正常，摘要按明文计算未变。
	saveBody1 := saveBody(t, "op-enc-save", 1, contentB, "manual", "加密保存-敏感修订摘要", generationRV)
	firstSave := h.do(http.MethodPost, base+"/save", saveBody1)
	if firstSave.Code != http.StatusOK {
		t.Fatalf("加密保存失败: %d %s", firstSave.Code, firstSave.Body.String())
	}
	replay := h.do(http.MethodPost, base+"/save", saveBody1)
	if replay.Code != http.StatusOK || replay.Body.String() != firstSave.Body.String() {
		t.Fatal("加密后幂等重放回执不一致")
	}
	noop := h.do(http.MethodPost, base+"/save", saveBody(t, "op-enc-noop", 2, contentB, "manual", "无变化", generationRV))
	if noop.Code != http.StatusOK {
		t.Fatal(noop.Code, noop.Body.String())
	}
	var digest1, digest2 string
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*), max(encode(content_digest,'hex')) FILTER (WHERE revision=1), max(encode(content_digest,'hex')) FILTER (WHERE revision=2) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID).Scan(&count, &digest1, &digest2); err != nil || count != 2 {
		t.Fatalf("幂等/无变化不得增版: %d %v", count, err)
	}
	if digest1 != detail.ContentDigest || digest2 == digest1 {
		t.Fatal("修订摘要应保持明文规范化摘要")
	}
	rev2Cipher := checkRevisionCipher(2)
	if bytes.Equal(rev1Cipher, rev2Cipher) {
		t.Fatal("不同修订密文不得原样复用")
	}
	var savedSummaryNull, savedSummaryCipherNull bool
	var savedSummaryCipher []byte
	if err := pool.QueryRow(t.Context(), `SELECT change_summary IS NULL, change_summary_ciphertext IS NULL, change_summary_ciphertext FROM filing_task_revisions WHERE task_id=$1 AND revision=2`, created.TaskID).Scan(&savedSummaryNull, &savedSummaryCipherNull, &savedSummaryCipher); err != nil {
		t.Fatal(err)
	}
	if !savedSummaryNull || savedSummaryCipherNull || len(savedSummaryCipher) == 0 || bytes.Contains(savedSummaryCipher, []byte("敏感修订摘要")) {
		t.Fatal("修订2摘要必须加密且旧列NULL")
	}
	if d := h.getTask(t, created.TaskID); d.ChangeSummary != "加密保存-敏感修订摘要" {
		t.Fatalf("详情未解密当前修订摘要: %q", d.ChangeSummary)
	}
	versions := h.do(http.MethodGet, base+"/versions", "")
	if versions.Code != http.StatusOK || !strings.Contains(versions.Body.String(), "加密保存-敏感修订摘要") || !strings.Contains(versions.Body.String(), "创建填报任务") {
		t.Fatalf("历史版本列表未正确解密摘要: %d", versions.Code)
	}
	v2read := h.do(http.MethodGet, base+"/versions/2", "")
	if v2read.Code != http.StatusOK || !strings.Contains(v2read.Body.String(), "加密保存-敏感修订摘要") || !strings.Contains(v2read.Body.String(), "选课数据") {
		t.Fatal("修订详情未正确解密摘要/正文")
	}
	restore := h.do(http.MethodPost, base+"/restore", restoreBody(t, "op-enc-restore", 2, 1))
	if restore.Code != http.StatusOK {
		t.Fatalf("加密恢复失败: %d %s", restore.Code, restore.Body.String())
	}
	checkRevisionCipher(3)
	current := h.getTask(t, created.TaskID)
	if current.CurrentRevision != 3 || !strings.Contains(string(current.Content), "生成测试大学") || current.ChangeSummary != "恢复自第 1 版" {
		t.Fatal("恢复后应解密出原修订内容及系统生成的恢复摘要密文")
	}
	v3read := h.do(http.MethodGet, base+"/versions/3", "")
	if v3read.Code != http.StatusOK || !strings.Contains(v3read.Body.String(), "恢复自第 1 版") {
		t.Fatal("恢复修订详情摘要未正确解密")
	}
	var restoredDigest string
	_ = pool.QueryRow(t.Context(), `SELECT encode(content_digest,'hex') FROM filing_task_revisions WHERE task_id=$1 AND revision=3`, created.TaskID).Scan(&restoredDigest)
	if restoredDigest != digest1 {
		t.Fatal("恢复后的明文摘要应保持原摘要")
	}
	oldVersion := h.do(http.MethodGet, base+"/versions/1", "")
	if oldVersion.Code != http.StatusOK || !strings.Contains(oldVersion.Body.String(), "生成测试大学") {
		t.Fatalf("加密历史版本应可解密读取: %d", oldVersion.Code)
	}
	// 导入全字段密文，详情/历史计数/原件下载/采纳/撤销均通过解密后工作。
	original := testDOCX(t, "encryption-original-secret-marker")
	sourceFileName := "机密导入原件-敏感文件名-姓名.docx"
	imported := mustImportView(t, uploadImport(t, h, created.TaskID, importRequestJSON(3, "filing_form", nil), sourceFileName, original))
	if imported.FileName != sourceFileName {
		t.Fatal("创建导入响应文件名不符")
	}
	var oldOriginalNull, oldExtractionNull, oldProposalNull, oldCountsNull, fileNameNull, fileNameCipherNull bool
	var origCipher, extCipher, propCipher, countCipher, fileNameCipher []byte
	var impMode string
	if err := pool.QueryRow(t.Context(), `SELECT original_bytes IS NULL, extraction IS NULL, proposal IS NULL, counts IS NULL, file_name IS NULL, file_name_ciphertext IS NULL, original_bytes_ciphertext, extraction_ciphertext, proposal_ciphertext, counts_ciphertext, file_name_ciphertext, encryption FROM filing_task_imports WHERE id=$1`, imported.ImportID).Scan(&oldOriginalNull, &oldExtractionNull, &oldProposalNull, &oldCountsNull, &fileNameNull, &fileNameCipherNull, &origCipher, &extCipher, &propCipher, &countCipher, &fileNameCipher, &impMode); err != nil {
		t.Fatal(err)
	}
	if !oldOriginalNull || !oldExtractionNull || !oldProposalNull || !oldCountsNull || !fileNameNull || fileNameCipherNull || impMode != encryptionModeEncrypted || len(origCipher) <= len(original) || len(extCipher) == 0 || len(propCipher) == 0 || len(countCipher) == 0 || len(fileNameCipher) == 0 || bytes.Contains(fileNameCipher, []byte("敏感文件名")) {
		t.Fatal("导入文件名/原件/提取候选计数必须全部密文且清空旧列")
	}
	if readImport := h.do(http.MethodGet, base+"/imports/"+imported.ImportID, ""); readImport.Code != http.StatusOK || !strings.Contains(readImport.Body.String(), "敏感文件名") {
		t.Fatal("导入详情未解密文件名")
	}
	if listedImports := h.do(http.MethodGet, base+"/imports", ""); listedImports.Code != http.StatusOK || !strings.Contains(listedImports.Body.String(), "敏感文件名") {
		t.Fatal("导入历史未解密文件名")
	}
	if storedOriginal, err := h.service.store.getImportOriginal(t.Context(), unitA, ownerA, created.TaskID, imported.ImportID); err != nil || storedOriginal.FileName != sourceFileName {
		t.Fatalf("原件读取未解密文件名: %q %v", storedOriginal.FileName, err)
	}
	var storedOriginalSize int
	if err := pool.QueryRow(t.Context(), `SELECT original_plaintext_size FROM filing_task_imports WHERE id=$1`, imported.ImportID).Scan(&storedOriginalSize); err != nil || storedOriginalSize != len(original) {
		t.Fatalf("加密导入必须保留非敏感原始长度供容量配额使用: %d/%d %v", storedOriginalSize, len(original), err)
	}
	if err := h.service.store.checkImportQuota(t.Context(), unitA, ownerA, created.TaskID, 1); err != nil {
		t.Fatalf("加密导入后的容量预检不应把已用原件误算为零或超限: %v", err)
	}
	for _, pair := range []struct {
		name          string
		cipher, plain []byte
	}{{"original", origCipher, original}, {"extraction", extCipher, []byte("保留的主语")}, {"proposal", propCipher, []byte("保留的主语")}, {"counts", countCipher, []byte("needsReview")}} {
		if bytes.Contains(pair.cipher, pair.plain) {
			t.Fatalf("导入%s密文包含明文", pair.name)
		}
	}
	importDetail := h.do(http.MethodGet, base+"/imports/"+imported.ImportID, "")
	var encryptedImport importView
	if err := json.Unmarshal(importDetail.Body.Bytes(), &encryptedImport); err != nil || importDetail.Code != http.StatusOK || encryptedImport.Proposal == nil || !strings.Contains(string(encryptedImport.Proposal), "保留的主语") {
		t.Fatalf("加密导入详情无法解密: %d %v", importDetail.Code, err)
	}
	history := h.do(http.MethodGet, base+"/imports", "")
	var historyPage importHistoryPageWire
	if err := json.Unmarshal(history.Body.Bytes(), &historyPage); err != nil || len(historyPage.Items) != 1 {
		t.Fatalf("加密导入历史失败: %s %v", history.Body.String(), err)
	}
	var counts extractionProposalCounts
	if err := json.Unmarshal(historyPage.Items[0].Counts, &counts); err != nil || counts.Total != 10 || counts.Ready != 8 {
		t.Fatal("加密导入历史计数未解密")
	}
	origDownload := h.do(http.MethodGet, base+"/imports/"+imported.ImportID+"/original", "")
	if origDownload.Code != http.StatusOK || !bytes.Equal(origDownload.Body.Bytes(), original) {
		t.Fatalf("加密原件下载字节不一致: %d len=%d/%d", origDownload.Code, origDownload.Body.Len(), len(original))
	}
	applyBody := applyRequestBody(t, 3, "op-enc-apply", "p-data-name", 0)
	applied := postImportAction(t, h, created.TaskID, imported.ImportID, "apply", applyBody)
	if applied.Code != http.StatusOK {
		t.Fatalf("加密导入采纳失败: %d %s", applied.Code, applied.Body.String())
	}
	if replayApply := postImportAction(t, h, created.TaskID, imported.ImportID, "apply", applyBody); replayApply.Code != http.StatusOK || replayApply.Body.String() != applied.Body.String() {
		t.Fatal("加密采纳幂等重放回执不一致")
	}
	checkApplicationCipher := func(stage string) {
		t.Helper()
		var applicationID string
		var changesNull, changesCipherNull bool
		var changesCipher []byte
		var proposalIDs string
		var appEncrypted bool
		var count int
		if err := pool.QueryRow(t.Context(), `SELECT count(*), max(id::text), bool_and(changes IS NULL), bool_and(changes_ciphertext IS NULL), (array_agg(changes_ciphertext))[1], bool_and(encryption='encrypted_v1'), max(proposal_ids::text) FROM filing_task_import_applications WHERE import_id=$1`, imported.ImportID).Scan(&count, &applicationID, &changesNull, &changesCipherNull, &changesCipher, &appEncrypted, &proposalIDs); err != nil {
			t.Fatal(err)
		}
		_ = applicationID
		if count != 1 || !changesNull || changesCipherNull || len(changesCipher) == 0 || !appEncrypted || !strings.Contains(proposalIDs, "p-data-name") || bytes.Contains(changesCipher, []byte("学生数据")) || bytes.Contains(changesCipher, []byte("选课数据")) {
			t.Fatalf("%s采纳changes必须仅密文保存、旧明文列NULL且保留proposal_ids元数据", stage)
		}
	}
	checkApplicationCipher("首次采纳后")
	checkRevisionCipher(4)
	if got := h.getTask(t, created.TaskID); got.CurrentRevision != 4 || !strings.Contains(string(got.Content), "教务学生数据") {
		t.Fatal("加密采纳后新修订不可读或字段未写入")
	}
	undoBody := mustEncode(t, map[string]any{"expectedRevision": 4, "operationId": "op-enc-undo"})
	undone := postImportAction(t, h, created.TaskID, imported.ImportID, "undo", undoBody)
	if undone.Code != http.StatusOK {
		t.Fatalf("加密导入撤销失败: %d %s", undone.Code, undone.Body.String())
	}
	checkApplicationCipher("撤销读取changes后")
	if replayUndo := postImportAction(t, h, created.TaskID, imported.ImportID, "undo", undoBody); replayUndo.Code != http.StatusOK || replayUndo.Body.String() != undone.Body.String() {
		t.Fatal("加密撤销幂等重放回执不一致")
	}
	checkRevisionCipher(5)
	if got := h.getTask(t, created.TaskID); got.CurrentRevision != 5 || strings.Contains(string(got.Content), "教务学生数据") {
		t.Fatal("加密撤销后未恢复或读取错误")
	}
	if status := h.do(http.MethodGet, base+"/imports/"+imported.ImportID, ""); status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"adoptionStatus":"undone"`) {
		t.Fatal("加密导入撤销状态读取错误")
	}
	// 深度自查三组投影密文归档与解密回读。
	deepResp := h.do(http.MethodPost, base+"/deep-checks", deepRequestBody(t, 5, nil))
	if deepResp.Code != http.StatusCreated {
		t.Fatalf("加密深度自查失败: %d %s", deepResp.Code, deepResp.Body.String())
	}
	var deepView deepCheckView
	_ = json.Unmarshal(deepResp.Body.Bytes(), &deepView)
	var covNull, conNull, issNull bool
	var covCipher, conCipher, issCipher []byte
	var deepMode string
	if err := pool.QueryRow(t.Context(), `SELECT coverage IS NULL, conclusions IS NULL, issues IS NULL, coverage_ciphertext, conclusions_ciphertext, issues_ciphertext, encryption FROM filing_task_deep_checks WHERE id=$1`, deepView.CheckID).Scan(&covNull, &conNull, &issNull, &covCipher, &conCipher, &issCipher, &deepMode); err != nil {
		t.Fatal(err)
	}
	if !covNull || !conNull || !issNull || deepMode != encryptionModeEncrypted || len(covCipher) == 0 || len(conCipher) == 0 || len(issCipher) == 0 || bytes.Contains(conCipher, []byte("系统名称核对")) {
		t.Fatal("深度自查投影必须密文保存且无明文")
	}
	deepRead := h.do(http.MethodGet, base+"/deep-checks/"+deepView.CheckID, "")
	if deepRead.Code != http.StatusOK || deepRead.Body.String() != deepResp.Body.String() {
		t.Fatalf("加密深度自查回读不一致: %d", deepRead.Code)
	}
	// 清单manifest密文归档且导出/审查功能不因加密改变。
	export := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 5}))
	if export.Code != http.StatusOK {
		t.Fatalf("加密后导出失败: %d %s", export.Code, export.Body.String())
	}
	handoffResp := h.do(http.MethodPost, handoffPath(created.TaskID), deepRequestBody(t, 5, nil))
	if handoffResp.Code != http.StatusCreated {
		t.Fatalf("加密后清单冻结失败: %d %s", handoffResp.Code, handoffResp.Body.String())
	}
	var handoff handoffView
	_ = json.Unmarshal(handoffResp.Body.Bytes(), &handoff)
	var manifestNull, cipherNull bool
	var manifestCipher []byte
	var handoffMode string
	if err := pool.QueryRow(t.Context(), `SELECT manifest IS NULL, manifest_ciphertext IS NULL, manifest_ciphertext, encryption FROM filing_task_handoffs WHERE id=$1`, handoff.HandoffID).Scan(&manifestNull, &cipherNull, &manifestCipher, &handoffMode); err != nil {
		t.Fatal(err)
	}
	if !manifestNull || cipherNull || handoffMode != encryptionModeEncrypted || bytes.Contains(manifestCipher, []byte("教务系统")) || bytes.Contains(manifestCipher, []byte("handoff.v1")) {
		t.Fatal("handoff manifest必须密文保存且无明文")
	}
	handoffRead := h.do(http.MethodGet, handoffPath(created.TaskID)+"/"+handoff.HandoffID, "")
	if handoffRead.Code != http.StatusOK || handoffRead.Body.String() != handoffResp.Body.String() {
		t.Fatal("加密handoff回读不一致")
	}
	// 各域密文损坏时对应读取/工作必须统一失败，修复原密文后恢复；不得跳过解密继续用旧明文。
	flip := func(data []byte) []byte {
		changed := append([]byte(nil), data...)
		changed[len(changed)-1] ^= 0x5a
		return changed
	}
	badImport := func(column string, good, bad []byte) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), `UPDATE filing_task_imports SET `+column+`=$2 WHERE id=$1`, imported.ImportID, bad); err != nil {
			t.Fatal(err)
		}
		response := h.do(http.MethodGet, base+"/imports", "")
		if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), `"code":"storage_unavailable"`) {
			t.Fatalf("导入密文%s损坏必须503: %d %s", column, response.Code, response.Body.String())
		}
		if _, err := pool.Exec(t.Context(), `UPDATE filing_task_imports SET `+column+`=$2 WHERE id=$1`, imported.ImportID, good); err != nil {
			t.Fatal(err)
		}
	}
	badImport("counts_ciphertext", countCipher, flip(countCipher))
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_imports SET original_bytes_ciphertext=$2 WHERE id=$1`, imported.ImportID, flip(origCipher)); err != nil {
		t.Fatal(err)
	}
	badOriginal := h.do(http.MethodGet, base+"/imports/"+imported.ImportID+"/original", "")
	if badOriginal.Code != http.StatusServiceUnavailable {
		t.Fatalf("原机密文损坏必须503: %d", badOriginal.Code)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_imports SET original_bytes_ciphertext=$2 WHERE id=$1`, imported.ImportID, origCipher); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_deep_checks SET conclusions_ciphertext=$2 WHERE id=$1`, deepView.CheckID, flip(conCipher)); err != nil {
		t.Fatal(err)
	}
	badDeep := h.do(http.MethodGet, base+"/deep-checks/"+deepView.CheckID, "")
	if badDeep.Code != http.StatusServiceUnavailable {
		t.Fatalf("深度自查密文损坏必须503: %d", badDeep.Code)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_deep_checks SET conclusions_ciphertext=$2 WHERE id=$1`, deepView.CheckID, conCipher); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_handoffs SET manifest_ciphertext=$2 WHERE id=$1`, handoff.HandoffID, flip(manifestCipher)); err != nil {
		t.Fatal(err)
	}
	badHandoff := h.do(http.MethodGet, handoffPath(created.TaskID)+"/"+handoff.HandoffID, "")
	if badHandoff.Code != http.StatusServiceUnavailable {
		t.Fatalf("handoff密文损坏必须503: %d", badHandoff.Code)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_handoffs SET manifest_ciphertext=$2 WHERE id=$1`, handoff.HandoffID, manifestCipher); err != nil {
		t.Fatal(err)
	}
	if restored := h.do(http.MethodGet, handoffPath(created.TaskID)+"/"+handoff.HandoffID, ""); restored.Code != http.StatusOK {
		t.Fatal("恢复原密文后应可读取")
	}
}

func TestFilingEncryptionPostgresWrongKeyCorruptionAndScopeSwap(t *testing.T) {
	h, pool := newPostgresHarness(t)
	protector := newFilingTestProtector(t)
	enableFilingEncryption(h, protector)
	created := h.create(t, "op-enc-failure", " повреждение", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	if saved := h.do(http.MethodPost, base+"/save", saveBody(t, "op-enc-failure-save", 1, contentB, "manual", "第二版", generationRV)); saved.Code != http.StatusOK {
		t.Fatal(saved.Code, saved.Body.String())
	}
	// 错误RSA钥匙与无钥匙都只能统一storage_unavailable，绝不读密文为明文。
	other := newFilingTestProtector(t)
	enableFilingEncryption(h, other)
	assertCodeErr := func(label string, response int, body string) {
		t.Helper()
		if response != http.StatusServiceUnavailable || !strings.Contains(body, `"code":"storage_unavailable"`) {
			t.Fatalf("%s应503 storage_unavailable: %d %s", label, response, body)
		}
	}
	wrongKey := h.do(http.MethodGet, base, "")
	assertCodeErr("wrong key", wrongKey.Code, wrongKey.Body.String())
	enableFilingEncryption(h, nil)
	noKey := h.do(http.MethodGet, base, "")
	assertCodeErr("missing key", noKey.Code, noKey.Body.String())
	enableFilingEncryption(h, protector)
	// 密文损坏对任务当前修订、历史版本、恢复均失败，不能把损坏内容当合法修订。
	var rev2Cipher []byte
	if err := pool.QueryRow(t.Context(), `SELECT content_ciphertext FROM filing_task_revisions WHERE task_id=$1 AND revision=2`, created.TaskID).Scan(&rev2Cipher); err != nil {
		t.Fatal(err)
	}
	corrupt := append([]byte(nil), rev2Cipher...)
	corrupt[len(corrupt)-1] ^= 0xff
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_revisions SET content_ciphertext=$2 WHERE task_id=$1 AND revision=2`, created.TaskID, corrupt); err != nil {
		t.Fatal(err)
	}
	badTask := h.do(http.MethodGet, base, "")
	assertCodeErr("corrupt current", badTask.Code, badTask.Body.String())
	badVersion := h.do(http.MethodGet, base+"/versions/2", "")
	assertCodeErr("corrupt version", badVersion.Code, badVersion.Body.String())
	badRestore := h.do(http.MethodPost, base+"/restore", restoreBody(t, "op-enc-restore-corrupt", 2, 2))
	assertCodeErr("restore corrupt", badRestore.Code, badRestore.Body.String())
	badSave := h.do(http.MethodPost, base+"/save", saveBody(t, "op-enc-save-corrupt", 2, contentA, "manual", "不得绕过损坏密文", generationRV))
	assertCodeErr("save corrupt", badSave.Code, badSave.Body.String())
	var stillCurrent int64
	var revisionCount int
	if err := pool.QueryRow(t.Context(), `SELECT current_revision, (SELECT count(*) FROM filing_task_revisions WHERE task_id=$1) FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&stillCurrent, &revisionCount); err != nil || stillCurrent != 2 || revisionCount != 2 {
		t.Fatalf("解密失败不得产生新修订: current=%d count=%d err=%v", stillCurrent, revisionCount, err)
	}
	// 跨行替换：把新任务修订1的密文换到本任务修订2，作用域不匹配必须失败。
	otherTask := h.create(t, "op-enc-scope-other", "另一任务", contentA, generationRVOld)
	var foreignCipher []byte
	_ = pool.QueryRow(t.Context(), `SELECT content_ciphertext FROM filing_task_revisions WHERE task_id=$1 AND revision=1`, otherTask.TaskID).Scan(&foreignCipher)
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_revisions SET content_ciphertext=$2 WHERE task_id=$1 AND revision=2`, created.TaskID, foreignCipher); err != nil {
		t.Fatal(err)
	}
	scopeBad := h.do(http.MethodGet, base, "")
	assertCodeErr("cross-row scope", scopeBad.Code, scopeBad.Body.String())
}
