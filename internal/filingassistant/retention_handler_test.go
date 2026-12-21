package filingassistant

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"
)

func archiveMemoryTask(task *memoryTask, at time.Time) {
	copied := at.UTC()
	task.status = "archived"
	task.archivedAt = &copied
}

func TestUnarchiveHandlerMemoryWindowOwnershipAndNoContentChanges(t *testing.T) {
	h := newTestHarness(t)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	h.service.now = func() time.Time { return now }
	created := h.create(t, "op-unarchive-memory-create", "内存归档恢复", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/unarchive"
	task := h.store.tasks[created.TaskID]
	before := h.getTask(t, created.TaskID)
	assertCode(t, h.do(http.MethodPost, base, "{}"), http.StatusConflict, "task_not_archived")
	archiveMemoryTask(task, now.Add(-30*24*time.Hour))
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		assertCode(t, h.do(http.MethodPost, base, "{}"), http.StatusNotFound, "not_found")
	}
	h.setAnonymous()
	assertCode(t, h.do(http.MethodPost, base, "{}"), http.StatusUnauthorized, "authentication_required")
	h.setActor(accessPrincipal(ownerA, unitA))
	for _, raw := range []string{`{"archivedAt":"2099-01-01T00:00:00Z"}`, `{"expectedRevision":1}`, `[]`, `{`, `null`} {
		assertCode(t, h.do(http.MethodPost, base, raw), http.StatusBadRequest, "invalid_input")
	}
	assertCode(t, h.do(http.MethodPost, base+"?archivedAt=now", "{}"), http.StatusBadRequest, "invalid_input")
	if task.status != "archived" || task.archivedAt == nil {
		t.Fatal("被拒绝恢复不得改变归档状态")
	}
	// 读取与历史在归档状态仍允许。
	if archivedRead := h.getTask(t, created.TaskID); archivedRead.Status != "archived" || archivedRead.ArchivedAt == nil || !archivedRead.ArchivedAt.Equal(now.Add(-30*24*time.Hour)) {
		t.Fatalf("归档任务必须可读且暴露归档时间: %+v", archivedRead)
	}
	response := h.do(http.MethodPost, base, "{}")
	if response.Code != http.StatusOK {
		t.Fatalf("窗口边界恢复失败: %d %s", response.Code, response.Body.String())
	}
	raw := decodeMap(t, response)
	if len(raw) != 4 || raw["taskId"] != created.TaskID || raw["status"] != "active" || raw["revision"].(float64) != 1 || raw["archivedAt"] != nil {
		t.Fatalf("恢复响应不符: %v", raw)
	}
	if _, exists := raw["archivedAt"]; !exists {
		t.Fatal("恢复响应必须显式archivedAt:null")
	}
	after := h.getTask(t, created.TaskID)
	if after.Status != "active" || after.ArchivedAt != nil || after.CurrentRevision != 1 || !after.UpdatedAt.Equal(now) || !reflect.DeepEqual(after.Content, before.Content) || len(task.revisions) != 1 || len(h.store.requests) != 1 || !task.updatedAt.Equal(now) {
		t.Fatal("恢复不得改正文/修订/回执，且必须把任务活动时间记为恢复时刻")
	}
	assertCode(t, h.do(http.MethodPost, base, "{}"), http.StatusConflict, "task_not_archived")
	archiveMemoryTask(task, now.Add(-30*24*time.Hour-time.Second))
	assertCode(t, h.do(http.MethodPost, base, "{}"), http.StatusConflict, "restore_window_expired")
	if task.status != "archived" || task.archivedAt == nil || !task.archivedAt.Equal(now.Add(-30*24*time.Hour-time.Second)) {
		t.Fatal("过期恢复失败不得修改或删除归档")
	}
}

func TestArchivedTaskAllMemoryStoreWritersRejectedAndReadsAllowed(t *testing.T) {
	h := newTestHarness(t)
	created := h.create(t, "op-guard-create", "归档只读", generationContent, generationRV)
	task := h.store.tasks[created.TaskID]
	archiveMemoryTask(task, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	if read := h.getTask(t, created.TaskID); read.Status != "archived" || read.ArchivedAt == nil {
		t.Fatal("归档任务读取必须允许")
	}
	ctx := context.Background()
	store := h.store
	id := created.TaskID
	zero := [32]byte{}
	one := [32]byte{1}
	digest := digestHex(zero[:])
	checks := []struct {
		name string
		run  func() error
	}{
		{"save", func() error {
			_, err := store.save(ctx, unitA, ownerA, saveCommand{TaskID: id, ExpectedRevision: 1, OperationID: "guard-save", Content: []byte(generationContent), ContentDigest: one, Source: "manual", ChangeSummary: "不应写入", ResourceVersion: generationRV, RequestDigest: one})
			return err
		}},
		{"restore", func() error {
			_, err := store.restore(ctx, unitA, ownerA, restoreCommand{TaskID: id, ExpectedRevision: 1, FromRevision: 1, OperationID: "guard-restore", RequestDigest: one})
			return err
		}},
		{"createCheck", func() error {
			_, err := store.createCheck(ctx, unitA, ownerA, storedCheck{TaskID: id, Revision: 1, Kind: checkKindExport, ResourceVersion: generationRV, InputDigest: digest, ResultDigest: digest})
			return err
		}},
		{"createImport", func() error {
			_, err := store.createImport(ctx, unitA, ownerA, createImportCommand{TaskID: id, Revision: 1, FileName: "guard.docx", FileDigest: one, OriginalBytes: []byte("x"), ExtractionStatus: "extracted", ResourceVersion: generationRV})
			return err
		}},
		{"createDeepCheck", func() error {
			_, err := store.createDeepCheck(ctx, unitA, ownerA, storedDeepCheck{TaskID: id, Revision: 1, ResourceVersion: generationRV, InputDigest: digest, ResultDigest: digest, Result: deepCheckResult{Status: deepCheckComplete, Coverage: deepCheckCoverage{Status: deepCheckComplete}}})
			return err
		}},
		{"createHandoff", func() error {
			_, err := store.createHandoff(ctx, unitA, ownerA, handoffCreateCommand{TaskID: id, Revision: 1, ResourceVersion: generationRV})
			return err
		}},
		{"refresh", func() error {
			_, err := store.refreshResourceVersion(ctx, unitA, ownerA, resourceRefreshCommand{TaskID: id, ExpectedRevision: 1, OperationID: "guard-refresh", LatestResourceVersion: refreshLatestRV, RequestDigest: one})
			return err
		}},
		{"applyImport", func() error {
			_, err := store.applyImport(ctx, unitA, ownerA, importApplyCommand{TaskID: id, ImportID: testUUID(), ExpectedRevision: 1, OperationID: "guard-apply", RequestDigest: one})
			return err
		}},
		{"undoImport", func() error {
			_, err := store.undoImport(ctx, unitA, ownerA, importUndoCommand{TaskID: id, ImportID: testUUID(), ExpectedRevision: 1, OperationID: "guard-undo", RequestDigest: one})
			return err
		}},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(); !errors.Is(err, errTaskArchived) {
				t.Fatalf("%s必须返回errTaskArchived，实际%v", tc.name, err)
			}
		})
	}
	if task.status != "archived" || len(task.revisions) != 1 || len(h.store.requests) != 1 || len(h.store.checks) != 0 || len(h.store.imports) != 0 || len(h.store.deepChecks) != 0 || len(h.store.handoffs) != 0 {
		t.Fatal("归档写保护拒绝后不得产生任何内容/检查/导入/清单/回执写入")
	}
}

func TestArchivedTaskHTTPWriteGuardAndRead(t *testing.T) {
	h, fake := newGenerationHarness(t)
	created := h.create(t, "op-guard-http-create", "HTTP归档保护", generationContent, generationRV)
	archiveMemoryTask(h.store.tasks[created.TaskID], time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	resp := h.do(http.MethodPost, base+"/save", saveBody(t, "op-guard-http-save", 1, generationContent, "manual", "不应保存", generationRV))
	assertCode(t, resp, http.StatusConflict, "task_archived")
	refresh := h.do(http.MethodPost, refreshResourcePath(created.TaskID), refreshBody(t, 1, "op-guard-http-refresh"))
	assertCode(t, refresh, http.StatusConflict, "task_archived")
	if task := h.store.tasks[created.TaskID]; task.current != 1 || len(task.revisions) != 1 || len(h.store.requests) != 1 {
		t.Fatal("HTTP归档写拒绝不得增版/回执")
	}
	if len(fake.recorded(http.MethodGet, "/v1/guides")) == 0 {
		t.Fatal("刷新保护测试应确实执行到存储锁而非被前置失败")
	}
	if read := h.getTask(t, created.TaskID); read.Status != "archived" || read.ArchivedAt == nil || len(read.Content) == 0 {
		t.Fatal("归档后任务及历史正文必须可读")
	}
}
