package filingassistant

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"grade-business/internal/access"
)

func assertArchiveUnavailable503(t *testing.T, label string, response *httptest.ResponseRecorder) {
	t.Helper()
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), `"code":"storage_unavailable"`) || bytes.HasPrefix(response.Body.Bytes(), []byte("PK")) {
		t.Fatalf("%s必须503 storage_unavailable且不泄露ZIP: %d len=%d", label, response.Code, response.Body.Len())
	}
}

func TestExportArchivePostgresPlaintextDownloadImmutabilityFailureAndQuota(t *testing.T) {
	h, pool := newPostgresHarness(t)
	fake := newFakeAssistant(t)
	h.service.assistant = fake.client()
	archiveBytes := append([]byte("PK\x03\x04plain-export-archive-"), bytes.Repeat([]byte{0, 1, 2, 3, 254, 255}, 1300)...)
	fake.mu.Lock()
	fake.archive = append([]byte(nil), archiveBytes...)
	fake.mu.Unlock()
	created := h.create(t, "op-pg-archive-plain-create", "真实明文导出归档", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	exported := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if exported.Code != http.StatusOK || !bytes.Equal(exported.Body.Bytes(), archiveBytes) {
		t.Fatalf("明文导出响应不符: %d len=%d/%d", exported.Code, exported.Body.Len(), len(archiveBytes))
	}
	checkID := exported.Header().Get("X-Filing-Check-Id")
	digest := digestBytes(archiveBytes)
	if !uuidRE.MatchString(checkID) || exported.Header().Get("X-Filing-Result-Digest") != digest {
		t.Fatal("导出检查/摘要头错误")
	}
	var archiveSize int64
	var storedDigest, storedBytes []byte
	var storedCipher []byte
	var mode string
	if err := pool.QueryRow(t.Context(), `SELECT a.archive_size,a.archive_digest,a.archive_bytes,a.archive_ciphertext,a.encryption FROM filing_task_export_archives a JOIN filing_task_checks c ON c.id=a.check_id AND c.task_id=a.task_id AND c.unit_id=a.unit_id AND c.owner_user_id=a.owner_user_id WHERE a.check_id=$1 AND a.task_id=$2 AND c.kind='export' AND c.result_digest=a.archive_digest`, checkID, created.TaskID).Scan(&archiveSize, &storedDigest, &storedBytes, &storedCipher, &mode); err != nil {
		t.Fatal(err)
	}
	if archiveSize != int64(len(archiveBytes)) || !bytes.Equal(storedDigest, exportedDigestBytes(digest)) || !bytes.Equal(storedBytes, archiveBytes) || len(storedCipher) != 0 || mode != encryptionModePlaintext {
		t.Fatal("明文归档必须原字节/原大小/摘要持久化且cipher NULL")
	}
	counts := func() (int64, int64, int64, int64) {
		t.Helper()
		return retentionCount(t, pool, `SELECT count(*) FROM filing_task_checks WHERE task_id=$1`, created.TaskID), retentionCount(t, pool, `SELECT count(*) FROM filing_task_export_archives WHERE task_id=$1`, created.TaskID), retentionCount(t, pool, `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID), retentionCount(t, pool, `SELECT count(*) FROM filing_task_requests WHERE task_id=$1`, created.TaskID)
	}
	checksBefore, archivesBefore, revsBefore, reqBefore := counts()
	var updatedBefore string
	if err := pool.QueryRow(t.Context(), `SELECT updated_at::text FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&updatedBefore); err != nil {
		t.Fatal(err)
	}
	downloadPath := base + "/exports/" + checkID + "/download"
	downloaded := h.do(http.MethodGet, downloadPath, "")
	if downloaded.Code != http.StatusOK || !bytes.Equal(downloaded.Body.Bytes(), exported.Body.Bytes()) {
		t.Fatalf("真实明文下载与导出ZIP不一致: %d len%d/%d", downloaded.Code, downloaded.Body.Len(), exported.Body.Len())
	}
	if downloaded.Header().Get("Content-Type") != "application/zip" || downloaded.Header().Get("Content-Disposition") != `attachment; filename="DBFiling.zip"` || downloaded.Header().Get("Content-Length") != strconv.Itoa(len(archiveBytes)) || downloaded.Header().Get("X-Filing-Result-Digest") != digest || downloaded.Header().Get("X-Filing-Check-Id") != checkID || downloaded.Header().Get("Cache-Control") != "no-store" || downloaded.Header().Get("X-Content-Type-Options") != "nosniff" || downloaded.Header().Get("Accept-Ranges") != "none" {
		t.Fatalf("下载响应安全/摘要头不符: %v", downloaded.Header())
	}
	if digestBytes(downloaded.Body.Bytes()) != digest {
		t.Fatal("下载实际SHA-256与头部/生成摘要不一致")
	}
	rangeReq := httptest.NewRequest(http.MethodGet, downloadPath, nil)
	rangeReq.Header.Set("Range", "bytes=0-15")
	rangeRec := httptest.NewRecorder()
	h.handler.ServeHTTP(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusOK || !bytes.Equal(rangeRec.Body.Bytes(), archiveBytes) || rangeRec.Header().Get("Content-Range") != "" {
		t.Fatal("未支持Range必须返回完整200而非错误部分内容")
	}
	if checksNow, archivesNow, revsNow, reqNow := counts(); checksNow != checksBefore || archivesNow != archivesBefore || revsNow != revsBefore || reqNow != reqBefore {
		t.Fatal("下载只读不得改checks/archive/修订/回执")
	}
	var updatedAfter string
	_ = pool.QueryRow(t.Context(), `SELECT updated_at::text FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&updatedAfter)
	if updatedAfter != updatedBefore {
		t.Fatal("下载不得改任务更新时间")
	}
	// 触发器拒绝删除/改写已归档ZIP。
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_export_archives SET archive_size=archive_size WHERE check_id=$1`, checkID); err == nil || !strings.Contains(err.Error(), "55000") {
		t.Fatalf("归档ZIP UPDATE必须被不可变保护拒绝: %v", err)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM filing_task_export_archives WHERE check_id=$1`, checkID); err == nil || !strings.Contains(err.Error(), "55000") {
		t.Fatalf("归档ZIP DELETE必须被拒绝: %v", err)
	}
	// 旧元数据导出无ZIP：明确404 export_archive_unavailable，不伪造下载。
	store := h.service.store.(*postgresStore)
	legacy, err := store.createCheck(t.Context(), unitA, ownerA, storedCheck{Kind: checkKindExport, TaskID: created.TaskID, Revision: 1, ObjectIndex: 0, ResourceVersion: generationRV, InputDigest: digestBytes([]byte("legacy-pg-input")), ResultDigest: digest})
	if err != nil {
		t.Fatal(err)
	}
	legacyResp := h.do(http.MethodGet, base+"/exports/"+legacy.ID+"/download", "")
	assertCode(t, legacyResp, http.StatusNotFound, "export_archive_unavailable")
	if bytes.HasPrefix(legacyResp.Body.Bytes(), []byte("PK")) {
		t.Fatal("旧导出不得伪下载")
	}
	preflight, err := store.createCheck(t.Context(), unitA, ownerA, storedCheck{Kind: checkKindPreflight, TaskID: created.TaskID, Revision: 1, ObjectIndex: 0, ResourceVersion: generationRV, InputDigest: digestBytes([]byte("pre-pg-input")), ResultDigest: digestBytes([]byte(`{"checkedCount":1,"issues":[]}`)), Report: &preflightReport{CheckedCount: 1, Issues: []preflightIssue{}}})
	if err != nil {
		t.Fatal(err)
	}
	assertCode(t, h.do(http.MethodGet, base+"/exports/"+preflight.ID+"/download", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, base+"/exports/"+testUUID()+"/download", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, base+"/exports/not-a-uuid/download", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, downloadPath+"?raw=1", ""), http.StatusBadRequest, "invalid_input")
	// 权限：同归属任务可读；跨账号/单位/任务统一404，匿名401，非运营者403。
	otherTask := h.create(t, "op-pg-archive-plain-other", "另一真实任务", generationContent, generationRVOld)
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		resp := h.do(http.MethodGet, downloadPath, "")
		assertCode(t, resp, http.StatusNotFound, "not_found")
		if bytes.HasPrefix(resp.Body.Bytes(), []byte("PK")) {
			t.Fatal("越权下载不得泄露ZIP")
		}
	}
	h.setAnonymous()
	assertCode(t, h.do(http.MethodGet, downloadPath, ""), http.StatusUnauthorized, "authentication_required")
	h.setActor(access.Principal{ID: ownerA, Role: access.Regulator, SubjectID: unitA})
	assertCode(t, h.do(http.MethodGet, downloadPath, ""), http.StatusForbidden, "permission_denied")
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+otherTask.TaskID+"/exports/"+checkID+"/download", ""), http.StatusNotFound, "not_found")
	// 归档任务仍允许读取/下载历史ZIP；新的导出写被task_archived拒绝。归档前先测试故障注入原子回滚。
	checksBefore, archivesBefore, revsBefore, reqBefore = counts()
	if _, err := pool.Exec(t.Context(), `CREATE FUNCTION test_reject_export_archive_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced archive insert failure'; END; $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `CREATE TRIGGER test_reject_export_archive_insert BEFORE INSERT ON filing_task_export_archives FOR EACH ROW EXECUTE FUNCTION test_reject_export_archive_insert()`); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	fake.archive = []byte("PK\x03\x04must-rollback-with-check")
	fake.mu.Unlock()
	failedExport := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	assertArchiveUnavailable503(t, "归档插入故障原子失败", failedExport)
	if checksNow, archivesNow, revsNow, reqNow := counts(); checksNow != checksBefore || archivesNow != archivesBefore || revsNow != revsBefore || reqNow != reqBefore {
		t.Fatalf("归档失败不得留下check/archive/回执: before=%d/%d/%d/%d after=%d/%d/%d/%d", checksBefore, archivesBefore, revsBefore, reqBefore, checksNow, archivesNow, revsNow, reqNow)
	}
	if _, err := pool.Exec(t.Context(), `DROP TRIGGER test_reject_export_archive_insert ON filing_task_export_archives`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `DROP FUNCTION test_reject_export_archive_insert()`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_tasks SET status='archived',archived_at=clock_timestamp() WHERE id=$1`, created.TaskID); err != nil {
		t.Fatal(err)
	}
	archivedRead := h.do(http.MethodGet, downloadPath, "")
	if archivedRead.Code != http.StatusOK || !bytes.Equal(archivedRead.Body.Bytes(), archiveBytes) {
		t.Fatal("已归档任务历史导出ZIP应仍可只读下载")
	}
	checksBefore, archivesBefore, revsBefore, reqBefore = counts()
	for _, a := range []struct{ id, unit string }{{ownerA, unitA}} {
		h.setActor(accessPrincipal(a.id, a.unit))
	}
	assertCode(t, h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1})), http.StatusConflict, "task_archived")
	if checksNow, archivesNow, revsNow, reqNow := counts(); checksNow != checksBefore || archivesNow != archivesBefore || revsNow != revsBefore || reqNow != reqBefore {
		t.Fatal("归档写拒绝不得写check/archive/回执")
	}
	// 配额：独立任务的已归档导出总字节已占256MiB-10，新增真实ZIP100字节必须409 export_archive_bytes且不留检查/归档/ZIP。
	quotaTask := h.create(t, "op-pg-archive-quota-task", "真实归档配额", generationContent, generationRVOld)
	zeroDigest := make([]byte, 32)
	// 每份归档上限64MiB；四份合法归档合计256MiB-10，用来验证任务总256MiB配额而不分配大字节。
	for index := 0; index < 4; index++ {
		quotaCheck := testUUID()
		if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_checks(id,task_id,unit_id,owner_user_id,revision,object_index,kind,resource_version,input_digest,result_digest,report,skip_items) VALUES($1,$2,$3,$4,1,0,'export',$5,$6,$6,NULL,'[]'::jsonb)`, quotaCheck, quotaTask.TaskID, unitA, ownerA, generationRVOld, zeroDigest); err != nil {
			t.Fatal(err)
		}
		size := int64(maxAssistantArchiveBytes)
		if index == 3 {
			size -= 10
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_export_archives(check_id,task_id,unit_id,owner_user_id,archive_size,archive_digest,archive_bytes,archive_ciphertext,encryption) VALUES($1,$2,$3,$4,$5,$6,NULL,$7,'encrypted_v1')`, quotaCheck, quotaTask.TaskID, unitA, ownerA, size, zeroDigest, []byte{1}); err != nil {
			t.Fatalf("配额夹具插入失败: %v", err)
		}
	}
	quotaArchive := bytes.Repeat([]byte{0x51}, 100)
	fake.mu.Lock()
	fake.archive = append([]byte(nil), quotaArchive...)
	fake.currentRV = generationRVOld
	fake.mu.Unlock()
	quotaResp := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+quotaTask.TaskID+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	assertQuotaResponse(t, quotaResp, quotaDimensionExportArchiveBytes, maxExportArchiveBytesPerTask)
	if bytes.HasPrefix(quotaResp.Body.Bytes(), []byte("PK")) {
		t.Fatal("配额拒绝不得返回ZIP")
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_task_checks WHERE task_id=$1`, quotaTask.TaskID) != 4 || retentionCount(t, pool, `SELECT count(*) FROM filing_task_export_archives WHERE task_id=$1`, quotaTask.TaskID) != 4 || retentionCount(t, pool, `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, quotaTask.TaskID) != 1 || retentionCount(t, pool, `SELECT count(*) FROM filing_task_requests WHERE task_id=$1`, quotaTask.TaskID) != 1 {
		t.Fatal("真实配额拒绝不得写检查/归档/修订/回执")
	}
}

func exportedDigestBytes(hexDigest string) []byte {
	decoded, _ := decodeDigest(hexDigest)
	return decoded
}

func TestExportArchivePostgresEncryptedLargeMultiChunkDownloadWrongKeyTamperAndScope(t *testing.T) {
	h, pool := newPostgresHarness(t)
	protector := newFilingTestProtector(t)
	enableFilingEncryption(h, protector)
	fake := newFakeAssistant(t)
	h.service.assistant = fake.client()
	marker := []byte("SENSITIVE-EXPORT-MARKER-")
	archiveBytes := bytes.Repeat(marker, (5<<20)/len(marker)+1)[:5<<20]
	fake.mu.Lock()
	fake.archive = append([]byte(nil), archiveBytes...)
	fake.mu.Unlock()
	created := h.create(t, "op-pg-archive-encrypted-create", "真实加密导出归档", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	exported := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if exported.Code != http.StatusOK || !bytes.Equal(exported.Body.Bytes(), archiveBytes) {
		t.Fatalf("加密导出响应不符: %d len=%d/%d", exported.Code, exported.Body.Len(), len(archiveBytes))
	}
	checkID := exported.Header().Get("X-Filing-Check-Id")
	digest := digestBytes(archiveBytes)
	var size int64
	var plainBytes, cipherBytes []byte
	var mode string
	var storedDigest []byte
	if err := pool.QueryRow(t.Context(), `SELECT archive_size, archive_bytes, archive_ciphertext, encryption, archive_digest FROM filing_task_export_archives WHERE check_id=$1`, checkID).Scan(&size, &plainBytes, &cipherBytes, &mode, &storedDigest); err != nil {
		t.Fatal(err)
	}
	if size != int64(len(archiveBytes)) || len(plainBytes) != 0 || len(cipherBytes) <= len(archiveBytes) || mode != encryptionModeEncrypted || !bytes.Equal(storedDigest, exportedDigestBytes(digest)) {
		t.Fatalf("加密归档形状错误: size=%d plain=%d cipher=%d mode=%s", size, len(plainBytes), len(cipherBytes), mode)
	}
	if bytes.Contains(cipherBytes, marker) || bytes.HasPrefix(cipherBytes, []byte("PK\x03\x04")) {
		t.Fatal("密文不得包含ZIP/敏感明文标记")
	}
	// 5MiB跨越4MiB块边界，使用同一FHE1容器和64MiB导出域上限；下载必须完整同字节。
	downloadPath := base + "/exports/" + checkID + "/download"
	downloaded := h.do(http.MethodGet, downloadPath, "")
	if downloaded.Code != http.StatusOK || !bytes.Equal(downloaded.Body.Bytes(), archiveBytes) {
		t.Fatalf("加密导出ZIP下载不一致: %d len=%d/%d", downloaded.Code, downloaded.Body.Len(), len(archiveBytes))
	}
	if downloaded.Header().Get("Content-Length") != strconv.Itoa(len(archiveBytes)) || downloaded.Header().Get("X-Filing-Result-Digest") != digest || digestBytes(downloaded.Body.Bytes()) != digest {
		t.Fatal("加密下载大小/摘要头或实际摘要不一致")
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_export_archives SET archive_size=archive_size WHERE check_id=$1`, checkID); err == nil || !strings.Contains(err.Error(), "55000") {
		t.Fatalf("加密归档UPDATE必须被拒绝: %v", err)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM filing_task_export_archives WHERE check_id=$1`, checkID); err == nil || !strings.Contains(err.Error(), "55000") {
		t.Fatalf("加密归档DELETE必须被拒绝: %v", err)
	}
	// 错误钥匙/缺失钥匙统一503，不返回密文或部分ZIP。
	otherKey := newFilingTestProtector(t)
	enableFilingEncryption(h, otherKey)
	wrong := h.do(http.MethodGet, downloadPath, "")
	assertArchiveUnavailable503(t, "加密归档错误钥匙", wrong)
	enableFilingEncryption(h, nil)
	missing := h.do(http.MethodGet, downloadPath, "")
	assertArchiveUnavailable503(t, "加密归档缺失钥匙", missing)
	enableFilingEncryption(h, protector)
	// 第二个加密归档用于跨行scope替换；两个归档原密文必不同（不同检查scope/随机信封）。
	secondBytes := append([]byte("PK\x03\x04second-encrypted-export-"), bytes.Repeat([]byte{0x23}, 4100)...)
	fake.mu.Lock()
	fake.archive = append([]byte(nil), secondBytes...)
	fake.mu.Unlock()
	secondExported := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if secondExported.Code != http.StatusOK || !bytes.Equal(secondExported.Body.Bytes(), secondBytes) {
		t.Fatal("第二个加密导出失败")
	}
	secondID := secondExported.Header().Get("X-Filing-Check-Id")
	var firstCipher, secondCipher []byte
	if err := pool.QueryRow(t.Context(), `SELECT (array_agg(archive_ciphertext))[1] FROM filing_task_export_archives WHERE check_id=$1`, checkID).Scan(&firstCipher); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT archive_ciphertext FROM filing_task_export_archives WHERE check_id=$1`, secondID).Scan(&secondCipher); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(firstCipher, secondCipher) {
		t.Fatal("不同检查scope密文不得相同")
	}
	disable := func() {
		t.Helper()
		if _, err := pool.Exec(t.Context(), `ALTER TABLE filing_task_export_archives DISABLE TRIGGER filing_task_export_archives_no_update_delete`); err != nil {
			t.Fatal(err)
		}
	}
	enable := func() {
		t.Helper()
		if _, err := pool.Exec(t.Context(), `ALTER TABLE filing_task_export_archives ENABLE TRIGGER filing_task_export_archives_no_update_delete`); err != nil {
			t.Fatal(err)
		}
	}
	swap := func(firstValue, secondValue []byte) {
		t.Helper()
		disable()
		if _, err := pool.Exec(t.Context(), `UPDATE filing_task_export_archives SET archive_ciphertext=CASE check_id WHEN $1 THEN $3::bytea WHEN $2 THEN $4::bytea END WHERE check_id IN ($1,$2)`, checkID, secondID, firstValue, secondValue); err != nil {
			t.Fatal(err)
		}
		enable()
	}
	// 测试夹具模拟底层存储被篡改（正常应用受触发器禁止）：跨检查scope交换密文后各自认证失败。
	swap(secondCipher, firstCipher)
	assertArchiveUnavailable503(t, "加密归档跨检查scope一", h.do(http.MethodGet, downloadPath, ""))
	assertArchiveUnavailable503(t, "加密归档跨检查scope二", h.do(http.MethodGet, base+"/exports/"+secondID+"/download", ""))
	swap(firstCipher, secondCipher)
	if restored := h.do(http.MethodGet, downloadPath, ""); restored.Code != http.StatusOK || !bytes.Equal(restored.Body.Bytes(), archiveBytes) {
		t.Fatal("恢复原密文后应可下载原ZIP")
	}
	// 单字节密文篡改必须GCM失败。
	corrupt := append([]byte(nil), firstCipher...)
	corrupt[len(corrupt)-1] ^= 0xff
	disable()
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_export_archives SET archive_ciphertext=$2 WHERE check_id=$1`, checkID, corrupt); err != nil {
		t.Fatal(err)
	}
	enable()
	assertArchiveUnavailable503(t, "加密归档篡改密文", h.do(http.MethodGet, downloadPath, ""))
	disable()
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_export_archives SET archive_ciphertext=$2 WHERE check_id=$1`, checkID, firstCipher); err != nil {
		t.Fatal(err)
	}
	enable()
	final := h.do(http.MethodGet, downloadPath, "")
	if final.Code != http.StatusOK || !bytes.Equal(final.Body.Bytes(), archiveBytes) || bytes.Contains(final.Body.Bytes(), []byte("SENSITIVE-EXPORT-MARKER-NOT-REAL")) {
		t.Fatal("恢复原密文后最终下载不一致")
	}

	if bytes.Contains(exported.Body.Bytes(), []byte("SENSITIVE-EXPORT-MARKER-NOT-REAL")) || bytes.Contains(final.Body.Bytes(), []byte("SENSITIVE-EXPORT-MARKER-NOT-REAL")) {
		t.Fatal("导出/下载ZIP不应包含未生成标记")
	}
}
