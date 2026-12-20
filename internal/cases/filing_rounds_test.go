package cases

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPublishedFilingRequirements 用途 验证正式退回允许公开定位要求，但禁止混入不应发布的内部数据。
// 参数 t 为 HTTP 请求测试上下文。
// 返回值 无。
func TestPublishedFilingRequirements(t *testing.T) {
	for _, sample := range []struct {
		decision, items string
		valid           bool
	}{
		{"return_for_correction", `[{"target":"表一","requirement":"补充联系人"}]`, true},
		{"approve", `[{"target":"表一","requirement":"补充联系人"}]`, false},
		{"return_for_correction", `[{"target":"表一","requirement":"  "}]`, false},
		{"return_for_correction", `[{"target":"表一","requirement":"补充联系人","score":1}]`, false},
		{"return_for_correction", `[{"target":"表一","requirement":"补正"},{"target":" 表一 ","requirement":"补正"}]`, false},
	} {
		body := `{"expectedVersion":2,"comment":"公开原因","decision":"` + sample.decision + `","correctionItems":` + sample.items + `}`
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		_, err := parseReviewAction(httptest.NewRecorder(), req, false, true)
		if (err == nil) != sample.valid {
			t.Errorf("公开要求校验错误 %s，错误 %v", body, err)
		}
	}
}

// TestOperatorFilingCorrectionRounds 用途 核对双轮原案补正、逐项约束、跨单位隔离、换件快照和最终回执。
// 参数 t 为隔离数据库与本地临时原件测试上下文。
// 返回值 无。
func TestOperatorFilingCorrectionRounds(t *testing.T) {
	s, h := operatorFilingFixture(t)
	scope := operatorFilingQuery("合成单位")
	item := createOperatorFiling(t, h, scope)
	path := operatorFilingsURL + "/" + item.ID
	partner := institutionBase + "/filings/" + item.ID + "/review-actions" + firstSubmissionScope("隔离测评机构")
	admin := filingsURL + "/" + item.ID
	sent := submitOperatorFiling(t, h, path, scope, item.Version)
	var previous int64
	for i := 0; i < 2; i++ {
		reviewURL := partner
		if i == 1 {
			sent = readResponse[mutation](t, requestJSON(h, "POST", partner, map[string]any{"decision": approve, "expectedVersion": sent.Version, "comment": "内部初审说明"}), 200)
			reviewURL = admin + "/review-actions"
		}
		back := readResponse[mutation](t, requestJSON(h, "POST", reviewURL, map[string]any{
			"expectedVersion": sent.Version, "decision": returnForFix, "comment": "补充资料",
			"correctionItems": []any{map[string]string{"target": "表一", "requirement": "写明负责人"}, map[string]string{"target": "报告", "requirement": "更正单位名称"}},
		}), 200)
		if back.Status != returned {
			t.Fatal("未退回")
		}
		cross := path + "/review-history" + operatorFilingQuery("外单位")
		assertError(t, requestJSON(h, "GET", cross, nil), 404, "not_found")
		history := requestJSON(h, "GET", path+"/review-history"+scope, nil)
		if strings.Contains(history.Body.String(), "内部初审说明") || !strings.Contains(history.Body.String(), "写明负责人") {
			t.Fatalf("公开范围错误 %s", history.Body.String())
		}
		next := back.Version
		if i == 0 {
			readResponse[Attachment](t, materialRecoveryUpload(h, path+"/attachments"+scope, "filing_form", "新表.pdf", testPDF, ""), 201)
			next++
		}
		submitURL := path + "/submit" + scope
		assertError(t, requestJSON(h, "POST", submitURL, versionInput{next}), 400, "invalid_input")
		answers := []map[string]any{{"itemIndex": 1, "reply": "报告已更正"}, {"itemIndex": 0, "reply": "表中已列明"}}
		reply := map[string]any{"returnVersion": back.Version, "answers": answers}
		body := map[string]any{"expectedVersion": next, "correctionResponse": reply}
		for _, bad := range []any{answers[:1], []any{answers[0], answers[0]}, []any{answers[0], map[string]any{"reply": "缺编号"}}, []any{answers[0], map[string]any{"itemIndex": 0, "reply": " "}}, []any{answers[0], map[string]any{"itemIndex": 2, "reply": "不存在"}}} {
			reply["answers"] = bad
			assertError(t, requestJSON(h, "POST", submitURL, body), 400, "invalid_input")
		}
		reply["answers"] = answers
		if previous != 0 {
			reply["returnVersion"] = previous
			assertError(t, requestJSON(h, "POST", submitURL, body), 409, "conflict")
			reply["returnVersion"] = back.Version
		}
		sent = readResponse[mutation](t, requestJSON(h, "POST", submitURL, body), 200)
		if sent.ID != item.ID || sent.Status != pendingInitial {
			t.Fatal("重提未回到原案初审")
		}
		assertError(t, requestJSON(h, "POST", submitURL, body), 409, "conflict")
		previous = back.Version
	}
	initial := readResponse[mutation](t, requestJSON(h, "POST", partner, map[string]any{"decision": approve, "expectedVersion": sent.Version}), 200)
	setFilingNumberIndustry(t, s.db, item.ID, "其他")
	readResponse[mutation](t, reviewRequest(h, admin, approve, "完成", initial.Version), 200)
	assertOperatorFilingReceipt(t, h, path+"/receipt"+scope, "审核通过回执", "33080099001-"+filingNumberFixtureYear(t, s.db)+"001")
	log := requestJSON(h, "GET", admin+"/review-history", nil)
	var records struct {
		Items []struct {
			Submission *struct {
				MaterialRevision int
				Attachments      []struct{ ID string }
			}
			CorrectionResponse *struct{ ReturnVersion int64 }
		}
	}
	if err := json.Unmarshal(log.Body.Bytes(), &records); err != nil {
		t.Fatal(err)
	}
	var revisions []int
	for _, event := range records.Items {
		if event.Submission != nil {
			if len(event.Submission.Attachments) != 2 {
				t.Fatal("丢失附件快照")
			}
			revisions = append(revisions, event.Submission.MaterialRevision)
		}
	}
	if len(revisions) != 3 || revisions[0] != 3 || revisions[1] != 3 || revisions[2] != 2 ||
		records.Items[2].CorrectionResponse == nil || records.Items[2].CorrectionResponse.ReturnVersion != previous {
		t.Fatalf("送审版本或答复错误 %s", log.Body.String())
	}
}

// TestFilingHandoffPairFields 用途 验证只允许自主双件提交带齐任务和冻结清单编号。
// 参数 t 为表单契约测试上下文。
// 返回值 无。
func TestFilingHandoffPairFields(t *testing.T) {
	fields := map[string][]string{"requestId": {filingPairRequestID}, "systemName": {"系统"}, "level": {"2"}, "taskId": {filingPairRequestID}}
	if _, err := filingSubmissionFields(fields, "", "单位"); err == nil {
		t.Fatal("未拒绝单边引用")
	}
	fields["handoffId"] = []string{filingPairRequestID}
	if _, err := filingSubmissionFields(fields, "", "单位"); err != nil {
		t.Fatal(err)
	}
	fields["organizationName"] = []string{"单位"}
	if _, err := filingSubmissionFields(fields, "机构", ""); err == nil {
		t.Fatal("代报冒用个人清单")
	}
}
