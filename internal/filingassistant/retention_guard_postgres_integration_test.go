package filingassistant

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestArchivedTaskPostgresAllWritersRejectedAndUnarchiveReleases(t *testing.T) {
	h, pool := newPostgresHarness(t)
	created := h.create(t, "op-pg-guard-create", "真实归档保护", generationContent, generationRV)
	taskID := created.TaskID
	archivedAt := time.Now().UTC().Add(-time.Hour)
	if _, err := pool.Exec(t.Context(), `UPDATE filing_tasks SET status='archived',archived_at=$2 WHERE id=$1`, taskID, archivedAt); err != nil {
		t.Fatal(err)
	}
	before := h.getTask(t, taskID)
	if before.Status != "archived" || before.ArchivedAt == nil || !before.ArchivedAt.Equal(archivedAt) {
		t.Fatalf("归档时间投影错误: %+v", before)
	}
	ctx := context.Background()
	store := h.service.store.(*postgresStore)
	zero := [32]byte{}
	one := [32]byte{1}
	digest := digestHex(zero[:])
	checks := []struct {
		name string
		run  func() error
	}{
		{"save", func() error {
			_, err := store.save(ctx, unitA, ownerA, saveCommand{TaskID: taskID, ExpectedRevision: 1, OperationID: "guard-pg-save", Content: []byte(generationContent), ContentDigest: one, Source: "manual", ChangeSummary: "不应写入", ResourceVersion: generationRV, RequestDigest: one})
			return err
		}},
		{"restore", func() error {
			_, err := store.restore(ctx, unitA, ownerA, restoreCommand{TaskID: taskID, ExpectedRevision: 1, FromRevision: 1, OperationID: "guard-pg-restore", RequestDigest: one})
			return err
		}},
		{"createCheck", func() error {
			_, err := store.createCheck(ctx, unitA, ownerA, storedCheck{TaskID: taskID, Revision: 1, Kind: checkKindExport, ResourceVersion: generationRV, InputDigest: digest, ResultDigest: digest})
			return err
		}},
		{"createImport", func() error {
			_, err := store.createImport(ctx, unitA, ownerA, createImportCommand{TaskID: taskID, Revision: 1, FileName: "guard.docx", FileDigest: one, OriginalBytes: []byte("x"), ExtractionStatus: "extracted", ResourceVersion: generationRV})
			return err
		}},
		{"createDeepCheck", func() error {
			_, err := store.createDeepCheck(ctx, unitA, ownerA, storedDeepCheck{TaskID: taskID, Revision: 1, ResourceVersion: generationRV, InputDigest: digest, ResultDigest: digest, Result: deepCheckResult{Status: deepCheckComplete, Coverage: deepCheckCoverage{Status: deepCheckComplete}}})
			return err
		}},
		{"createHandoff", func() error {
			_, err := store.createHandoff(ctx, unitA, ownerA, handoffCreateCommand{TaskID: taskID, Revision: 1, ResourceVersion: generationRV})
			return err
		}},
		{"refresh", func() error {
			_, err := store.refreshResourceVersion(ctx, unitA, ownerA, resourceRefreshCommand{TaskID: taskID, ExpectedRevision: 1, OperationID: "guard-pg-refresh", LatestResourceVersion: refreshLatestRV, RequestDigest: one})
			return err
		}},
		{"applyImport", func() error {
			_, err := store.applyImport(ctx, unitA, ownerA, importApplyCommand{TaskID: taskID, ImportID: testUUID(), ExpectedRevision: 1, OperationID: "guard-pg-apply", RequestDigest: one})
			return err
		}},
		{"undoImport", func() error {
			_, err := store.undoImport(ctx, unitA, ownerA, importUndoCommand{TaskID: taskID, ImportID: testUUID(), ExpectedRevision: 1, OperationID: "guard-pg-undo", RequestDigest: one})
			return err
		}},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(); !errors.Is(err, errTaskArchived) {
				t.Fatalf("%s归档写入必须返回errTaskArchived，实际%T %v", tc.name, err, err)
			}
		})
	}
	counts := map[string]int64{"revisions": retentionCount(t, pool, `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, taskID), "requests": retentionCount(t, pool, `SELECT count(*) FROM filing_task_requests WHERE task_id=$1`, taskID), "audits": retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit WHERE task_id=$1`, taskID), "checks": retentionCount(t, pool, `SELECT count(*) FROM filing_task_checks WHERE task_id=$1`, taskID), "imports": retentionCount(t, pool, `SELECT count(*) FROM filing_task_imports WHERE task_id=$1`, taskID), "deepChecks": retentionCount(t, pool, `SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1`, taskID), "handoffs": retentionCount(t, pool, `SELECT count(*) FROM filing_task_handoffs WHERE task_id=$1`, taskID)}
	if counts["revisions"] != 1 || counts["requests"] != 1 || counts["audits"] != 1 || counts["checks"] != 0 || counts["imports"] != 0 || counts["deepChecks"] != 0 || counts["handoffs"] != 0 {
		t.Fatalf("归档写保护失败后产生记录: %v", counts)
	}
	afterRejected := h.getTask(t, taskID)
	if afterRejected.Status != "archived" || afterRejected.CurrentRevision != 1 || afterRejected.ContentDigest != before.ContentDigest || string(afterRejected.Content) != string(before.Content) || !afterRejected.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("归档写拒绝不得改内容/修订/版本/更新时间")
	}
	// 恢复后同一操作号可成功保存，证明归档拒绝未消耗操作号；读取/历史始终可用。
	if _, err := store.unarchive(ctx, unitA, ownerA, taskID, ownerA, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	saved := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+taskID+"/save", saveBody(t, "guard-pg-save", 1, contentA, "manual", "恢复后保存", generationRV))
	if saved.Code != http.StatusOK {
		t.Fatalf("恢复后保存失败: %d %s", saved.Code, saved.Body.String())
	}
	if current := h.getTask(t, taskID); current.Status != "active" || current.ArchivedAt != nil || current.CurrentRevision != 2 {
		t.Fatalf("恢复后保存状态错误: %+v", current)
	}
}
