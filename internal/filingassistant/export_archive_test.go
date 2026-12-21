package filingassistant

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"grade-business/internal/access"
)

func memoryDownloadExport(h *testHarness, path string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec
}

func TestExportArchiveMemoryDownloadHeadersImmutableQuotaAndOldExports(t *testing.T) {
	h, fake := newGenerationHarness(t)
	archiveBytes := append([]byte("PK\x03\x04memory-export-archive-"), bytes.Repeat([]byte{0, 1, 2, 250}, 700)...)
	fake.mu.Lock()
	fake.archive = append([]byte(nil), archiveBytes...)
	fake.mu.Unlock()
	created := h.create(t, "op-archive-memory-create", "内存导出归档", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	exported := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if exported.Code != http.StatusOK {
		t.Fatalf("导出失败: %d %s", exported.Code, exported.Body.String())
	}
	if !bytes.Equal(exported.Body.Bytes(), archiveBytes) {
		t.Fatal("导出响应ZIP与假助手原字节不一致")
	}
	checkID := exported.Header().Get("X-Filing-Check-Id")
	digest := digestBytes(archiveBytes)
	if !uuidRE.MatchString(checkID) || exported.Header().Get("X-Filing-Result-Digest") != digest || exported.Header().Get("Content-Length") != strconv.Itoa(len(archiveBytes)) {
		t.Fatal("导出响应归档头不完整")
	}
	stored := h.store.checks[checkID]
	if !bytes.Equal(stored.archive, archiveBytes) || stored.check.Kind != checkKindExport || stored.check.ResultDigest != digest {
		t.Fatal("成功后内存必须原子保存同一ZIP与检查元数据")
	}
	// 修改上游/原始缓冲区不得改变已归档字节；下载与生成使用同一摘要。
	if len(archiveBytes) > 0 {
		archiveBytes[0] ^= 0xff
	}
	beforeTask := h.getTask(t, created.TaskID)
	beforeRequests := len(h.store.requests)
	beforeApps := len(h.store.applications)
	beforeChecks := len(h.store.checks)
	downloadPath := base + "/exports/" + checkID + "/download"
	downloaded := h.do(http.MethodGet, downloadPath, "")
	if downloaded.Code != http.StatusOK || !bytes.Equal(downloaded.Body.Bytes(), exported.Body.Bytes()) {
		t.Fatalf("归档下载与生成ZIP不一致: %d len=%d/%d", downloaded.Code, downloaded.Body.Len(), exported.Body.Len())
	}
	if downloaded.Header().Get("Content-Type") != "application/zip" || downloaded.Header().Get("Content-Disposition") != `attachment; filename="DBFiling.zip"` || downloaded.Header().Get("Content-Length") != strconv.Itoa(exported.Body.Len()) || downloaded.Header().Get("Cache-Control") != "no-store" || downloaded.Header().Get("X-Content-Type-Options") != "nosniff" || downloaded.Header().Get("Accept-Ranges") != "none" || downloaded.Header().Get("X-Filing-Result-Digest") != digest || downloaded.Header().Get("X-Filing-Check-Id") != checkID || downloaded.Header().Get("X-Filing-Revision") != "1" || downloaded.Header().Get("X-Filing-Object-Index") != "0" {
		t.Fatalf("归档下载安全/摘要头错误: %v", downloaded.Header())
	}
	if got := digestBytes(downloaded.Body.Bytes()); got != digest || got != downloaded.Header().Get("X-Filing-Result-Digest") {
		t.Fatal("下载内容SHA-256与生成响应/归档摘要不符")
	}
	// Range不提供部分内容；忽略Range返回完整200/Accept-Ranges none，不泄露错误摘要。
	partialReq := memoryDownloadExport(h, downloadPath, map[string]string{"Range": "bytes=0-3"})
	if partialReq.Code != http.StatusOK || !bytes.Equal(partialReq.Body.Bytes(), downloaded.Body.Bytes()) || partialReq.Header().Get("Content-Range") != "" {
		t.Fatal("范围请求必须返回完整归档或明确不支持，不得返回错误部分字节")
	}
	if second := h.do(http.MethodGet, downloadPath, ""); second.Code != http.StatusOK || second.Body.String() != downloaded.Body.String() {
		t.Fatal("重复下载不稳定")
	}
	if afterTask := h.getTask(t, created.TaskID); afterTask.CurrentRevision != beforeTask.CurrentRevision || afterTask.UpdatedAt != beforeTask.UpdatedAt || !bytes.Equal(afterTask.Content, beforeTask.Content) || len(h.store.requests) != beforeRequests || len(h.store.applications) != beforeApps || len(h.store.checks) != beforeChecks {
		t.Fatal("下载只读不得改任务/修订/归档/回执")
	}
	// 同一任务另一次导出新增独立检查/归档，不覆盖旧件。
	secondBytes := []byte("PK\x03\x04second-archive-different")
	fake.mu.Lock()
	fake.archive = append([]byte(nil), secondBytes...)
	fake.mu.Unlock()
	secondExport := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if secondExport.Code != http.StatusOK || !bytes.Equal(secondExport.Body.Bytes(), secondBytes) {
		t.Fatal("第二次导出失败")
	}
	secondID := secondExport.Header().Get("X-Filing-Check-Id")
	if secondID == checkID {
		t.Fatal("导出检查ID必须独立")
	}
	if oldAgain := h.do(http.MethodGet, downloadPath, ""); !bytes.Equal(oldAgain.Body.Bytes(), downloaded.Body.Bytes()) {
		t.Fatal("新导出覆盖旧归档")
	}
	if newDown := h.do(http.MethodGet, base+"/exports/"+secondID+"/download", ""); newDown.Code != http.StatusOK || !bytes.Equal(newDown.Body.Bytes(), secondBytes) {
		t.Fatal("新归档下载不一致")
	}
	// 旧元数据导出（无ZIP归档字节）明确export_archive_unavailable；其他kind/不存在统一not_found。
	legacy, err := h.store.createCheck(context.Background(), unitA, ownerA, storedCheck{Kind: checkKindExport, TaskID: created.TaskID, Revision: 1, ObjectIndex: 0, ResourceVersion: generationRV, InputDigest: digestBytes([]byte("legacy-input")), ResultDigest: digest})
	if err != nil {
		t.Fatal(err)
	}
	legacyResp := h.do(http.MethodGet, base+"/exports/"+legacy.ID+"/download", "")
	assertCode(t, legacyResp, http.StatusNotFound, "export_archive_unavailable")
	if bytes.HasPrefix(legacyResp.Body.Bytes(), []byte("PK")) {
		t.Fatal("旧导出不得伪下载")
	}
	preflight, err := h.store.createCheck(context.Background(), unitA, ownerA, storedCheck{Kind: checkKindPreflight, TaskID: created.TaskID, Revision: 1, ObjectIndex: 0, ResourceVersion: generationRV, InputDigest: digestBytes([]byte("pre")), ResultDigest: digestBytes([]byte(`{"checkedCount":1,"issues":[]}`)), Report: &preflightReport{CheckedCount: 1, Issues: []preflightIssue{}}})
	if err != nil {
		t.Fatal(err)
	}
	assertCode(t, h.do(http.MethodGet, base+"/exports/"+preflight.ID+"/download", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, base+"/exports/"+testUUID()+"/download", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, base+"/exports/not-a-uuid/download", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, downloadPath+"?download=1", ""), http.StatusBadRequest, "invalid_input")
	// 归档任务仍可读下载；新的导出写被task_archived拒绝。
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	archiveMemoryTask(h.store.tasks[created.TaskID], now)
	if archivedDown := h.do(http.MethodGet, downloadPath, ""); archivedDown.Code != http.StatusOK || !bytes.Equal(archivedDown.Body.Bytes(), downloaded.Body.Bytes()) {
		t.Fatal("已归档任务的历史导出ZIP仍应只读可下载")
	}
	checksBefore := len(h.store.checks)
	assertCode(t, h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1})), http.StatusConflict, "task_archived")
	if len(h.store.checks) != checksBefore {
		t.Fatal("归档任务导出拒绝不得写检查/归档")
	}
}

func TestExportArchiveMemoryQuotaAtomicAndPermissions(t *testing.T) {
	h, fake := newGenerationHarness(t)
	archiveBytes := bytes.Repeat([]byte("Q"), 100)
	fake.mu.Lock()
	fake.archive = append([]byte(nil), archiveBytes...)
	fake.mu.Unlock()
	created := h.create(t, "op-archive-quota-create", "导出归档配额", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	// 模拟任务已使用256MiB-10字节，新归档100字节必须拒绝；不创建check/archive，不向客户端写ZIP。
	fixtureID := testUUID()
	h.store.mu.Lock()
	h.store.checks[fixtureID] = memoryCheck{unitID: unitA, ownerID: ownerA, check: storedCheck{ID: fixtureID, Kind: checkKindExport, TaskID: created.TaskID, Revision: 1}, archiveSize: maxExportArchiveBytesPerTask - 10}
	h.store.mu.Unlock()
	response := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	assertQuotaResponse(t, response, quotaDimensionExportArchiveBytes, maxExportArchiveBytesPerTask)
	if bytes.HasPrefix(response.Body.Bytes(), []byte("PK")) || response.Header().Get("X-Filing-Check-Id") != "" {
		t.Fatal("配额拒绝不得泄露ZIP或检查头")
	}
	if len(h.store.checks) != 1 || len(h.store.tasks[created.TaskID].revisions) != 1 {
		t.Fatal("配额拒绝不得写检查/归档或修订")
	}
	// 恰好等于上限允许；随后任何新增（超过剩余10字节）再次拒绝。
	h.store.mu.Lock()
	h.store.checks[fixtureID] = memoryCheck{unitID: unitA, ownerID: ownerA, check: storedCheck{ID: fixtureID, Kind: checkKindExport, TaskID: created.TaskID, Revision: 1}, archiveSize: maxExportArchiveBytesPerTask - int64(len(archiveBytes))}
	h.store.mu.Unlock()
	allowed := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if allowed.Code != http.StatusOK || !bytes.Equal(allowed.Body.Bytes(), archiveBytes) {
		t.Fatalf("恰好达上限的导出应成功: %d %s", allowed.Code, allowed.Body.String())
	}
	if len(h.store.checks) != 2 {
		t.Fatal("成功导出必须新增检查与归档")
	}
	assertQuotaResponse(t, h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1})), quotaDimensionExportArchiveBytes, maxExportArchiveBytesPerTask)
	if len(h.store.checks) != 2 {
		t.Fatal("超限后不得写任何检查/归档")
	}
	// 权限/越权统一404，匿名401，非运营者403。
	checkID := allowed.Header().Get("X-Filing-Check-Id")
	download := base + "/exports/" + checkID + "/download"
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		resp := h.do(http.MethodGet, download, "")
		assertCode(t, resp, http.StatusNotFound, "not_found")
		if bytes.HasPrefix(resp.Body.Bytes(), []byte("Q")) {
			t.Fatal("越权下载不得泄露ZIP")
		}
	}
	h.setAnonymous()
	assertCode(t, h.do(http.MethodGet, download, ""), http.StatusUnauthorized, "authentication_required")
	h.setActor(access.Principal{ID: ownerA, Role: access.Regulator, SubjectID: unitA})
	assertCode(t, h.do(http.MethodGet, download, ""), http.StatusForbidden, "permission_denied")
	h.setActor(accessPrincipal(ownerA, unitA))
}
