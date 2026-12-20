package cases

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingcontract"
	"grade-business/internal/filingpolicy"
)

// TestCorrectionRecheckQueue 用途 真实提交、退回和换件后验证跨版本原件权限、重试和异步留痕。
// 参数 t 为独立测试库和本机临时附件目录。
// 返回值 无，重复排队、误授权、错版或越权时失败。
func TestCorrectionRecheckQueue(t *testing.T) {
	s, h := operatorFilingFixture(t)
	s.RegisterIssueReviews(h.(*http.ServeMux), nil)
	scope := operatorFilingQuery("合成单位")
	item := createOperatorFiling(t, h, scope)
	path := operatorFilingsURL + "/" + item.ID
	endpoint := filingsURL + "/" + item.ID + "/correction-recheck"
	sent := submitOperatorFiling(t, h, path, scope, item.Version)
	regulator, _ := regulatorFilingSession(t, s, h.(*http.ServeMux))
	bindRegulatorFixtureUnit(t, s, item.ID)
	page := readResponse[recheckPage](t, requestJSON(regulator, "GET", endpoint, nil), 200)
	if page.Status != "none" {
		t.Fatal("首次送审不应触发复审")
	}
	partner := institutionBase + "/filings/" + item.ID + "/review-actions" + firstSubmissionScope("隔离测评机构")
	body := map[string]any{"expectedVersion": sent.Version, "decision": returnForFix, "comment": "完善说明"}
	back := readResponse[mutation](t, requestJSON(h, "POST", partner, body), 200)
	readResponse[Attachment](t, materialRecoveryUpload(h, path+"/attachments"+scope, "filing_form", "补正件.pdf", testPDF, ""), 201)
	next := readResponse[mutation](t, requestJSON(h, "POST", path+"/submit"+scope, versionInput{back.Version + 1}), 200)
	calls := 0
	s.WithCorrectionReview(func(ctx context.Context, id string, req filingcontract.CorrectionRequest, files []filingpolicy.Material, open func(filingpolicy.Material) (io.ReadCloser, error), authorized bool) (filingcontract.CorrectionReport, error) {
		calls++
		if id != item.ID || len(req.BeforeIDs) != 2 || len(req.AfterIDs) != 2 || len(files) != 3 || len(req.Requirements) != 1 || req.Requirements[0].Requirement != "完善说明" || authorized != (calls == 2) {
			t.Fatalf("错误的来源、退回要求或授权 %+v %v", req, authorized)
		}
		for _, f := range files {
			src, err := open(f)
			if err != nil {
				t.Fatal(err)
			}
			src.Close()
		}
		if _, err := open(filingpolicy.Material{ID: item.ID}); err == nil {
			t.Fatal("不得打开清单外附件")
		}
		return filingcontract.CorrectionReport{Mode: "local", Items: []filingcontract.CorrectionItem{{Status: "unverified", Source: "requirement", Title: "完善说明", Reason: "缺少定位"}}}, nil
	})
	page = readResponse[recheckPage](t, requestJSON(regulator, "GET", endpoint, nil), 200)
	if page.Status != "queued" || page.Version != next.Version || page.ReturnVersion != back.Version || page.PreviousRevision >= page.Revision {
		t.Fatalf("复审排队错误 %+v", page)
	}
	if err := s.processCorrection(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.processCorrection(t.Context()); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("不应重复执行", err)
	}
	page = readResponse[recheckPage](t, requestJSON(regulator, "GET", endpoint, nil), 200)
	if page.Status != "succeeded" || !page.CanRetry || len(page.Items) != 1 {
		t.Fatalf("结果未保存 %+v", page)
	}
	retry := map[string]any{"expectedVersion": back.Version, "authorizeText": true}
	assertError(t, requestJSON(regulator, "POST", endpoint, retry), 409, "conflict")
	retry["expectedVersion"] = next.Version
	readResponse[recheckPage](t, requestJSON(regulator, "POST", endpoint, retry), 202)
	assertError(t, requestJSON(regulator, "POST", endpoint, retry), 409, "conflict")
	if err := s.processCorrection(t.Context()); err != nil || calls != 2 {
		t.Fatal(calls, err)
	}
	readResponse[recheckPage](t, requestJSON(regulator, "POST", endpoint, retry), 202)
	if _, err := s.claimCorrection(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(t.Context(), `UPDATE filing_correction_rechecks SET next_attempt=now() WHERE filing_id=$1`, item.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.processCorrection(t.Context()); err != nil || calls != 3 {
		t.Fatal(calls, err)
	}
	var expired, authorized int
	err := s.db.QueryRow(t.Context(), `SELECT count(*) FILTER(WHERE outcome='expired'),count(*) FILTER(WHERE authorize_text)
 FROM filing_recheck_attempts WHERE filing_id=$1`, item.ID).Scan(&expired, &authorized)
	if err != nil || expired != 1 || authorized != 1 {
		t.Fatal(expired, authorized, err)
	}
	readResponse[recheckPage](t, requestJSON(regulator, "POST", endpoint, retry), 202)
	if _, err := s.db.Exec(t.Context(), `UPDATE directory_parties SET district='黄岩区' WHERE id=(SELECT directory_unit_id FROM business_cases WHERE id=$1)`, item.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.processCorrection(t.Context()); err != nil || calls != 4 {
		t.Fatal("辖区变更应收回授权，只能本地核对", calls, err)
	}
	for _, method := range []string{"GET", "POST"} {
		res := requestJSON(regulator, method, endpoint, retry)
		if res.Code != 404 && res.Code != 403 {
			t.Fatalf("跨辖区未拒绝 %d", res.Code)
		}
	}
}

// TestCorrectionRecheckConsent 用途 核对退回时的一次授权、来源隔离和服务故障可恢复。
// 参数 t 为独立数据库和合成附件测试上下文。
// 返回值 无，非监管主体能授权或未按退回清单重审时失败。
func TestCorrectionRecheckConsent(t *testing.T) {
	s, h := operatorFilingFixture(t)
	s.RegisterIssueReviews(h.(*http.ServeMux), nil)
	scope := operatorFilingQuery("合成单位")
	item := createOperatorFiling(t, h, scope)
	path := operatorFilingsURL + "/" + item.ID
	admin := filingsURL + "/" + item.ID
	first := submitOperatorFiling(t, h, path, scope, item.Version)
	partner := institutionBase + "/filings/" + item.ID + "/review-actions" + firstSubmissionScope("隔离测评机构")
	body := map[string]any{"expectedVersion": first.Version, "decision": returnForFix, "comment": "核实说明",
		"authorizeRecheckText": true, "correctionItems": []correctionItem{{Target: "办理方式", Requirement: "改为窗口办理"}}}
	assertError(t, requestJSON(h, "POST", partner, body), 400, "invalid_input")
	sent := readResponse[mutation](t, requestJSON(h, "POST", partner, map[string]any{
		"expectedVersion": first.Version, "decision": approve}), 200)
	regulator, actor := regulatorFilingSession(t, s, h.(*http.ServeMux))
	bindRegulatorFixtureUnit(t, s, item.ID)
	var batch string
	old := []filingcontract.Issue{
		{ID: strings.Repeat("a", 64), RuleID: "r", Message: "旧缺陷", Status: "confirmed"},
		{ID: strings.Repeat("b", 64), RuleID: "r", Message: "已驳回", Status: "confirmed"},
	}
	if err := s.db.QueryRow(t.Context(), `INSERT INTO filing_prechecks
 (filing_id,revision,materials,status,audit_issues,finished_at)
 SELECT id,material_revision,'[]','succeeded',$2,clock_timestamp() FROM business_cases WHERE id=$1 RETURNING id::text`,
		item.ID, old).Scan(&batch); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(t.Context(), `INSERT INTO filing_precheck_issue_reviews
 (filing_id,job_id,issue_id,material_revision,version,decision,remark,issue,reviewer_id,reviewer_name)
 SELECT id,$2,repeat('b',64),material_revision,1,'dismissed','',NULL,$3,'合成账号' FROM business_cases WHERE id=$1`,
		item.ID, batch, actor); err != nil {
		t.Fatal(err)
	}
	body["expectedVersion"] = sent.Version
	back := readResponse[mutation](t, requestJSON(regulator, "POST", admin+"/review-actions", body), 200)
	reply := map[string]any{"returnVersion": back.Version, "answers": []any{map[string]any{"itemIndex": 0, "reply": "已调整"}}}
	next := readResponse[mutation](t, requestJSON(h, "POST", path+"/submit"+scope, map[string]any{
		"expectedVersion": back.Version, "correctionResponse": reply}), 200)
	serviceErr := errors.New("synthetic failure")
	s.WithCorrectionReview(func(ctx context.Context, id string, req filingcontract.CorrectionRequest,
		files []filingpolicy.Material, open func(filingpolicy.Material) (io.ReadCloser, error), authorized bool) (filingcontract.CorrectionReport, error) {
		if !req.PreviousReviewed || len(req.PriorIssues) != 1 || req.PriorIssues[0].Message != "旧缺陷" {
			t.Fatalf("上轮问题遗漏或误含已驳回问题 %+v", req)
		}
		if !authorized || len(req.Requirements) != 1 || req.Requirements[0].Target != "办理方式" {
			t.Fatal("未按授权绑定要求", req, authorized)
		}
		return filingcontract.CorrectionReport{}, serviceErr
	})
	if err := s.processCorrection(t.Context()); !errors.Is(err, serviceErr) {
		t.Fatal(err)
	}
	page := readResponse[recheckPage](t, requestJSON(regulator, "GET", admin+"/correction-recheck", nil), 200)
	if page.Version != next.Version || page.Status != "failed" || !page.CanRetry || page.CorrectionReport != nil {
		t.Fatal(page)
	}
}
