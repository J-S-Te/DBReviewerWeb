package precheck

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"grade-business/internal/filingcontract"
)

type schedulingModel struct {
	t       *testing.T
	block   map[string]bool
	started chan string
	stopped chan string
}

// respond 用途 模拟慢批次与可完成批次，观察原件归属和取消传播。
// 参数 w、r 为本机 HTTP 连接和请求，manifest 为本次审核附件及授权清单。
// 返回值 无，阻塞项只能随本批请求取消而退出。
func (m *schedulingModel) respond(w http.ResponseWriter, r *http.Request, manifest reviewerManifest) {
	if !manifest.AuthorizeText || len(manifest.Attachments) != 1 {
		w.WriteHeader(400)
		return
	}
	id := manifest.Attachments[0].ID
	// 与实际服务一致，进入长时间处理前先将第一条阶段回执刷新给平台。
	if err := json.NewEncoder(w).Encode(reviewerEvent{Version: 1, Type: "progress", Stage: "materials", Total: 1}); err != nil {
		m.t.Error(err)
		return
	}
	w.(http.Flusher).Flush()
	m.started <- id
	if m.block[id] {
		select {
		case <-r.Context().Done():
			m.stopped <- id
		case <-time.After(5 * time.Second):
			m.t.Error("慢审核未收到连接取消")
		}
		return
	}
	out := reviewerReply{}
	out.Checks = []filingcontract.Result{{RuleID: "object_number", Status: "manual", Message: id}}
	writeTestResult(w, manifest, out)
}

// TestPrecheckBlockedFilingsDoNotHoldOtherJobs 用途 验证两个长任务占用旧并发上限后其他备案仍可完成。
// 参数 t 为隔离 PostgreSQL 和合成模型上下文。
// 返回值 无。
func TestPrecheckBlockedFilingsDoNotHoldOtherJobs(t *testing.T) {
	const first = "00000000-0000-4000-8000-000000000011"
	const second = "00000000-0000-4000-8000-000000000012"
	const other = "00000000-0000-4000-8000-000000000013"
	model := &schedulingModel{
		block: map[string]bool{first: true, second: true}, started: make(chan string, 8), stopped: make(chan string, 8),
	}
	service := schedulerFixture(t, model, first, second, other)
	job1, job2 := startSchedulerJob(t, service, first), startSchedulerJob(t, service, second)
	for range 2 {
		select {
		case <-model.started:
		case <-time.After(2 * time.Second):
			t.Fatal("旧两个并发名额应先进入慢任务")
		}
	}
	job3 := startSchedulerJob(t, service, other)
	waitSchedulerStatus(t, service, other, job3.ID, "succeeded")
	waitSchedulerStatus(t, service, first, job1.ID, "running")
	waitSchedulerStatus(t, service, second, job2.ID, "running")
}

// TestPrecheckCancelStopsOnlyOneFiling 用途 验证中断已领取的任务，并让同备案的新版本继续执行。
// 参数 t 为隔离数据库、两份有效备案与纯本地模型上下文。
// 返回值 无。
func TestPrecheckCancelStopsOnlyOneFiling(t *testing.T) {
	const first = "00000000-0000-4000-8000-000000000021"
	const other = "00000000-0000-4000-8000-000000000022"
	model := &schedulingModel{
		block: map[string]bool{first: true, other: true}, started: make(chan string, 8), stopped: make(chan string, 8),
	}
	service := schedulerFixture(t, model, first, other)
	job := startSchedulerJob(t, service, first)
	otherJob := startSchedulerJob(t, service, other)
	for range 2 {
		select {
		case <-model.started:
		case <-time.After(2 * time.Second):
			t.Fatal("两条备案都应在运行")
		}
	}
	mux := http.NewServeMux()
	service.Register(mux)
	cancelSchedulerJob(t, mux, other, job.ID, http.StatusNotFound)
	if _, err := service.pool.Exec(t.Context(), "UPDATE business_cases SET material_revision=2 WHERE id=$1", first); err != nil {
		t.Fatal(err)
	}
	waiting := startSchedulerJob(t, service, first)
	waitSchedulerStatus(t, service, first, waiting.ID, "queued")
	cancelSchedulerJob(t, mux, first, waiting.ID, http.StatusOK)
	select {
	case stopped := <-model.stopped:
		if stopped != first {
			t.Fatalf("停止了其他备案：%s", stopped)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("结束请求未传递给正在运行的模型")
	}
	waitSchedulerStatus(t, service, other, otherJob.ID, "running")
	waitSchedulerStatus(t, service, first, job.ID, "cancelled")
	cancelSchedulerJob(t, mux, first, waiting.ID, http.StatusOK)
	cancelSchedulerJob(t, mux, first, job.ID, http.StatusOK)
	next := startSchedulerJob(t, service, first)
	if next.ID == waiting.ID || next.ID == job.ID {
		t.Fatal("结束后应允许新批次")
	}
	waitSchedulerStatus(t, service, first, next.ID, "running")
}

// TestPrecheckCancellationUsesFilingLock 用途 验证同备案结束与领取串行，另一备案仍能结束。
// 参数 t 为隔离数据库和端到端事务上下文。
// 返回值 无。
func TestPrecheckCancellationUsesFilingLock(t *testing.T) {
	const first = "00000000-0000-4000-8000-0000000000a1"
	const upper = "00000000-0000-4000-8000-0000000000A1"
	const other = "00000000-0000-4000-8000-0000000000b2"
	pool := isolatedPool(t)
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	job, otherJob := startSchedulerJob(t, service, first), startSchedulerJob(t, service, other)
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), `SELECT pg_advisory_xact_lock(`+filingLockKey+`)`, first); err != nil {
		t.Fatal(err)
	}
	limited, stop := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer stop()
	if _, err := service.cancel(limited, upper, job.ID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("同备案结束应等待正在持锁的操作：%v", err)
	}
	if stopped, err := service.cancel(t.Context(), other, otherJob.ID); err != nil || stopped.Status != "cancelled" {
		t.Fatalf("另一备案执行应独立：%s，%v", stopped.Status, err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if stopped, err := service.cancel(t.Context(), first, job.ID); err != nil || stopped.Status != "cancelled" {
		t.Fatalf("领取事务释放后可结束本备案：%s，%v", stopped.Status, err)
	}
}

// schedulerFixture 用途 启用独立的平台请求与后台领取实例验证跨进程等价的队列协调。
// 参数 t 为测试生命周期，model 模拟可观察的审核端，filings 为独立备案标识。
// 返回值 受理请求的平台实例，业务库材料换版仅影响对应备案。
func schedulerFixture(t *testing.T, model *schedulingModel, filings ...string) *Service {
	t.Helper()
	model.t = t
	pool := isolatedPool(t)
	for _, id := range filings {
		_, err := pool.Exec(t.Context(), `INSERT INTO business_cases
            (id,kind,number,system_name,organization_name,assessment_org,level,material_revision)
            VALUES ($1,'filing',$2,'合成系统','合成单位','测试机构','2',1)`, id, id)
		if err != nil {
			t.Fatal(err)
		}
	}
	source := func(ctx context.Context, id string) (Snapshot, error) {
		snapshot, err := testSnapshot(ctx, id)
		if err == nil {
			err = pool.QueryRow(ctx, "SELECT material_revision FROM business_cases WHERE id=$1", id).Scan(&snapshot.Revision)
		}
		return snapshot, err
	}
	api := New(pool, source)
	worker := New(pool, source)
	serveTestReviewer(t, api, model.respond)
	serveTestReviewer(t, worker, model.respond)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(ctx)
	}()
	t.Cleanup(func() { stop(); <-done })
	return api
}

// startSchedulerJob 用途 提交测试备案以观察真实持久队列。
// 参数 t、service 和 filing 分别为测试上下文、业务服务与备案编号。
// 返回值 新入队或正在处理的该备案批次。
func startSchedulerJob(t *testing.T, service *Service, filing string) Job {
	t.Helper()
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

// waitSchedulerStatus 用途 等待读取到指定备案和批次的持久化状态。
// 参数 t、service、filing、job、status 分别为测试上下文、服务、备案、批次与预期状态。
// 返回值 无。
func waitSchedulerStatus(t *testing.T, service *Service, filing, job, status string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	var current Job
	for time.Now().Before(deadline) {
		result, err := service.Get(t.Context(), filing, job)
		if err != nil {
			t.Fatal(err)
		}
		if result.Status == status {
			return
		}
		current = result
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("批次需要到达 %s，实际 %s", status, current.Status)
}

// cancelSchedulerJob 用途 从另一服务实例发送精确到备案和批次的结束请求。
// 参数 t、mux、filing、job、status 为测试、路由、备案、批次与预期 HTTP 状态。
// 返回值 无。
func cancelSchedulerJob(t *testing.T, mux http.Handler, filing, job string, status int) {
	t.Helper()
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost,
		"/api/v1/filings/"+filing+"/prechecks/"+job+"/cancel", nil))
	if response.Code != status {
		t.Fatalf("结束预审返回 HTTP %d，预期 %d", response.Code, status)
	}
	if status == http.StatusOK {
		var result Job
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil || result.Status != "cancelled" {
			t.Fatalf("应返回已结束状态，实际 %s，解码错误 %v", result.Status, err)
		}
	}
}
