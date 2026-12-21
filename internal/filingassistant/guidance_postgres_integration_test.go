package filingassistant

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

func TestGuidanceTurnReadsEncryptedCommittedTaskWithoutAnyWrite(t *testing.T) {
	h, pool := newPostgresHarness(t)
	protector := newFilingTestProtector(t)
	enableFilingEncryption(h, protector)
	fake := newFakeAssistant(t)
	fake.guides = guidanceTestGuides()
	h.service.assistant = fake.client()
	created := h.create(t, "op-guidance-pg-create", "加密访谈计划", generationContent, generationRV)
	baseTask := "/api/operator/filing-assistant/tasks/" + created.TaskID
	content := guidanceFixtureContent(t, created.TaskID)
	raw, _, err := normalizeUpdatedContent(content)
	if err != nil {
		t.Fatal(err)
	}
	// 通过正常保存产生加密修订2，草稿只是当前对象values内的未确认元数据。
	saved := h.do(http.MethodPost, baseTask+"/save", saveBody(t, "op-guidance-pg-draft", 1, string(raw), "manual", "准备访谈草稿", generationRV))
	if saved.Code != http.StatusOK {
		t.Fatalf("准备加密访谈任务失败: %d %s", saved.Code, saved.Body.String())
	}
	before := h.getTask(t, created.TaskID)
	if before.CurrentRevision != 2 || before.ResourceVersion != generationRV {
		t.Fatalf("保存后任务快照不符: %+v", before)
	}
	var updatedBefore string
	var cipherBefore []byte
	if err := pool.QueryRow(t.Context(), `SELECT updated_at::text, (SELECT content_ciphertext FROM filing_task_revisions WHERE task_id=$1 AND revision=2) FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&updatedBefore, &cipherBefore); err != nil {
		t.Fatal(err)
	}
	counts := func() (int, int, int) {
		t.Helper()
		var revs, reqs, audits int
		if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM filing_task_revisions WHERE task_id=$1),(SELECT count(*) FROM filing_task_requests WHERE task_id=$1),(SELECT count(*) FROM filing_task_audit WHERE task_id=$1)`, created.TaskID).Scan(&revs, &reqs, &audits); err != nil {
			t.Fatal(err)
		}
		return revs, reqs, audits
	}
	revs, reqs, audits := counts()
	if revs != 2 || reqs != 2 || audits != 2 || len(cipherBefore) == 0 {
		t.Fatalf("准备夹具计数/加密错误: %d/%d/%d cipher=%d", revs, reqs, audits, len(cipherBefore))
	}
	fake.guidanceResponse = ptrGuidanceResponse(validGuidancePlan(0))
	response := h.do(http.MethodPost, guidancePath(created.TaskID), `{"expectedRevision":2}`)
	if response.Code != http.StatusOK {
		t.Fatalf("加密任务只读引导失败: %d %s", response.Code, response.Body.String())
	}
	var view guidanceTurnView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.TaskID != created.TaskID || view.Revision != 2 || view.ObjectIndex != 0 || view.ResourceVersion != generationRV || !reflect.DeepEqual(view.Questions, validGuidancePlan(0).Questions) {
		t.Fatalf("加密任务计划身份/内容不符: %+v", view)
	}
	_, request := lastGuidanceRequest(t, fake)
	if request.Values["form_t2_04_business_description"] != "正式业务描述内容用于测试" || request.Answers["form_t2_04_business_description"] != "未确认草稿：用于访谈的业务描述" {
		t.Fatalf("真实解密后正式值/草稿提取不符: %+v", request)
	}
	if len(request.Deferred) != 1 || request.Deferred[0] != "form_t3_03_level" || len(request.Answered) != 2 {
		t.Fatalf("真实解密草稿的deferred/answered不符: %+v", request)
	}
	if revsNow, reqsNow, auditsNow := counts(); revsNow != revs || reqsNow != reqs || auditsNow != audits {
		t.Fatalf("只读引导不得写库: %d/%d/%d -> %d/%d/%d", revs, reqs, audits, revsNow, reqsNow, auditsNow)
	}
	var updatedAfter string
	var cipherAfter []byte
	if err := pool.QueryRow(t.Context(), `SELECT updated_at::text, (SELECT content_ciphertext FROM filing_task_revisions WHERE task_id=$1 AND revision=2) FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&updatedAfter, &cipherAfter); err != nil {
		t.Fatal(err)
	}
	if updatedAfter != updatedBefore || !bytes.Equal(cipherAfter, cipherBefore) {
		t.Fatal("引导计划不得更新任务updated_at或重加密/改写修订")
	}
	after := h.getTask(t, created.TaskID)
	if after.CurrentRevision != before.CurrentRevision || !reflect.DeepEqual(after.Content, before.Content) || after.ContentDigest != before.ContentDigest {
		t.Fatal("加密任务内容/摘要/修订被只读引导改变")
	}
}
