package precheck

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
)

// TestAuditRefactorPreparationRolloutQueue 用途 验证首次领取旧版排队任务时按原授权接续。
// 参数 t 为专用隔离库测试上下文。
// 返回值 无。
func TestAuditRefactorPreparationRolloutQueue(t *testing.T) {
	ctx := t.Context()
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,material_revision)
		VALUES('filing','PREP-ROLLOUT-001','样本系统','样本单位','样本机构','2',1)
		RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	material := Material{ID: "fixture", Kind: "filing_form", FileName: "合成备案表.docx"}
	source := func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1, Materials: []Material{material}}, nil
	}
	before := New(pool, source)

	serveTestReviewer(t, before, func(http.ResponseWriter, *http.Request, reviewerManifest) {
		t.Error("旧平台排队期间不得自行读取附件或调用主审")
	})
	job, err := before.startWithAuthorization(ctx, filing, false, "synthetic-operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE filing_prechecks SET check_profile='before-rollout' WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	after := New(pool, source)
	var reads atomic.Int32
	serveTestReviewer(t, after, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		reads.Add(1)
		if r.URL.Path != "/v1/audits" || r.Header.Get("X-Reviewer-Revision") != "test" ||
			!m.AuthorizeText || m.AuthorizeImages || len(m.Attachments) != 1 || m.Attachments[0].ID != material.ID {
			t.Error("首次领取须绑定新服务版本并保留原来的文本授权")
		}
		running, err := after.Get(ctx, filing, job.ID)
		if err != nil || running.Status != "running" || running.Stale || running.PreparingMaterials {
			t.Errorf("首次领取后任务状态不正确，状态=%s，stale=%v，准备=%v，错误=%v",
				running.Status, running.Stale, running.PreparingMaterials, err)
		}
		writeTestResult(w, m, reviewerReply{})
	})
	cold, err := after.Get(ctx, filing, job.ID)
	if err != nil || cold.Status != "queued" || cold.Stale || cold.PreparingMaterials {
		t.Fatalf("旧配置未开始任务应可领取，状态=%s，stale=%v，错误=%v", cold.Status, cold.Stale, err)
	}
	initial, err := after.start(ctx, filing, false)
	if err != nil || initial.ID != job.ID || initial.PreparingMaterials || reads.Load() != 0 {
		t.Fatalf("重复发起应复用队列，合批 ID=%q，错误=%v", initial.ID, err)
	}
	var active sync.Map
	var workers sync.WaitGroup
	if err := after.dispatchReadyFilings(ctx, &active, &workers); err != nil {
		t.Fatal(err)
	}
	workers.Wait()
	finished, err := after.Get(ctx, filing, job.ID)
	if err != nil || finished.Status != "succeeded" || finished.Stale || reads.Load() != 1 {
		t.Fatalf("旧任务应在新服务上只执行一次，状态=%s，stale=%v，读取=%d，错误=%v",
			finished.Status, finished.Stale, reads.Load(), err)
	}
}
