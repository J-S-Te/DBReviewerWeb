package filingassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestDeepCheckJobsPostgresSuccessDuplicateFixedRevisionAndOwnership(t *testing.T) {
	h, pool := newPostgresHarness(t)
	archive, _, _ := deepArchive(t, "pg-job-form-original", "pg-job-report-original", true)
	assistant := newFakeAssistant(t)
	assistant.archive = archive
	reviewer := newFakeDeepReviewer(t)
	reviewer.set(deepSuccessEvents(t, true), 0, "application/x-ndjson")
	h.service.assistant = assistant.client()
	h.service.deepReviewer = reviewer.gateway()
	created := h.create(t, "op-pg-job-create", "真实异步作业", generationContent, generationRV)
	path := jobPath(created.TaskID)
	resp := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if resp.Code != http.StatusAccepted || resp.Header().Get("X-Filing-Job-Created") != "true" {
		t.Fatalf("PG创建作业失败: %d %s", resp.Code, resp.Body.String())
	}
	job := decodeJob(t, resp.Body.Bytes())
	if job.Status != deepCheckJobQueued || job.TaskID != created.TaskID || job.ResourceVersion != generationRV || job.CheckID != nil {
		t.Fatalf("PG作业字段错误: %+v", job)
	}
	dup := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if dup.Code != http.StatusAccepted || dup.Header().Get("X-Filing-Job-Created") != "false" || decodeJob(t, dup.Body.Bytes()).ID != job.ID {
		t.Fatal("PG活跃唯一/重复POST未复用原作业")
	}
	// 排队后推进当前修订；作业固定修订1/object0/resourceVersion生成，不回退任务仍读历史检查。
	saved := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/save", saveBody(t, "op-pg-job-advance", 1, contentC, "manual", "作业排队后推进", generationRV))
	if saved.Code != http.StatusOK {
		t.Fatalf("PG推进修订失败: %d %s", saved.Code, saved.Body.String())
	}
	processed, err := h.service.processNextDeepCheckJob(t.Context())
	if err != nil || !processed {
		t.Fatalf("PG领取失败: %v %v", processed, err)
	}
	done := decodeJob(t, h.do(http.MethodGet, path+"/"+job.ID, "").Body.Bytes())
	if done.Status != deepCheckJobSucceeded || done.CheckID == nil || done.Revision != 1 || done.ObjectIndex != 0 || done.Attempts != 1 || done.ErrorCode != "" || done.FinishedAt == nil {
		t.Fatalf("PG作业成功状态错误: %+v", done)
	}
	viewResp := h.do(http.MethodGet, deepCheckPath(created.TaskID)+"/"+*done.CheckID, "")
	if viewResp.Code != http.StatusOK {
		t.Fatalf("PG checkId详情不可用: %d %s", viewResp.Code, viewResp.Body.String())
	}
	var view deepCheckView
	_ = json.Unmarshal(viewResp.Body.Bytes(), &view)
	if view.Revision != 1 || view.Status != deepCheckComplete || view.TaskID != created.TaskID {
		t.Fatalf("PG作业归档检查错误: %+v", view)
	}
	var status, errorCode string
	var checkID string
	var attempts int
	if err := pool.QueryRow(t.Context(), `SELECT status,COALESCE(error_code,''),check_id::text,attempts FROM filing_task_deep_check_jobs WHERE id=$1`, job.ID).Scan(&status, &errorCode, &checkID, &attempts); err != nil || status != "succeeded" || errorCode != "" || checkID != *done.CheckID || attempts != 1 {
		t.Fatalf("PG持久状态错误: %s %q %s %d %v", status, errorCode, checkID, attempts, err)
	}
	if h.getTask(t, created.TaskID).CurrentRevision != 2 {
		t.Fatal("PG作业不得改当前修订")
	}
	if reviewer.count() != 1 || len(assistant.recorded(http.MethodPost, "/v1/documents/export")) != 1 {
		t.Fatal("PG作业应只生成并审核一次")
	}
	if processed, _ := h.service.processNextDeepCheckJob(t.Context()); processed {
		t.Fatal("PG无queued不应重领")
	}
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1`, created.TaskID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("重复领取产生重复检查: %d %v", count, err)
	}
	// 已推进到修订2，旧expectedRevision=1拒绝；当前修订可创建新作业。
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusConflict, "revision_conflict")
	freshResp := h.do(http.MethodPost, path, deepRequestBody(t, 2, nil))
	if freshResp.Code != http.StatusAccepted || decodeJob(t, freshResp.Body.Bytes()).Revision != 2 {
		t.Fatal("当前修订应可创建新作业")
	}
	freshID := decodeJob(t, freshResp.Body.Bytes()).ID
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		assertCode(t, h.do(http.MethodGet, path+"/"+job.ID, ""), http.StatusNotFound, "not_found")
		assertCode(t, h.do(http.MethodPost, path+"/"+freshID+"/cancel", ""), http.StatusNotFound, "not_found")
		assertCode(t, h.do(http.MethodGet, path, ""), http.StatusNotFound, "not_found")
	}
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodGet, path+"/not-a-uuid", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, path+"/"+testUUID(), ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodPost, path+"/"+job.ID+"/cancel", ""), http.StatusConflict, "job_not_cancellable")
	assertCode(t, h.do(http.MethodPost, path+"/"+freshID+"/cancel?x=1", ""), http.StatusBadRequest, "invalid_input")
}

func TestDeepCheckJobsPostgresClaimRecoveryCancelAndLease(t *testing.T) {
	h, pool := newPostgresHarness(t)
	h.service.deepReviewer = newFakeDeepReviewer(t).gateway()
	h.service.assistant = newFakeAssistant(t).client()
	created := h.create(t, "op-pg-job-recover", "真实作业恢复", generationContent, generationRV)
	path := jobPath(created.TaskID)
	createResp := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if createResp.Code != http.StatusAccepted {
		t.Fatalf("创建claim夹具失败: %d %s", createResp.Code, createResp.Body.String())
	}
	job := decodeJob(t, createResp.Body.Bytes())
	store := h.service.store.(*postgresStore)
	now := time.Now().UTC()
	tokens := []string{testUUID(), testUUID(), testUUID(), testUUID()}
	start := make(chan struct{})
	results := make(chan string, 4)
	var wg sync.WaitGroup
	for _, token := range tokens {
		token := token
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			claimed, ok, err := store.claimDeepCheckJob(context.Background(), token, deepCheckJobLease, now)
			if err != nil {
				t.Errorf("claim: %v", err)
			}
			if ok {
				results <- claimed.ID + "|" + token
			} else {
				results <- ""
			}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	winners := []string{}
	for item := range results {
		if item != "" {
			winners = append(winners, item)
		}
	}
	if len(winners) != 1 {
		t.Fatalf("SKIP LOCKED并发领取必须恰好一个: %v", winners)
	}
	parts := bytes.Split([]byte(winners[0]), []byte("|"))
	winnerToken := string(parts[1])
	claimed := decodeJob(t, h.do(http.MethodGet, path+"/"+job.ID, "").Body.Bytes())
	if claimed.Status != deepCheckJobRunning || claimed.Attempts != 1 || claimed.StartedAt == nil {
		t.Fatalf("领取后状态错误: %+v", claimed)
	}
	// 已领取(running)可请求取消；心跳返回取消标志，finish即使worker报failed也只落cancelled且绝不写check。
	cancelResp := h.do(http.MethodPost, path+"/"+job.ID+"/cancel", "")
	if cancelResp.Code != http.StatusOK || !decodeJob(t, cancelResp.Body.Bytes()).CancelRequested {
		t.Fatalf("PG running取消请求失败: %d %s", cancelResp.Code, cancelResp.Body.String())
	}
	owned, cancelRequested, err := store.heartbeatDeepCheckJob(t.Context(), job.ID, winnerToken, deepCheckJobLease, now.Add(time.Second))
	if err != nil || !owned || !cancelRequested {
		t.Fatalf("PG心跳未读到取消标志: %v %v %v", owned, cancelRequested, err)
	}
	finished, err := store.finishDeepCheckJob(t.Context(), unitA, ownerA, job.ID, winnerToken, "failed", "reviewer_failed")
	if err != nil || finished.Status != deepCheckJobCancelled || finished.CheckID != nil || finished.ErrorCode != "" {
		t.Fatalf("PG取消应权威覆盖失败终态且无check: %+v %v", finished, err)
	}
	if _, err := store.finishDeepCheckJob(t.Context(), unitA, ownerA, job.ID, winnerToken, "failed", "internal_error"); err != errDeepCheckJobClaimLost {
		t.Fatalf("旧token终态后不得再写: %v", err)
	}
	// 另一作业模拟进程硬崩溃：租约未过期不可抢；过期后重新queued并计attempt，三次达上限failed worker_interrupted，释放唯一槽位。
	second := decodeJob(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)).Body.Bytes())
	leaseNow := time.Now().UTC()
	token1 := testUUID()
	got, ok, err := store.claimDeepCheckJob(t.Context(), token1, deepCheckJobLease, leaseNow)
	if err != nil || !ok || got.ID != second.ID {
		t.Fatalf("第二作业首次领取失败: %+v %v %v", got, ok, err)
	}
	if recovered, err := store.recoverExpiredDeepCheckJobs(t.Context(), leaseNow.Add(deepCheckJobLease/2)); err != nil || recovered != 0 {
		t.Fatalf("租约未过期不得恢复: %d %v", recovered, err)
	}
	if recovered, err := store.recoverExpiredDeepCheckJobs(t.Context(), leaseNow.Add(deepCheckJobLease+time.Second)); err != nil || recovered != 1 {
		t.Fatalf("过期running应恢复一个: %d %v", recovered, err)
	}
	afterRecover := decodeJob(t, h.do(http.MethodGet, path+"/"+second.ID, "").Body.Bytes())
	if afterRecover.Status != deepCheckJobQueued || afterRecover.Attempts != 1 || afterRecover.StartedAt != nil || afterRecover.FinishedAt != nil || afterRecover.ErrorCode != "" {
		t.Fatalf("恢复后queued字段错误: %+v", afterRecover)
	}
	if _, err := store.finishDeepCheckJob(t.Context(), unitA, ownerA, second.ID, token1, "failed", "worker_interrupted"); err != errDeepCheckJobClaimLost {
		t.Fatal("恢复后旧失联token不得终态/写检查")
	}
	got, ok, err = store.claimDeepCheckJob(t.Context(), testUUID(), deepCheckJobLease, leaseNow.Add(3*time.Minute))
	if err != nil || !ok || got.Attempts != 2 || got.ID != second.ID {
		t.Fatalf("恢复后第二次领取错误: %+v", got)
	}
	if requeued, err := store.finishDeepCheckJob(t.Context(), unitA, ownerA, second.ID, got.ClaimToken, "requeue", "worker_interrupted"); err != nil || requeued.Status != deepCheckJobQueued || requeued.Attempts != 2 {
		t.Fatalf("第二次优雅退回错误: %+v %v", requeued, err)
	}
	got, ok, err = store.claimDeepCheckJob(t.Context(), testUUID(), deepCheckJobLease, leaseNow.Add(4*time.Minute))
	if err != nil || !ok || got.Attempts != 3 || got.ID != second.ID {
		t.Fatalf("恢复后第三次领取错误: %+v", got)
	}
	exhausted, err := store.finishDeepCheckJob(t.Context(), unitA, ownerA, second.ID, got.ClaimToken, "requeue", "worker_interrupted")
	if err != nil || exhausted.Status != deepCheckJobFailed || exhausted.ErrorCode != "worker_interrupted" || exhausted.Attempts != 3 {
		t.Fatalf("尝试次数上限终态错误: %+v %v", exhausted, err)
	}
	if count := retentionCount(t, pool, `SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1`, created.TaskID); count != 0 {
		t.Fatalf("取消/恢复/耗尽不得产生检查: %d", count)
	}
	if gotStatus := h.do(http.MethodGet, path+"/"+second.ID, ""); gotStatus.Code != http.StatusOK {
		t.Fatalf("终态作业应可查询: %d", gotStatus.Code)
	}
	_ = pool
}

func TestDeepCheckJobsPostgresArchiveQuotaAndGracefulWorkerStop(t *testing.T) {
	h, pool := newPostgresHarness(t)
	archive, _, _ := deepArchive(t, "pg-job-fail-form", "pg-job-fail-report", true)
	assistant := newFakeAssistant(t)
	assistant.archive = archive
	reviewer := newFakeDeepReviewer(t)
	reviewer.set(deepSuccessEvents(t, true), 0, "application/x-ndjson")
	h.service.assistant = assistant.client()
	h.service.deepReviewer = reviewer.gateway()
	created := h.create(t, "op-pg-job-fail", "真实失败边界", generationContent, generationRV)
	path := jobPath(created.TaskID)
	// 作业已排队执行前任务归档：worker失败task_archived，不写检查；归档任务不能新发起。
	arch := decodeJob(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)).Body.Bytes())
	if _, err := pool.Exec(t.Context(), `UPDATE filing_tasks SET status='archived',archived_at=clock_timestamp() WHERE id=$1`, created.TaskID); err != nil {
		t.Fatal(err)
	}
	if processed, err := h.service.processNextDeepCheckJob(t.Context()); err != nil || !processed {
		t.Fatalf("领取归档前作业失败: %v %v", processed, err)
	}
	failed := decodeJob(t, h.do(http.MethodGet, path+"/"+arch.ID, "").Body.Bytes())
	if failed.Status != deepCheckJobFailed || failed.ErrorCode != "task_archived" || failed.CheckID != nil {
		t.Fatalf("归档失败码错误: %+v", failed)
	}
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusConflict, "task_archived")
	if count := retentionCount(t, pool, `SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1`, created.TaskID); count != 0 {
		t.Fatal("归档失败不得写检查")
	}
	// 新任务：先排队，再用100条已有归档占满配额；worker权威失败quota_exceeded且不写第101条，新POST 409。
	created2 := h.create(t, "op-pg-job-quota", "真实配额", generationContent, generationRV)
	path2 := jobPath(created2.TaskID)
	quotaJob := decodeJob(t, h.do(http.MethodPost, path2, deepRequestBody(t, 1, nil)).Body.Bytes())
	zero := make([]byte, 32)
	for i := 0; i < maxDeepChecksPerTask; i++ {
		if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_deep_checks(task_id,unit_id,owner_user_id,revision,object_index,resource_version,input_digest,result_digest,status,coverage,conclusions,issues) VALUES($1,$2,$3,1,0,$4,$5,$5,'complete','{"status":"complete"}'::jsonb,'[]'::jsonb,'[]'::jsonb)`, created2.TaskID, unitA, ownerA, generationRV, zero); err != nil {
			t.Fatalf("配额夹具插入失败 %v", err)
		}
	}
	if processed, err := h.service.processNextDeepCheckJob(t.Context()); err != nil || !processed {
		t.Fatalf("领取配额作业失败: %v %v", processed, err)
	}
	qstatus := decodeJob(t, h.do(http.MethodGet, path2+"/"+quotaJob.ID, "").Body.Bytes())
	if qstatus.Status != deepCheckJobFailed || qstatus.ErrorCode != "quota_exceeded" || qstatus.CheckID != nil {
		t.Fatalf("配额失败码错误: %+v", qstatus)
	}
	if count := retentionCount(t, pool, `SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1`, created2.TaskID); count != maxDeepChecksPerTask {
		t.Fatalf("配额失败不得写第101条: %d", count)
	}
	assertQuotaResponse(t, h.do(http.MethodPost, path2, deepRequestBody(t, 1, nil)), quotaDimensionDeepChecks, maxDeepChecksPerTask)
	// RunDeepCheckJobs有界优雅停止：无待处理作业时取消ctx应在轮询周期内有界返回。
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.service.RunDeepCheckJobs(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker未随ctx取消有界停止")
	}
}
