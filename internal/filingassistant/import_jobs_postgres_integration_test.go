package filingassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func newPGImportJobHarness(t *testing.T, encrypted bool) (*testHarness, *pgxpool.Pool, *fakeReviewer, *fakeAssistant, []byte) {
	t.Helper()
	h, pool := newPostgresHarness(t)
	if encrypted {
		enableFilingEncryption(h, newFilingTestProtector(t))
	}
	reviewer := newFakeReviewer(t)
	assistant := newFakeAssistant(t)
	assistant.rawProposal = importTestProposals(t, generationRV)
	h.service.reviewer = reviewer.client()
	h.service.assistant = assistant.client()
	return h, pool, reviewer, assistant, testDOCX(t, "pg-import-job-original")
}
func TestImportJobsPostgresSuccessFixedRevisionEncryptedStagingAndOriginal(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		name := "plain"
		if encrypted {
			name = "encrypted"
		}
		t.Run(name, func(t *testing.T) {
			h, pool, reviewer, assistant, original := newPGImportJobHarness(t, encrypted)
			created := h.create(t, "op-pg-ijob-"+name, "PG导入作业", importTaskContent, generationRV)
			path := importJobPath(created.TaskID)
			body, ct := importMultipartRequest(t, importRequestJSON(1, "filing_form", nil), "正式材料.docx", original)
			resp := h.doMultipart(path, body, ct)
			if resp.Code != http.StatusAccepted || resp.Header().Get("X-Filing-Job-Created") != "true" {
				t.Fatalf("create %d %s", resp.Code, resp.Body.String())
			}
			job := decodeImportJobResp(t, resp.Body.Bytes())
			if job.Status != importJobQueued || job.FileDigest != digestBytes(original) || job.FileName != "正式材料.docx" || job.ImportID != nil {
				t.Fatalf("job %+v", job)
			}
			if strings.Contains(resp.Body.String(), "PK\u0003") {
				t.Fatal("job response leaked original")
			}
			body2, ct2 := importMultipartRequest(t, importRequestJSON(1, "filing_form", nil), "别名.docx", original)
			dup := h.doMultipart(path, body2, ct2)
			if dup.Code != http.StatusAccepted || dup.Header().Get("X-Filing-Job-Created") != "false" || decodeImportJobResp(t, dup.Body.Bytes()).ID != job.ID {
				t.Fatal("duplicate active not reused")
			}
			if reviewer.count() != 0 || len(assistant.recorded(http.MethodPost, "/v1/documents/extraction-proposals")) != 0 {
				t.Fatal("create invoked external")
			}
			var orgPlain, orgCipher []byte
			var mode string
			if e := pool.QueryRow(t.Context(), `SELECT original_bytes,original_bytes_ciphertext,encryption FROM filing_task_import_jobs WHERE id=$1`, job.ID).Scan(&orgPlain, &orgCipher, &mode); e != nil {
				t.Fatal(e)
			}
			if encrypted {
				if len(orgPlain) != 0 || len(orgCipher) == 0 || mode != encryptionModeEncrypted || bytes.Contains(orgCipher, []byte("word/document.xml")) {
					t.Fatal("encrypted staging plaintext leaked")
				}
			} else if !bytes.Equal(orgPlain, original) || len(orgCipher) != 0 || mode != encryptionModePlaintext {
				t.Fatal("plaintext staging differs")
			}
			if saved := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/save", saveBody(t, "op-pg-ijob-save-"+name, 1, contentC, "manual", "推进", generationRV)); saved.Code != http.StatusOK {
				t.Fatalf("advance %d %s", saved.Code, saved.Body.String())
			}
			if ok, e := h.service.processNextImportJob(t.Context()); e != nil || !ok {
				t.Fatalf("worker %v %v", ok, e)
			}
			done := decodeImportJobResp(t, h.do(http.MethodGet, path+"/"+job.ID, "").Body.Bytes())
			if done.Status != importJobSucceeded || done.ImportID == nil || done.Revision != 1 || done.Attempts != 1 || done.ErrorCode != "" {
				t.Fatalf("done %+v", done)
			}
			if got := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/imports/"+*done.ImportID, ""); got.Code != http.StatusOK {
				t.Fatalf("detail %d %s", got.Code, got.Body.String())
			}
			var iv importView
			_ = json.Unmarshal(h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/imports/"+*done.ImportID, "").Body.Bytes(), &iv)
			if iv.Revision != 1 || iv.FileName != "正式材料.docx" || iv.FileDigest != digestBytes(original) || len(iv.Proposal) == 0 {
				t.Fatalf("view %+v", iv)
			}
			if encrypted {
				origResp := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/imports/"+*done.ImportID+"/original", "")
				if origResp.Code != http.StatusOK || !bytes.Equal(origResp.Body.Bytes(), original) {
					t.Fatalf("encrypted original download %d len%d", origResp.Code, origResp.Body.Len())
				}
			}
			if reviewer.count() != 1 || len(assistant.recorded(http.MethodPost, "/v1/documents/extraction-proposals")) != 1 {
				t.Fatal("external call counts")
			}
			var clearedSize int
			var ob, oc []byte
			var importID string
			if e := pool.QueryRow(t.Context(), `SELECT original_plaintext_size,original_bytes,original_bytes_ciphertext,import_id::text FROM filing_task_import_jobs WHERE id=$1`, job.ID).Scan(&clearedSize, &ob, &oc, &importID); e != nil || clearedSize != 0 || len(ob) != 0 || len(oc) != 0 || importID != *done.ImportID {
				t.Fatalf("staging not cleared %d %d %d %s %v", clearedSize, len(ob), len(oc), importID, e)
			}
			if h.getTask(t, created.TaskID).CurrentRevision != 2 {
				t.Fatal("job changed task revision")
			}
			if count := retentionCount(t, pool, `SELECT count(*) FROM filing_task_imports WHERE task_id=$1`, created.TaskID); count != 1 {
				t.Fatalf("import count %d", count)
			}
			if ok, _ := h.service.processNextImportJob(t.Context()); ok {
				t.Fatal("duplicate claim")
			}
		})
	}
}

// advance task to revision2 before worker: job remains rev1 and archives old revision
func TestImportJobsPostgresClaimConcurrencyRecoveryCancelAndCrossOwnership(t *testing.T) {
	h, pool, _, _, original := newPGImportJobHarness(t, false)
	created := h.create(t, "op-pg-ijob-claim", "PG领取", importTaskContent, generationRV)
	path := importJobPath(created.TaskID)
	body, ct := importMultipartRequest(t, importRequestJSON(1, "filing_form", nil), "claim.docx", original)
	resp := h.doMultipart(path, body, ct)
	if resp.Code != http.StatusAccepted {
		t.Fatalf("create %d %s", resp.Code, resp.Body.String())
	}
	job := decodeImportJobResp(t, resp.Body.Bytes())
	store := h.service.store.(*postgresStore)
	now := time.Now().UTC()
	tokens := []string{testUUID(), testUUID(), testUUID()}
	start := make(chan struct{})
	results := make(chan string, 3)
	var wg sync.WaitGroup
	for _, tok := range tokens {
		tok := tok
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			claimed, ok, e := store.claimImportJob(context.Background(), tok, importJobLease, now)
			if e != nil {
				t.Errorf("claim %v", e)
			}
			if ok {
				results <- claimed.ID + "|" + tok
			} else {
				results <- ""
			}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	winners := []string{}
	for w := range results {
		if w != "" {
			winners = append(winners, w)
		}
	}
	if len(winners) != 1 {
		t.Fatalf("exactly one claim expected: %v", winners)
	}
	tok := strings.Split(winners[0], "|")[1]
	running := decodeImportJobResp(t, h.do(http.MethodGet, path+"/"+job.ID, "").Body.Bytes())
	if running.Status != importJobRunning || running.Attempts != 1 {
		t.Fatalf("running %+v", running)
	}
	if cr := h.do(http.MethodPost, path+"/"+job.ID+"/cancel", ""); cr.Code != http.StatusOK || !decodeImportJobResp(t, cr.Body.Bytes()).CancelRequested {
		t.Fatal("cancel running")
	}
	owned, cancelReq, e := store.heartbeatImportJob(t.Context(), job.ID, tok, importJobLease, now.Add(time.Second))
	if e != nil || !owned || !cancelReq {
		t.Fatal("heartbeat cancel flag")
	}
	finished, e := store.finishImportJob(t.Context(), unitA, ownerA, job.ID, tok, "failed", "extraction_failed")
	if e != nil || finished.Status != importJobCancelled || finished.ImportID != nil {
		t.Fatalf("cancel authoritative %+v %v", finished, e)
	}
	var size int
	var ob, oc []byte
	_ = pool.QueryRow(t.Context(), `SELECT original_plaintext_size,original_bytes,original_bytes_ciphertext FROM filing_task_import_jobs WHERE id=$1`, job.ID).Scan(&size, &ob, &oc)
	if size != 0 || len(ob) != 0 || len(oc) != 0 {
		t.Fatal("cancel did not clear original")
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_task_imports WHERE task_id=$1`, created.TaskID) != 0 {
		t.Fatal("cancel wrote import")
	}
	body, ct = importMultipartRequest(t, importRequestJSON(1, "filing_form", nil), "recover.docx", testDOCX(t, "recover-pg-job"))
	r := h.doMultipart(path, body, ct)
	if r.Code != http.StatusAccepted {
		t.Fatalf("second job %d %s", r.Code, r.Body.String())
	}
	second := decodeImportJobResp(t, r.Body.Bytes())
	lease := time.Now().UTC()
	got, ok, e := store.claimImportJob(t.Context(), testUUID(), importJobLease, lease)
	if e != nil || !ok || got.ID != second.ID {
		t.Fatalf("claim second %+v %v %v", got, ok, e)
	}
	if n, e := store.recoverExpiredImportJobs(t.Context(), lease.Add(importJobLease+time.Second)); e != nil || n != 1 {
		t.Fatalf("recover %d %v", n, e)
	}
	after := decodeImportJobResp(t, h.do(http.MethodGet, path+"/"+second.ID, "").Body.Bytes())
	if after.Status != importJobQueued || after.Attempts != 1 || after.StartedAt != nil || after.FinishedAt != nil || after.ErrorCode != "" {
		t.Fatalf("recover state %+v", after)
	}
	if n, e := store.recoverExpiredImportJobs(t.Context(), lease.Add(10*time.Minute)); e != nil || n != 0 {
		t.Fatal("recovered running should not expire again")
	}
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		assertCode(t, h.do(http.MethodGet, path+"/"+second.ID, ""), http.StatusNotFound, "not_found")
		assertCode(t, h.do(http.MethodPost, path+"/"+second.ID+"/cancel", ""), http.StatusNotFound, "not_found")
		assertCode(t, h.do(http.MethodGet, path, ""), http.StatusNotFound, "not_found")
	}
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodGet, path+"/not-a-uuid", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, path+"/"+testUUID(), ""), http.StatusNotFound, "not_found")
	ctx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	go func() { h.service.RunImportJobs(ctx); close(doneCh) }()
	cancel()
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("worker not stopped")
	}
	// recovery lease expiry + attempts max + cross ownership
	// graceful worker stop bounded
}
