package precheck

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"grade-business/internal/jobqueue"
)

// TestUploadedFilingPreparesBeforeAuditAndSharesClaim 用途 验证上传唤醒预热，独占预热不阻塞正式审核。
// 参数 t 为使用隔离数据库的测试上下文。
// 返回值 无；同版重复预热、擅自外发或正式审核被预热阻塞时失败。
func TestUploadedFilingPreparesBeforeAuditAndSharesClaim(t *testing.T) {
	ctx := t.Context()
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES('filing','WARM-01','样例系统','样例单位','样例机构','2') RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	material := Material{ID: "fixture", Kind: "filing_form", FileName: "备案表.docx", Digest: strings.Repeat("a", 64)}
	snapshot := Snapshot{Revision: 1, Materials: []Material{material}}

	s := New(pool, func(context.Context, string) (Snapshot, error) { return snapshot, nil })
	var calls atomic.Int32
	started, audited, release := make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	serveTestReviewer(t, s, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		if len(m.Attachments) != 1 || m.Attachments[0].ID != material.ID || m.AuthorizeImages || m.AuthorizeText {
			t.Error("预热与未授权主审均只能传本批原件，不可调用模型")
		}
		switch r.URL.Path {
		case "/v1/prepare":
			if m.Unit != nil || m.Directory != nil || m.ResumeKey != "" || m.VisualRecheck != nil || r.FormValue("previous") != "" {
				t.Error("预热不得携带名录、历史或补审目标")
			}
			if calls.Add(1) == 1 {
				started <- struct{}{}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			io.WriteString(w, `{"prepared":true}`)
		case "/v1/audits":
			audited <- struct{}{}
			writeTestResult(w, m, reviewerReply{})
		default:
			t.Error("收到意外的审核请求")
			w.WriteHeader(http.StatusNotFound)
		}
	})
	if _, err := pool.Exec(ctx, "UPDATE business_cases SET material_revision=1 WHERE id=$1", filing); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		s.NotifyPreparation()
	}
	if len(s.preparationWake) != preparationWorkers {
		t.Fatal("上传通知应合并唤醒所有预热工人")
	}
	workers, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- s.prepareOnce(workers) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("未点击审核也应领取预热，实际返回 %v", err)
	case <-time.After(time.Second):
		t.Fatal("上传后的预热未启动")
	}
	job, err := s.Start(ctx, filing)
	if err != nil || job.Status != "queued" || job.PreparingMaterials || job.QueueReason != "capacity" ||
		job.QueueAhead == nil || *job.QueueAhead != 0 {
		t.Fatalf("预热不应阻塞主审排队，状态=%s，原因=%s，错误=%v", job.Status, job.QueueReason, err)
	}
	competing, cancelCompeting := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancelCompeting()
	if err := s.prepareOnce(competing); err != nil || calls.Load() != 1 {
		t.Fatalf("同版预热应由一个工人领取，实际 %d 次，错误 %v", calls.Load(), err)
	}
	loopDone := make(chan struct{})
	ready := time.Now()
	go func() { s.Run(workers); close(loopDone) }()
	defer func() { stop(); <-loopDone }()
	waitForFastClaim(t, s, filing, job.ID, ready, 200*time.Millisecond)
	select {
	case <-audited:
	case <-time.After(time.Second):
		t.Fatal("审核接口必须能在预热尚未完成时调用")
	}
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := s.prepareOnce(ctx); err != nil || calls.Load() != 1 {
		t.Fatalf("同版预热完成后不应循环领取，实际 %d 次，错误 %v", calls.Load(), err)
	}
}

// waitForFastClaim 用途 以数据库记录验证抢锁启动时间，不用结果完成时间代替。
// 参数 t、s、filing、job、began、limit 为测试、预审服务、备案号、批次号、触发时间和允许延迟。
// 返回值 无；超过观察期限或入队后未领取时失败。
func waitForFastClaim(t *testing.T, s *Service, filing, job string, began time.Time, limit time.Duration) {
	t.Helper()
	deadline := time.After(limit)
	tick := time.NewTicker(3 * time.Millisecond)
	defer tick.Stop()
	for {
		current, err := s.Get(t.Context(), filing, job)
		if err != nil {
			t.Fatal(err)
		}
		if current.Status != "queued" {
			delay := time.Since(began)
			if delay > limit {
				t.Fatalf("领取延迟 %s，超过 %s", delay, limit)
			}
			t.Logf("触发后 %s 观测到 Worker 已领取，状态 %s", delay, current.Status)
			return
		}
		select {
		case <-deadline:
			t.Fatalf("任务在 %s 内仍未领取", limit)
		case <-tick.C:
		}
	}
}

// TestPrecheckQueueCommitWakeAndDurableFallback 用途 测量空闲审核工人收到提交信号与跨实例漏信号时的领取延迟。
// 参数 t 为独立数据库和真实队列的测试上下文。
// 返回值 无；任务错过提交信号或兜底扫描时失败。
func TestPrecheckQueueCommitWakeAndDurableFallback(t *testing.T) {
	for _, local := range []bool{true, false} {
		name, limit := "跨实例轮询", 5*time.Second
		if local {
			name, limit = "提交即时唤醒", 200*time.Millisecond
		}
		t.Run(name, func(t *testing.T) {
			pool := isolatedPool(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var filing string
			if err := pool.QueryRow(ctx, `INSERT INTO business_cases
				(kind,number,system_name,organization_name,assessment_org,level)
				VALUES('filing','WAKE-01','样例系统','样例单位','样例机构','2') RETURNING id::text`).Scan(&filing); err != nil {
				t.Fatal(err)
			}
			source := func(context.Context, string) (Snapshot, error) { return Snapshot{}, nil }
			worker := New(pool, source)
			submitter := worker
			if !local {
				submitter = New(pool, source)
			}
			idle := make(chan struct{})
			exited := make(chan struct{})
			go func() {
				defer close(exited)
				var active sync.Map
				var group sync.WaitGroup
				var first sync.Once
				jobqueue.RunNotified(ctx, 1, queuePollInterval, worker.reviewWake, func(ctx context.Context) error {
					err := worker.dispatchReadyFilings(ctx, &active, &group)
					first.Do(func() { close(idle) })
					return err
				}, func(err error) { t.Error(err) })
				group.Wait()
			}()
			defer func() { cancel(); <-exited }()
			<-idle // 已在空队列完成首次扫描，后续领取无法由首次扫描碰巧完成。
			started := time.Now()
			job, err := submitter.Start(ctx, filing)
			if err != nil {
				t.Fatal(err)
			}
			if job.QueueReason != "capacity" || job.QueueAhead == nil || *job.QueueAhead != 0 {
				t.Fatalf("空队列应返回 0 项在前，实际 %q %v", job.QueueReason, job.QueueAhead)
			}
			waitForFastClaim(t, worker, filing, job.ID, started, limit)
			if !local && time.Since(started) < queuePollInterval-100*time.Millisecond {
				t.Fatal("未连接唤醒信号的工人应由轮询领取")
			}
		})
	}
}
