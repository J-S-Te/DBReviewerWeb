package filingassistant

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestFilingEncryptionExtendedPostgresWrongKeyTamperScopeSwap(t *testing.T) {
	h, pool := newPostgresHarness(t)
	protector := newFilingTestProtector(t)
	enableFilingEncryption(h, protector)
	reviewer := newFakeReviewer(t)
	assistant := newFakeAssistant(t)
	assistant.rawProposal = importTestProposals(t, generationRV)
	h.service.reviewer = reviewer.client()
	h.service.assistant = assistant.client()
	created := h.create(t, "op-ext-fail-create", "加密扩展故障标题-绝密标记", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	if r := h.do(http.MethodPost, base+"/save", saveBody(t, "op-ext-fail-save", 1, contentB, "manual", "加密扩展故障摘要-绝密标记", generationRV)); r.Code != http.StatusOK {
		t.Fatal(r.Code, r.Body.String())
	}
	original := testDOCX(t, "extended-failure-original-marker")
	imported := mustImportView(t, uploadImport(t, h, created.TaskID, importRequestJSON(2, "filing_form", nil), "加密扩展故障文件名-绝密标记.docx", original))
	if r := postImportAction(t, h, created.TaskID, imported.ImportID, "apply", applyRequestBody(t, 2, "op-ext-fail-apply", "p-data-name", 0)); r.Code != http.StatusOK {
		t.Fatal(r.Code, r.Body.String())
	}
	checks := []struct{ label, method, path, body string }{{"tasks list title", http.MethodGet, "/api/operator/filing-assistant/tasks", ""}, {"detail title", http.MethodGet, base, ""}, {"versions list summaries", http.MethodGet, base + "/versions", ""}, {"version detail summary", http.MethodGet, base + "/versions/2", ""}, {"imports list filename", http.MethodGet, base + "/imports", ""}, {"import detail filename", http.MethodGet, base + "/imports/" + imported.ImportID, ""}, {"original filename", http.MethodGet, base + "/imports/" + imported.ImportID + "/original", ""}, {"undo application changes", http.MethodPost, base + "/imports/" + imported.ImportID + "/undo", mustEncode(t, map[string]any{"expectedRevision": 3, "operationId": "op-ext-fail-undo-wrongkey"})}}
	assert503 := func(label string, r interface{ Result() *http.Response }, body string) {
		t.Helper()
		if r.Result().StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, `"code":"storage_unavailable"`) {
			t.Fatalf("%s必须503 storage_unavailable: %d %s", label, r.Result().StatusCode, body)
		}
		if strings.Contains(body, "绝密标记") || strings.Contains(body, "教务学生数据") {
			t.Fatalf("%s错误响应泄漏明文: %s", label, body)
		}
	}
	otherKey := newFilingTestProtector(t)
	enableFilingEncryption(h, otherKey)
	for _, tc := range checks {
		r := h.do(tc.method, tc.path, tc.body)
		assert503("错误钥匙:"+tc.label, r, r.Body.String())
	}
	enableFilingEncryption(h, nil)
	for _, tc := range checks {
		r := h.do(tc.method, tc.path, tc.body)
		assert503("缺失钥匙:"+tc.label, r, r.Body.String())
	}
	enableFilingEncryption(h, protector)
	// 确认失败撤销未写任何状态。
	if n := retentionCount(t, pool, `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID); n != 3 {
		t.Fatalf("缺失/错误钥匙不得撤销或增版: %d", n)
	}
	if n := retentionCount(t, pool, `SELECT count(*) FROM filing_task_import_applications WHERE task_id=$1 AND undone_at IS NULL`, created.TaskID); n != 1 {
		t.Fatal("撤销失败不得标记已撤销")
	}
	var titleCipher, summary1Cipher, summary2Cipher, summary3Cipher, fileNameCipher, changesCipher, originalCipher []byte
	if err := pool.QueryRow(t.Context(), `SELECT title_ciphertext FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&titleCipher); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT (array_agg(change_summary_ciphertext ORDER BY revision))[1], (array_agg(change_summary_ciphertext ORDER BY revision))[2], (array_agg(change_summary_ciphertext ORDER BY revision))[3] FROM filing_task_revisions WHERE task_id=$1`, created.TaskID).Scan(&summary1Cipher, &summary2Cipher, &summary3Cipher); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT file_name_ciphertext, changes_ciphertext, original_bytes_ciphertext FROM filing_task_imports i JOIN filing_task_import_applications a ON a.import_id=i.id WHERE i.id=$1`, imported.ImportID).Scan(&fileNameCipher, &changesCipher, &originalCipher); err != nil {
		t.Fatal(err)
	}
	flip := func(source []byte) []byte {
		copied := append([]byte(nil), source...)
		copied[len(copied)-1] ^= 0xff
		return copied
	}
	// 任务标题密文篡改：列表与详情均失败；恢复后可读。
	if _, err := pool.Exec(t.Context(), `UPDATE filing_tasks SET title_ciphertext=$2 WHERE id=$1`, created.TaskID, flip(titleCipher)); err != nil {
		t.Fatal(err)
	}
	r := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks", "")
	assert503("标题篡改列表", r, r.Body.String())
	r = h.do(http.MethodGet, base, "")
	assert503("标题篡改详情", r, r.Body.String())
	if _, err := pool.Exec(t.Context(), `UPDATE filing_tasks SET title_ciphertext=$2 WHERE id=$1`, created.TaskID, titleCipher); err != nil {
		t.Fatal(err)
	}
	// 修订摘要密文篡改：版本列表、详情及当前任务读取失败；正文仍单独可读但不绕过摘要校验。
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_revisions SET change_summary_ciphertext=$3 WHERE task_id=$1 AND revision=$2`, created.TaskID, int64(2), flip(summary2Cipher)); err != nil {
		t.Fatal(err)
	}
	r = h.do(http.MethodGet, base+"/versions", "")
	assert503("摘要篡改版本列表", r, r.Body.String())
	r = h.do(http.MethodGet, base+"/versions/2", "")
	assert503("摘要篡改版本详情", r, r.Body.String())
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_revisions SET change_summary_ciphertext=$3 WHERE task_id=$1 AND revision=$2`, created.TaskID, int64(2), summary2Cipher); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_revisions SET change_summary_ciphertext=$3 WHERE task_id=$1 AND revision=$2`, created.TaskID, int64(3), flip(summary3Cipher)); err != nil {
		t.Fatal(err)
	}
	r = h.do(http.MethodGet, base, "")
	assert503("当前摘要篡改详情", r, r.Body.String())
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_revisions SET change_summary_ciphertext=$3 WHERE task_id=$1 AND revision=$2`, created.TaskID, int64(3), summary3Cipher); err != nil {
		t.Fatal(err)
	}
	// 跨修订摘要scope交换：即使单份密文均真实，换到另一修订必须全部失败。
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_revisions SET change_summary_ciphertext=CASE revision WHEN 1 THEN $2::bytea WHEN 2 THEN $3::bytea END WHERE task_id=$1 AND revision IN (1,2)`, created.TaskID, summary2Cipher, summary1Cipher); err != nil {
		t.Fatal(err)
	}
	r = h.do(http.MethodGet, base+"/versions/1", "")
	assert503("摘要跨修订scope1", r, r.Body.String())
	r = h.do(http.MethodGet, base+"/versions/2", "")
	assert503("摘要跨修订scope2", r, r.Body.String())
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_revisions SET change_summary_ciphertext=CASE revision WHEN 1 THEN $2::bytea WHEN 2 THEN $3::bytea END WHERE task_id=$1 AND revision IN (1,2)`, created.TaskID, summary1Cipher, summary2Cipher); err != nil {
		t.Fatal(err)
	}
	// 导入文件名篡改/与其他字段密文scope交换：列表/详情/原件读取均失败。
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_imports SET file_name_ciphertext=$2 WHERE id=$1`, imported.ImportID, flip(fileNameCipher)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{base + "/imports", base + "/imports/" + imported.ImportID, base + "/imports/" + imported.ImportID + "/original"} {
		r = h.do(http.MethodGet, path, "")
		assert503("文件名篡改"+path, r, r.Body.String())
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_imports SET file_name_ciphertext=$2 WHERE id=$1`, imported.ImportID, fileNameCipher); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_imports SET file_name_ciphertext=$2 WHERE id=$1`, imported.ImportID, originalCipher); err != nil {
		t.Fatal(err)
	}
	r = h.do(http.MethodGet, base+"/imports/"+imported.ImportID, "")
	assert503("文件名跨字段scope", r, r.Body.String())
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_imports SET file_name_ciphertext=$2 WHERE id=$1`, imported.ImportID, fileNameCipher); err != nil {
		t.Fatal(err)
	}
	// application changes篡改/错误scope：撤销必须503且不标记已撤销；恢复原密文后可撤销。
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_import_applications SET changes_ciphertext=$2 WHERE import_id=$1`, imported.ImportID, flip(changesCipher)); err != nil {
		t.Fatal(err)
	}
	r = h.do(http.MethodPost, base+"/imports/"+imported.ImportID+"/undo", mustEncode(t, map[string]any{"expectedRevision": 3, "operationId": "op-ext-fail-undo-tamper"}))
	assert503("changes篡改撤销", r, r.Body.String())
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_import_applications SET changes_ciphertext=$2 WHERE import_id=$1`, imported.ImportID, summary2Cipher); err != nil {
		t.Fatal(err)
	}
	r = h.do(http.MethodPost, base+"/imports/"+imported.ImportID+"/undo", mustEncode(t, map[string]any{"expectedRevision": 3, "operationId": "op-ext-fail-undo-scope"}))
	assert503("changes跨scope撤销", r, r.Body.String())
	if retentionCount(t, pool, `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID) != 3 || retentionCount(t, pool, `SELECT count(*) FROM filing_task_import_applications WHERE task_id=$1 AND undone_at IS NULL`, created.TaskID) != 1 {
		t.Fatal("篡改/跨scope撤销失败不得写入")
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_import_applications SET changes_ciphertext=$2 WHERE import_id=$1`, imported.ImportID, changesCipher); err != nil {
		t.Fatal(err)
	}
	undone := postImportAction(t, h, created.TaskID, imported.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 3, "operationId": "op-ext-fail-undo-fixed"}))
	if undone.Code != http.StatusOK {
		t.Fatalf("恢复正确密文后撤销应成功: %d %s", undone.Code, undone.Body.String())
	}
	if got := h.getTask(t, created.TaskID); got.CurrentRevision != 4 || strings.Contains(string(got.Content), "教务学生数据") || got.Title != "加密扩展故障标题-绝密标记" {
		t.Fatal("撤销后正文/标题解密错误")
	}
}

func TestFilingEncryptionExtendedPostgresLegacyPR508RowsBackfillThenReadUndo(t *testing.T) {
	h, pool := newPostgresHarness(t)
	protector := newFilingTestProtector(t)
	enableFilingEncryption(h, protector)
	h.service.reviewer = newFakeReviewer(t).client()
	// 此夹具模拟“key-check已用正确钥匙登记后”的旧PR508密文新列回填；无check却已有密文的独立fail-closed场景见key-check测试。
	if state, err := EnsureFilingEncryptionKey(t.Context(), pool, protector, true); err != nil || state != FilingEncryptionInitialized {
		t.Fatalf("初始化待回填测试key-check失败: %s %v", state, err)
	}
	taskID, importID, applicationID := testUUID(), testUUID(), testUUID()
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_tasks(id,unit_id,owner_user_id,title,resource_version,current_revision) VALUES($1,$2,$3,$4,$5,2)`, taskID, unitA, ownerA, "旧明文任务标题-遗留加密回填", generationRV); err != nil {
		t.Fatal(err)
	}
	rev1Content := Content{SchemaVersion: 1, Shared: map[string]string{"form_cover_unit_name": "原明文值"}, Objects: []ContentObject{{Values: map[string]string{"form_t2_01_system_name": "原明文系统"}, Sheets: []map[string]string{{"form_t6_01_name": "数据"}}}}, Selected: 0}
	rev1Bytes, _ := json.Marshal(rev1Content)
	rev1Digest := sha256.Sum256(rev1Bytes)
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_revisions(task_id,revision,parent_revision,actor,source,change_summary,content,content_digest,unit_id,owner_user_id) VALUES($1,1,NULL,$2,'create',$3,$4::jsonb,$5,$6,$2)`, taskID, ownerA, "旧明文修订底座", string(rev1Bytes), rev1Digest[:], unitA); err != nil {
		t.Fatal(err)
	}
	rev2Content := Content{SchemaVersion: 1, Shared: map[string]string{"form_cover_unit_name": "原明文值"}, Objects: []ContentObject{{Values: map[string]string{"form_t2_01_system_name": "旧加密值"}, Sheets: []map[string]string{{"form_t6_01_name": "数据"}}}}, Selected: 0}
	rev2Bytes, _ := json.Marshal(rev2Content)
	rev2Digest := sha256.Sum256(rev2Bytes)
	rev2Cipher, err := encryptProtectedBytes(protector, revisionContentScope(taskID, 2), rev2Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_revisions(task_id,revision,parent_revision,actor,source,change_summary,content,content_digest,unit_id,owner_user_id,content_ciphertext,encryption) VALUES($1,2,1,$2,'manual',$3,NULL,$4,$5,$2,$6,'encrypted_v1')`, taskID, ownerA, "旧加密行待补摘要-敏感明文", rev2Digest[:], unitA, rev2Cipher); err != nil {
		t.Fatal(err)
	}
	original := testDOCX(t, "legacy-pr508-original-secret")
	origDigest := sha256.Sum256(original)
	encField := func(name string, plain []byte) []byte {
		cipher, err := encryptProtectedBytes(protector, importFieldScope(taskID, 2, importID, name), plain)
		if err != nil {
			t.Fatal(err)
		}
		return cipher
	}
	origCipher, extCipher, propCipher, countsCipher := encField("original_bytes", original), encField("extraction", []byte(`{}`)), encField("proposal", []byte(`{"proposals":[]}`)), encField("counts", []byte(`{"total":0}`))
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_imports(id,task_id,unit_id,owner_user_id,revision,object_index,material_kind,file_name,file_digest,original_bytes,extraction_status,extraction,proposal,counts,resource_version,guide_version,mapping_version,original_plaintext_size,encryption,original_bytes_ciphertext,extraction_ciphertext,proposal_ciphertext,counts_ciphertext) VALUES($1,$2,$3,$4,2,0,'filing_form',$5,$6,NULL,'extracted',NULL,NULL,NULL,$7,'g','m',$8,'encrypted_v1',$9,$10,$11,$12)`, importID, taskID, unitA, ownerA, "旧加密导入文件名-敏感明文.docx", origDigest[:], generationRV, len(original), origCipher, extCipher, propCipher, countsCipher); err != nil {
		t.Fatal(err)
	}
	zero := 0
	before := "原明文系统"
	after := "旧加密值"
	changesBytes, _ := json.Marshal([]fieldChange{{Scope: "object", ObjectIndex: &zero, FieldID: "form_t2_01_system_name", Before: &before, After: after}})
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_import_applications(id,import_id,task_id,unit_id,owner_user_id,actor_user_id,operation_id,proposal_ids,changes,before_revision,result_revision) VALUES($1,$2,$3,$4,$5,$5,'legacy-op','["p-old"]'::jsonb,$6::jsonb,1,2)`, applicationID, importID, taskID, unitA, ownerA, string(changesBytes)); err != nil {
		t.Fatal(err)
	}
	// 旧PR508密文行在回填摘要/文件名之前不可被新代码当作完整最终密文读取。
	if r := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+taskID, ""); r.Code != http.StatusServiceUnavailable || !strings.Contains(r.Body.String(), "storage_unavailable") {
		t.Fatalf("迁移后待回填旧密文行必须fail-closed 503: %d %s", r.Code, r.Body.String())
	}
	report, err := EncryptStoredFilingData(t.Context(), pool, protector)
	if err != nil {
		t.Fatal(err)
	}
	if report.Tasks != 1 || report.Revisions != 2 || report.Imports != 1 || report.Applications != 1 || report.DeepChecks != 0 || report.Handoffs != 0 {
		t.Fatalf("旧明文+PR508过渡行回填报告错误: %+v", report)
	}
	again, err := EncryptStoredFilingData(t.Context(), pool, protector)
	if err != nil || again != (EncryptionBackfillReport{}) {
		t.Fatalf("再次回填必须幂等: %+v %v", again, err)
	}
	// 任务/修订/导入/申请新密文列均最终化，旧明文列NULL；旧内容/摘要/原件语义保留。
	var taskMode string
	var titleNull, titleCipherNull bool
	if err := pool.QueryRow(t.Context(), `SELECT title IS NULL, title_ciphertext IS NULL, encryption FROM filing_tasks WHERE id=$1`, taskID).Scan(&titleNull, &titleCipherNull, &taskMode); err != nil || !titleNull || titleCipherNull || taskMode != encryptionModeEncrypted {
		t.Fatalf("任务标题未最终加密: %v/%v %s %v", titleNull, titleCipherNull, taskMode, err)
	}
	for _, rev := range []int64{1, 2} {
		var contentNull, summaryNull bool
		var summaryCipher []byte
		if err := pool.QueryRow(t.Context(), `SELECT content IS NULL, change_summary IS NULL, change_summary_ciphertext, encryption FROM filing_task_revisions WHERE task_id=$1 AND revision=$2`, taskID, rev).Scan(&contentNull, &summaryNull, &summaryCipher, &taskMode); err != nil || !contentNull || !summaryNull || len(summaryCipher) == 0 || taskMode != encryptionModeEncrypted {
			t.Fatalf("修订%d未最终加密: %v %v %d %s %v", rev, contentNull, summaryNull, len(summaryCipher), taskMode, err)
		}
	}
	var fileNameNull, fileNameCipherNull bool
	var fileNameCipher []byte
	if err := pool.QueryRow(t.Context(), `SELECT file_name IS NULL, file_name_ciphertext IS NULL, file_name_ciphertext, encryption FROM filing_task_imports WHERE id=$1`, importID).Scan(&fileNameNull, &fileNameCipherNull, &fileNameCipher, &taskMode); err != nil || !fileNameNull || fileNameCipherNull || len(fileNameCipher) == 0 || taskMode != encryptionModeEncrypted {
		t.Fatal("旧导入文件名未补密文")
	}
	var changesNull, changesCipherNull bool
	var changesCipher []byte
	var proposalIDs string
	if err := pool.QueryRow(t.Context(), `SELECT changes IS NULL, changes_ciphertext IS NULL, changes_ciphertext, proposal_ids::text, encryption FROM filing_task_import_applications WHERE id=$1`, applicationID).Scan(&changesNull, &changesCipherNull, &changesCipher, &proposalIDs, &taskMode); err != nil || !changesNull || changesCipherNull || len(changesCipher) == 0 || taskMode != encryptionModeEncrypted || !strings.Contains(proposalIDs, "p-old") {
		t.Fatal("application changes未最终加密或proposal_ids元数据错误")
	}
	detail := h.getTask(t, taskID)
	if detail.Title != "旧明文任务标题-遗留加密回填" || detail.CurrentRevision != 2 || detail.ChangeSummary != "旧加密行待补摘要-敏感明文" || !strings.Contains(string(detail.Content), "旧加密值") {
		t.Fatalf("回填后旧任务/摘要/内容解密错误: %+v", detail)
	}
	versions := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+taskID+"/versions", "")
	if versions.Code != http.StatusOK || !strings.Contains(versions.Body.String(), "旧明文修订底座") || !strings.Contains(versions.Body.String(), "旧加密行待补摘要-敏感明文") {
		t.Fatal("旧明文+旧密文修订列表摘要未正确解密")
	}
	storedImport, err := h.service.store.(*postgresStore).getImport(t.Context(), unitA, ownerA, taskID, importID)
	if err != nil || storedImport.FileName != "旧加密导入文件名-敏感明文.docx" || string(storedImport.Proposal) != `{"proposals":[]}` {
		t.Fatalf("旧加密导入回填后解密错误: %+v %v", storedImport, err)
	}
	storedOriginal, err := h.service.store.(*postgresStore).getImportOriginal(t.Context(), unitA, ownerA, taskID, importID)
	if err != nil || storedOriginal.FileName != "旧加密导入文件名-敏感明文.docx" || !bytes.Equal(storedOriginal.Data, original) {
		t.Fatal("旧加密原件/文件名解密错误")
	}
	// 旧明文application changes回填后可由真实撤销读取，生成加密恢复修订并恢复Before值。
	undone := postImportAction(t, h, taskID, importID, "undo", mustEncode(t, map[string]any{"expectedRevision": 2, "operationId": "legacy-encrypted-undo"}))
	if undone.Code != http.StatusOK {
		t.Fatalf("回填后撤销旧明文changes失败: %d %s", undone.Code, undone.Body.String())
	}
	afterUndo := h.getTask(t, taskID)
	if afterUndo.CurrentRevision != 3 || !strings.Contains(string(afterUndo.Content), "原明文系统") || afterUndo.ChangeSummary == "" {
		t.Fatal("旧application changes撤销未恢复Before值或新修订摘要未加密读取")
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_task_import_applications WHERE id=$1 AND undone_at IS NOT NULL AND encryption='encrypted_v1' AND changes IS NULL AND changes_ciphertext IS NOT NULL AND changes_ciphertext=$2`, applicationID, changesCipher) != 1 {
		t.Fatal("撤销不得重写或解密回明文application changes")
	}
}
