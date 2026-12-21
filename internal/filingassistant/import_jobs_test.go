package filingassistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func importJobPath(tid string) string {
	return "/api/operator/filing-assistant/tasks/" + tid + "/import-jobs"
}
func uploadImportJob(t *testing.T, h *testHarness, tid, req, name string, orig []byte) *httptestResponse {
	body, ct := importMultipartRequest(t, req, name, orig)
	r := h.doMultipart(importJobPath(tid), body, ct)
	return &httptestResponse{code: r.Code, body: append([]byte(nil), r.Body.Bytes()...), created: r.Header().Get("X-Filing-Job-Created")}
}
func decodeImportJobResp(t *testing.T, b []byte) importJob {
	t.Helper()
	var j importJob
	if err := json.Unmarshal(b, &j); err != nil {
		t.Fatalf("decode job: %v %s", err, b)
	}
	return j
}
func processOneImportJob(t *testing.T, h *testHarness) bool {
	t.Helper()
	ok, err := h.service.processNextImportJob(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestImportJobsMemorySuccessDuplicateFixedRevision(t *testing.T) {
	h, reviewer, assistant, original := newImportHarness(t)
	created := h.create(t, "op-ijob-success", "导入作业", importTaskContent, generationRV)
	r := uploadImportJob(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "job.docx", original)
	if r.code != http.StatusAccepted || r.created != "true" {
		t.Fatalf("create job: %d %s", r.code, r.body)
	}
	job := decodeImportJobResp(t, r.body)
	if job.Status != importJobQueued || job.FileName != "job.docx" || job.FileDigest != digestBytes(original) || job.ImportID != nil || job.Attempts != 0 || strings.Contains(string(r.body), "PK\u0003") || strings.Contains(string(r.body), "proposal") {
		t.Fatalf("bad queued job %+v %s", job, r.body)
	}
	if reviewer.count() != 0 || len(assistant.recorded(http.MethodPost, "/v1/documents/extraction-proposals")) != 0 {
		t.Fatal("创建job不得调用审核/助手")
	}
	dup := uploadImportJob(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "other-name.docx", original)
	if dup.code != http.StatusAccepted || dup.created != "false" || decodeImportJobResp(t, dup.body).ID != job.ID || reviewer.count() != 0 {
		t.Fatal("重复活跃精确摘要应复用原job不调用外部")
	}
	if !processOneImportJob(t, h) {
		t.Fatal("should claim")
	}
	done := decodeImportJobResp(t, h.do(http.MethodGet, importJobPath(created.TaskID)+"/"+job.ID, "").Body.Bytes())
	if done.Status != importJobSucceeded || done.ImportID == nil || done.Attempts != 1 || done.StartedAt == nil || done.FinishedAt == nil || done.ErrorCode != "" {
		t.Fatalf("done %+v", done)
	}
	got := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/imports/"+*done.ImportID, "")
	if got.Code != http.StatusOK {
		t.Fatalf("importId详情不可用 %d %s", got.Code, got.Body.String())
	}
	var iv importView
	_ = json.Unmarshal(got.Body.Bytes(), &iv)
	if iv.Revision != 1 || iv.MaterialKind != "filing_form" || iv.FileDigest != digestBytes(original) || iv.FileName != "job.docx" || len(iv.Proposal) == 0 {
		t.Fatalf("import detail %+v", iv)
	}
	if reviewer.count() != 1 || len(assistant.recorded(http.MethodPost, "/v1/documents/extraction-proposals")) != 1 || len(h.store.imports) != 1 {
		t.Fatal("expected exactly one extraction/map/import")
	}
	if processOneImportJob(t, h) {
		t.Fatal("no duplicate claim")
	}
	if h.store.importJobs[job.ID].job.Original != nil {
		t.Fatal("success must clear staging original")
	}
	list := h.do(http.MethodGet, importJobPath(created.TaskID)+"?limit=1", "")
	var page importJobPage
	_ = json.Unmarshal(list.Body.Bytes(), &page)
	if list.Code != http.StatusOK || len(page.Items) != 1 {
		t.Fatal("list jobs")
	}
	// fixed old revision
	orig2 := testDOCX(t, "old-revision-job")
	task2 := h.create(t, "op-ijob-fixed", "固定旧修订", importTaskContent, generationRV)
	j2 := decodeImportJobResp(t, uploadImportJob(t, h, task2.TaskID, importRequestJSON(1, "filing_form", nil), "old.docx", orig2).body)
	if saved := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+task2.TaskID+"/save", saveBody(t, "op-ijob-fixed-save", 1, contentC, "manual", "推进", generationRV)); saved.Code != http.StatusOK {
		t.Fatalf("advance %d %s", saved.Code, saved.Body.String())
	}
	if !processOneImportJob(t, h) {
		t.Fatal("fixed job not claimed")
	}
	fixed := decodeImportJobResp(t, h.do(http.MethodGet, importJobPath(task2.TaskID)+"/"+j2.ID, "").Body.Bytes())
	if fixed.Status != importJobSucceeded || fixed.ImportID == nil || fixed.Revision != 1 {
		t.Fatalf("fixed old revision failed %+v", fixed)
	}
	imp := h.store.imports[*fixed.ImportID]
	if imp.record.Revision != 1 || h.getTask(t, task2.TaskID).CurrentRevision != 2 {
		t.Fatal("old rev import/rebind incorrect")
	}
}

func TestImportJobsMemoryCancelQueuedRunningFailureArchiveQuota(t *testing.T) {
	h, reviewer, _, original := newImportHarness(t)
	created := h.create(t, "op-ijob-cancel", "取消", importTaskContent, generationRV)
	path := importJobPath(created.TaskID)
	q := decodeImportJobResp(t, uploadImportJob(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "q.docx", original).body)
	cr := h.do(http.MethodPost, path+"/"+q.ID+"/cancel", "")
	if cr.Code != http.StatusOK || decodeImportJobResp(t, cr.Body.Bytes()).Status != importJobCancelled {
		t.Fatalf("queued cancel %d %s", cr.Code, cr.Body.String())
	}
	if processOneImportJob(t, h) || reviewer.count() != 0 {
		t.Fatal("queued cancelled must not claim")
	}
	assertCode(t, h.do(http.MethodPost, path+"/"+q.ID+"/cancel", ""), http.StatusConflict, "job_not_cancellable")
	if h.store.importJobs[q.ID].job.Original != nil {
		t.Fatal("cancel must release original")
	}
	// running cancel cooperative
	origR := testDOCX(t, "running-cancel-job")
	rjob := decodeImportJobResp(t, uploadImportJob(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "r.docx", origR).body)
	reviewer.mu.Lock()
	reviewer.delay = 4 * time.Second
	reviewer.mu.Unlock()
	done := make(chan error, 1)
	go func() { _, e := h.service.processNextImportJob(context.Background()); done <- e }()
	deadline := time.Now().Add(2 * time.Second)
	for reviewer.count() < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if reviewer.count() < 1 {
		t.Fatal("worker not in reviewer")
	}
	cr = h.do(http.MethodPost, path+"/"+rjob.ID+"/cancel", "")
	if cr.Code != http.StatusOK {
		t.Fatalf("running cancel %d %s", cr.Code, cr.Body.String())
	}
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel not propagated")
	}
	canceled := decodeImportJobResp(t, h.do(http.MethodGet, path+"/"+rjob.ID, "").Body.Bytes())
	if canceled.Status != importJobCancelled || canceled.ImportID != nil || canceled.ErrorCode != "" || len(h.store.imports) != 0 {
		t.Fatalf("running cancel bad %+v imports%d", canceled, len(h.store.imports))
	}
	reviewer.mu.Lock()
	reviewer.delay = 0
	reviewer.mu.Unlock()
	// failure safe code
	reviewer.mu.Lock()
	reviewer.status = 500
	reviewer.mu.Unlock()
	origF := testDOCX(t, "fail-job")
	fj := decodeImportJobResp(t, uploadImportJob(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "f.docx", origF).body)
	if !processOneImportJob(t, h) {
		t.Fatal("fail job not claimed")
	}
	failed := decodeImportJobResp(t, h.do(http.MethodGet, path+"/"+fj.ID, "").Body.Bytes())
	if failed.Status != importJobFailed || failed.ErrorCode != "extraction_failed" || failed.ImportID != nil || strings.Contains(h.do(http.MethodGet, path+"/"+fj.ID, "").Body.String(), "模拟审核") {
		t.Fatalf("safe failure %+v", failed)
	}
	reviewer.mu.Lock()
	reviewer.status = 0
	reviewer.mu.Unlock()
	// archive during running -> task_archived no import/new job rejected
	origA := testDOCX(t, "archive-job")
	aj := decodeImportJobResp(t, uploadImportJob(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "a.docx", origA).body)
	archiveMemoryTask(h.store.tasks[created.TaskID], time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC))
	if !processOneImportJob(t, h) {
		t.Fatal("archive job not claimed")
	}
	af := decodeImportJobResp(t, h.do(http.MethodGet, path+"/"+aj.ID, "").Body.Bytes())
	if af.Status != importJobFailed || af.ErrorCode != "task_archived" || len(h.store.imports) != 0 {
		t.Fatalf("archive failure %+v", af)
	}
	if rr := uploadImportJob(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "new.docx", testDOCX(t, "new-after-archive")); rr.code != http.StatusConflict || !strings.Contains(string(rr.body), "task_archived") {
		t.Fatalf("archived new job %d %s", rr.code, rr.body)
	}
	// quota reservations: 30 active unique jobs occupy all import slots, 31st rejected; cancel frees
	h2, _, _, _ := newImportHarness(t)
	tk := h2.create(t, "op-ijob-quota", "配额", importTaskContent, generationRV)
	for i := 0; i < 30; i++ {
		doc := testDOCX(t, "quota-job-"+string(rune('A'+i)))
		rr := uploadImportJob(t, h2, tk.TaskID, importRequestJSON(1, "filing_form", nil), "q"+string(rune('A'+i))+".docx", doc)
		if rr.code != http.StatusAccepted {
			t.Fatalf("reserve job %d %d %s", i, rr.code, rr.body)
		}
	}
	over := uploadImportJob(t, h2, tk.TaskID, importRequestJSON(1, "filing_form", nil), "over.docx", testDOCX(t, "quota-over"))
	if over.code != http.StatusConflict || !strings.Contains(string(over.body), "imports") || !strings.Contains(string(over.body), "quota_exceeded") {
		t.Fatalf("31st reservation %d %s", over.code, over.body)
	}
	var firstID string
	for id := range h2.store.importJobs {
		firstID = id
		break
	}
	if cr := h2.do(http.MethodPost, importJobPath(tk.TaskID)+"/"+firstID+"/cancel", ""); cr.Code != http.StatusOK {
		t.Fatal("cancel reservation")
	}
	if again := uploadImportJob(t, h2, tk.TaskID, importRequestJSON(1, "filing_form", nil), "freed.docx", testDOCX(t, "quota-freed")); again.code != http.StatusAccepted {
		t.Fatalf("cancelled reservation not freed %d %s", again.code, again.body)
	}
}
