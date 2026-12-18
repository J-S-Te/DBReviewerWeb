package filingassistant

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func jobPath(taskID string) string {
	return "/api/operator/filing-assistant/tasks/" + taskID + "/deep-check-jobs"
}
func decodeJob(t *testing.T, body []byte) deepCheckJob {
	t.Helper()
	var job deepCheckJob
	if err := json.Unmarshal(body, &job); err != nil {
		t.Fatal(err)
	}
	return job
}
func processOneMemoryJob(t *testing.T, h *testHarness) bool {
	t.Helper()
	processed, err := h.service.processNextDeepCheckJob(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return processed
}

func TestDeepCheckJobsMemorySuccessDuplicateListAndFixedRevision(t *testing.T) {
	h, assistant, reviewer, _, _ := newDeepHarness(t, true)
	created := h.create(t, "op-job-memory-create", "异步作业", generationContent, generationRV)
	path := jobPath(created.TaskID)
	response := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if response.Code != http.StatusAccepted {
		t.Fatalf("创建应202: %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("X-Filing-Job-Created") != "true" {
		t.Fatal("首个创建应标记created")
	}
	job := decodeJob(t, response.Body.Bytes())
	if job.Status != deepCheckJobQueued || job.Revision != 1 || job.ObjectIndex != 0 || job.ResourceVersion != generationRV || job.CheckID != nil || job.Attempts != 0 || job.CreatedAt.IsZero() {
		t.Fatalf("创建返回字段错误: %+v", job)
	}
	dup := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if dup.Code != http.StatusAccepted || dup.Header().Get("X-Filing-Job-Created") != "false" {
		t.Fatal("重复提交应返回已有活跃作业202")
	}
	if got := decodeJob(t, dup.Body.Bytes()); got.ID != job.ID {
		t.Fatal("重复提交产生了第二个活跃作业")
	}
	before := h.getTask(t, created.TaskID)
	if !processOneMemoryJob(t, h) {
		t.Fatal("应领取一个queued作业")
	}
	after := h.getTask(t, created.TaskID)
	if after.CurrentRevision != before.CurrentRevision || after.ContentDigest != before.ContentDigest || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("作业执行不得修改任务/修订")
	}
	got := h.do(http.MethodGet, path+"/"+job.ID, "")
	if got.Code != http.StatusOK {
		t.Fatalf("查询作业失败: %d %s", got.Code, got.Body.String())
	}
	done := decodeJob(t, got.Body.Bytes())
	if done.Status != deepCheckJobSucceeded || done.CheckID == nil || done.Attempts != 1 || done.StartedAt == nil || done.FinishedAt == nil || done.ErrorCode != "" || done.CancelRequested {
		t.Fatalf("作业成功状态错误: %+v", done)
	}
	checkResp := h.do(http.MethodGet, deepCheckPath(created.TaskID)+"/"+*done.CheckID, "")
	if checkResp.Code != http.StatusOK {
		t.Fatalf("job checkId详情不可用: %d %s", checkResp.Code, checkResp.Body.String())
	}
	var view deepCheckView
	_ = json.Unmarshal(checkResp.Body.Bytes(), &view)
	if view.Status != deepCheckComplete || view.Revision != 1 || view.TaskID != created.TaskID {
		t.Fatalf("归档检查不完整: %+v", view)
	}
	if reviewer.count() != 1 || len(assistant.recorded(http.MethodPost, "/v1/documents/export")) != 1 {
		t.Fatal("一次作业只应生成一次双件并审核一次")
	}
	if processOneMemoryJob(t, h) {
		t.Fatal("无queued时不应重复领取")
	}
	again := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if again.Code != http.StatusAccepted || again.Header().Get("X-Filing-Job-Created") != "true" || decodeJob(t, again.Body.Bytes()).ID == job.ID {
		t.Fatal("终态后重试应创建新作业")
	}
	newJob := decodeJob(t, again.Body.Bytes())
	list := h.do(http.MethodGet, path+"?limit=1", "")
	if list.Code != http.StatusOK {
		t.Fatalf("列表失败: %d", list.Code)
	}
	var page deepCheckJobPage
	_ = json.Unmarshal(list.Body.Bytes(), &page)
	if len(page.Items) != 1 || page.NextCursor == "" {
		t.Fatal("列表分页/nextCursor错误")
	}
	nextResp := h.do(http.MethodGet, path+"?limit=1&cursor="+page.NextCursor, "")
	var page2 deepCheckJobPage
	_ = json.Unmarshal(nextResp.Body.Bytes(), &page2)
	if len(page2.Items) != 1 || page2.Items[0].ID != job.ID {
		t.Fatal("列表第二页未按稳定顺序返回旧作业")
	}
	// 固定旧修订：作业排队后任务推进到修订2，worker仍按revision1/resourceVersion生成，不拿最新草稿替代。
	saved := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/save", saveBody(t, "op-job-memory-advance", 1, contentC, "manual", "作业期间推进", generationRV))
	if saved.Code != http.StatusOK {
		t.Fatalf("推进修订失败: %d %s", saved.Code, saved.Body.String())
	}
	if !processOneMemoryJob(t, h) {
		t.Fatal("应执行固定旧修订作业")
	}
	fixed := decodeJob(t, h.do(http.MethodGet, path+"/"+newJob.ID, "").Body.Bytes())
	if fixed.Status != deepCheckJobSucceeded || fixed.CheckID == nil || fixed.Revision != 1 || fixed.ResourceVersion != generationRV {
		t.Fatalf("旧修订作业状态错误: %+v", fixed)
	}
	fv := struct {
		Revision int64 `json:"revision"`
	}{}
	_ = json.Unmarshal(h.do(http.MethodGet, deepCheckPath(created.TaskID)+"/"+*fixed.CheckID, "").Body.Bytes(), &fv)
	if fv.Revision != 1 {
		t.Fatal("作业结果未固定旧修订")
	}
	if h.getTask(t, created.TaskID).CurrentRevision != 2 {
		t.Fatal("作业不应回退/修改当前修订")
	}
	_ = stringsMarker
}

func TestDeepCheckJobsMemoryCancelRunningFailedArchivedQuota(t *testing.T) {
	h, _, reviewer, _, _ := newDeepHarness(t, true)
	created := h.create(t, "op-job-memory-other", "异步取消", generationContent, generationRV)
	path := jobPath(created.TaskID)
	// queued立即取消，不调用审核/不写检查。
	q := decodeJob(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)).Body.Bytes())
	cancel := h.do(http.MethodPost, path+"/"+q.ID+"/cancel", "")
	if cancel.Code != http.StatusOK || decodeJob(t, cancel.Body.Bytes()).Status != deepCheckJobCancelled {
		t.Fatalf("queued取消失败: %d %s", cancel.Code, cancel.Body.String())
	}
	if processOneMemoryJob(t, h) {
		t.Fatal("已取消作业不应被领取")
	}
	assertCode(t, h.do(http.MethodPost, path+"/"+q.ID+"/cancel", ""), http.StatusConflict, "job_not_cancellable")
	// running取消传播到审核HTTP context，终态cancelled且绝不写检查。
	r := decodeJob(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)).Body.Bytes())
	reviewer.mu.Lock()
	reviewer.delay = 4 * time.Second
	reviewer.mu.Unlock()
	doneCh := make(chan error, 1)
	go func() { _, err := h.service.processNextDeepCheckJob(context.Background()); doneCh <- err }()
	deadline := time.Now().Add(2 * time.Second)
	for reviewer.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if reviewer.count() == 0 {
		t.Fatal("worker未进入审核")
	}
	cr := h.do(http.MethodPost, path+"/"+r.ID+"/cancel", "")
	if cr.Code != http.StatusOK {
		t.Fatalf("running取消请求失败: %d %s", cr.Code, cr.Body.String())
	}
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消未传播，worker未及时退出审核")
	}
	cancelled := decodeJob(t, h.do(http.MethodGet, path+"/"+r.ID, "").Body.Bytes())
	if cancelled.Status != deepCheckJobCancelled || cancelled.CheckID != nil || cancelled.FinishedAt == nil || cancelled.ErrorCode != "" {
		t.Fatalf("running取消终态错误: %+v", cancelled)
	}
	if len(h.store.deepChecks) != 0 {
		t.Fatal("取消作业写入了检查")
	}
	reviewer.mu.Lock()
	reviewer.delay = 0
	reviewer.mu.Unlock()
	reviewer.set(deepFailureResponse(), 500, "application/json")
	// running期间归档：worker失败task_archived，不写检查。
	archivedJob := decodeJob(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)).Body.Bytes())
	archiveMemoryTask(h.store.tasks[created.TaskID], time.Date(2026, 12, 19, 1, 0, 0, 0, time.UTC))
	if !processOneMemoryJob(t, h) {
		t.Fatal("应领取归档前已创建作业")
	}
	archived := decodeJob(t, h.do(http.MethodGet, path+"/"+archivedJob.ID, "").Body.Bytes())
	if archived.Status != deepCheckJobFailed || archived.ErrorCode != "task_archived" || archived.CheckID != nil {
		t.Fatalf("归档失败状态错误: %+v", archived)
	}
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusConflict, "task_archived")

	// 新活跃任务：审核失败仅存安全错误码。
	h2, _, reviewer2, _, _ := newDeepHarness(t, true)
	created2 := h2.create(t, "op-job-memory-fail", "异步失败", generationContent, generationRV)
	p2 := jobPath(created2.TaskID)
	reviewer2.set(deepFailureResponse(), 503, "application/json")
	failedJob := decodeJob(t, h2.do(http.MethodPost, p2, deepRequestBody(t, 1, nil)).Body.Bytes())
	if !processOneMemoryJob(t, h2) {
		t.Fatal("应领取失败测试作业")
	}
	failed := decodeJob(t, h2.do(http.MethodGet, p2+"/"+failedJob.ID, "").Body.Bytes())
	if failed.Status != deepCheckJobFailed || failed.ErrorCode != "reviewer_unavailable" || failed.CheckID != nil || len(h2.store.deepChecks) != 0 {
		t.Fatalf("失败状态/错误码错误: %+v", failed)
	}
	// 创建后配额被其他成功检查占满：worker权威归档返回quota_exceeded并失败，不写第101条；新POST直接409。
	h3, _, _, _, _ := newDeepHarness(t, true)
	created3 := h3.create(t, "op-job-memory-quota", "异步配额", generationContent, generationRV)
	p3 := jobPath(created3.TaskID)
	quotaJob := decodeJob(t, h3.do(http.MethodPost, p3, deepRequestBody(t, 1, nil)).Body.Bytes())
	h3.store.mu.Lock()
	for i := 0; i < maxDeepChecksPerTask; i++ {
		h3.store.deepChecks[testUUID()] = memoryDeepCheck{unitID: unitA, ownerID: ownerA, record: storedDeepCheck{TaskID: created3.TaskID}}
	}
	h3.store.mu.Unlock()
	if !processOneMemoryJob(t, h3) {
		t.Fatal("应领取配额测试作业")
	}
	qstatus := decodeJob(t, h3.do(http.MethodGet, p3+"/"+quotaJob.ID, "").Body.Bytes())
	if qstatus.Status != deepCheckJobFailed || qstatus.ErrorCode != "quota_exceeded" || qstatus.CheckID != nil || len(h3.store.deepChecks) != maxDeepChecksPerTask {
		t.Fatalf("配额失败状态错误: %+v count=%d", qstatus, len(h3.store.deepChecks))
	}
	assertQuotaResponse(t, h3.do(http.MethodPost, p3, deepRequestBody(t, 1, nil)), quotaDimensionDeepChecks, maxDeepChecksPerTask)
}

func deepFailureResponse() []byte {
	return []byte(`{"error":"UPSTREAM_SENSITIVE_PROMPT_AND_MODEL_TEXT"}`)
}

var stringsMarker = 0
