package precheck

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestStageDetailRegistrationRejectsUnknownStage 验证详情路由校验阶段后才读取业务数据。
// 参数 t 为本地 HTTP 测试上下文。
// 返回值 无。
func TestStageDetailRegistrationRejectsUnknownStage(t *testing.T) {
	mux := http.NewServeMux()
	(&Service{}).Register(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/filings/filing/prechecks/latest/stage-detail?stage=bogus", nil)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("未知阶段应返回 400，实际 %d", recorder.Code)
	}
}

// TestStageDetailKeepsPhysicalRequestsAndLocalReceiptsAfterArchive 用途 验证已结束、归档和权限隔离的详情接口。
// 参数 t 为独立数据库 schema 和合成业务数据的测试上下文。
// 返回值 无。
func TestStageDetailKeepsPhysicalRequestsAndLocalReceiptsAfterArchive(t *testing.T) {
	pool := isolatedPool(t)
	ctx := t.Context()
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES('filing','STAGE-DETAIL-001','合成系统','合成单位','合成机构','2')
		RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	const other = "00000000-0000-4000-8000-000000000009"
	service := New(pool, func(_ context.Context, id string) (Snapshot, error) {
		if id != filing && id != other {
			return Snapshot{}, ErrNotFound
		}
		return Snapshot{Revision: 1}, nil
	})
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := service.claimFiling(ctx, filing)
	if err != nil {
		t.Fatal(err)
	}
	plan := []filingcontract.AuditSubcheck{
		{RuleID: "classification_date", Key: "local_field", Title: "本地可判断的字段", Status: "checked"},
	}
	if err := service.saveInitialReview(ctx, &claimed.run, InitialReview{Coverage: &filingcontract.Coverage{Status: "partial", Subchecks: plan}}); err != nil {
		t.Fatal(err)
	}
	recordStageTestCalls(t, &claimed.run)
	result := contentResult{checks: []filingcontract.Result{}}
	if err := service.completePrecheck(ctx, &claimed.run, []Finding{}, result, map[string]int64{}); err != nil {
		t.Fatal(err)
	}
	if current, err := service.Get(ctx, filing, job.ID); err != nil || current.InitialReview != nil {
		t.Fatalf("完成批次不应继续在轮询接口展示初审，实际 %+v：%v", current.InitialReview, err)
	}
	fresh, err := startAuthorized(t, service, filing)
	if err != nil || fresh.ID == job.ID {
		t.Fatalf("创建新批次应保留此前的归档记录，实际 %s：%v", fresh.ID, err)
	}
	mux := http.NewServeMux()
	service.Register(mux)
	model := queryTestStage(t, mux, filing, job.ID, "deepseek_summary", http.StatusOK)
	if model.RequestCount != 2 || len(model.Requests) != 2 || len(model.Items) != 1 ||
		model.Items[0].RequestCount == nil || *model.Items[0].RequestCount != 2 ||
		model.Requests[0].Returned[0].Status != "pass" || model.Requests[1].Outcome != "timeout" ||
		!model.Requests[0].ContentAvailable || model.Requests[1].ContentAvailable {
		t.Fatalf("回包及已实发超时应按原批次统计，实际 %+v", model)
	}
	first := model.Requests[0]
	if first.PromptTokens == nil || *first.PromptTokens != 500 || first.CacheHitTokens == nil ||
		*first.CacheHitTokens != 400 || first.SlotWaitMS != 25 || model.Requests[1].PromptTokens != nil ||
		model.KindSpanMS["quality"] != 900 {
		t.Errorf("调用计量与墙钟区间应可区分，缺测不记为零 %+v", model.KindSpanMS)
	}
	local := queryTestStage(t, mux, filing, job.ID, "materials", http.StatusOK)
	if len(local.Items) == 0 || local.Items[len(local.Items)-1].Executor != "code" ||
		local.Items[len(local.Items)-1].Field != "local_field" || local.RequestCount != 0 {
		t.Fatalf("归档后仍应保留独立的本地字段证据，实际 %+v", local)
	}
	queryTestStage(t, mux, other, job.ID, "deepseek_summary", http.StatusNotFound)
	checkTestCallContent(t, mux, filing, job.ID, "http", http.StatusOK)
	checkTestCallContent(t, mux, other, job.ID, "http", http.StatusNotFound)
	checkTestCallContent(t, mux, filing, fresh.ID, "http", http.StatusNotFound)
	checkTestCallContent(t, mux, filing, job.ID, "sent", http.StatusNotFound)
}

// recordStageTestCalls 用途 写入三种独立的合成调用证据和一个其他节点的请求。
// 参数 t、run 为测试上下文和所属批次。
// 返回值 无。
func recordStageTestCalls(t *testing.T, run *aiExecution) {
	ctx := t.Context()
	const rule = "classification_date"
	run.recordUsage(ctx, filingcontract.Usage{Stage: filingcontract.SummarizingReview, Outcome: "success", HTTPStatus: 200, Validation: "valid",
		Content: &filingcontract.ModelCallContent{Request: []filingcontract.ModelCallMessage{
			{Role: "user", Text: "脱敏材料片段"},
		}, Response: "实际 AI 正文"},
		Reported: true, PromptTokens: 500, CompletionTokens: 50, CacheReported: true, CacheHitTokens: 400, CacheMissTokens: 100,
		Trace: &filingcontract.ModelCallTrace{CallID: "http", CallKind: "quality", RequestSentUnixMS: 1000, ResponseEndedUnixMS: 1600, SlotWaitMS: 25, RuleIDs: []string{rule},
			Returned: []filingcontract.ModelReviewReceipt{{RuleID: rule, Status: "pass"}}}})
	run.recordUsage(ctx, filingcontract.Usage{Stage: filingcontract.SummarizingReview, Outcome: "timeout",
		Trace: &filingcontract.ModelCallTrace{CallID: "sent", CallKind: "quality", ResponseEndedUnixMS: 1900, RuleIDs: []string{rule}, RequestSentUnixMS: 1234}})
	run.recordUsage(ctx, filingcontract.Usage{Stage: filingcontract.SummarizingReview, Outcome: "transport_error",
		Trace: &filingcontract.ModelCallTrace{CallID: "unsent", RuleIDs: []string{rule}}})
	run.recordUsage(ctx, filingcontract.Usage{Stage: filingcontract.ReviewingMaterials, Outcome: "success", HTTPStatus: 200})
}

// queryTestStage 用途 从实际 ServeMux 请求节点详情，验证边界和返回体。
// 参数 t、mux、filing、job、stage、status 为测试上下文、路由、请求范围和期望状态。
// 返回值 成功响应的已解码节点信息。
func queryTestStage(t *testing.T, mux *http.ServeMux, filing, job, stage string, status int) StageDetail {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/filings/"+filing+"/prechecks/"+job+"/stage-detail?stage="+stage, nil)
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, req)
	if res.Code != status {
		t.Fatalf("详情请求应返回 %d，实际 %d：%s", status, res.Code, res.Body.String())
	}
	var detail StageDetail
	if status == http.StatusOK {
		if err := json.Unmarshal(res.Body.Bytes(), &detail); err != nil {
			t.Fatal(err)
		}
	}
	return detail
}

// TestStageDetailsCountExactScopeAndKeepGenericRequestsSeparate 验证规则级实发与字段调用不会重复归因。
// 参数 t 为本地测试上下文。
// 返回值 无。
func TestStageDetailsCountExactScopeAndKeepGenericRequestsSeparate(t *testing.T) {
	const rule = "classification_date"
	requests := []stageDetailCall{
		{StageDetailRequest: StageDetailRequest{ID: "first", RuleIDs: []string{rule}, Outcome: "success"},
			PendingChecks: []filingcontract.ModelPendingCheck{{RuleID: rule, Field: "filing_form_dates", ScopeKey: "document1", Title: "备案表日期"}}},
		{StageDetailRequest: StageDetailRequest{ID: "retry", RuleIDs: []string{rule}, Outcome: "timeout"},
			PendingChecks: []filingcontract.ModelPendingCheck{{RuleID: rule, Field: "filing_form_dates", ScopeKey: "document1", Title: "备案表日期"}}},
		{StageDetailRequest: StageDetailRequest{ID: "generic", RuleIDs: []string{rule}, Outcome: "success"}},
	}
	job := Job{Coverage: &filingcontract.Coverage{Subchecks: []filingcontract.AuditSubcheck{
		{RuleID: rule, Key: "filing_form_dates", ScopeKey: "document1", Status: "checked"},
		{RuleID: rule, Key: "different_field", ScopeKey: "document1", Status: "checked"},
	}}}
	got := buildStageDetail(filingcontract.ReviewingMaterials, job, requests)
	if got.RequestCount != 3 || len(got.Items) != 2 {
		t.Fatalf("阶段应包含三次实发以及两种归因，实际 %+v", got)
	}
	if exact := got.Items[0]; exact.Field != "filing_form_dates" || exact.RequestCount == nil ||
		*exact.RequestCount != 2 || exact.Executor != "ai" || exact.Status != "sent" {
		t.Errorf("字段应只绑定明确发出的两次请求，终态状态不能视为逐件回执，实际 %+v", exact)
	}
	if generic := got.Items[1]; generic.Field != "" || generic.RequestCount == nil || *generic.RequestCount != 1 {
		t.Errorf("规则请求应只归到规则，实际 %+v", generic)
	}
}

// TestStageDetailLinksPublishedMessageOnlyToExactValidatedReturn 验证回包与最终结论按字段、范围和原件链接。
// 参数 t 为本地测试上下文。
// 返回值 无。
func TestStageDetailLinksPublishedMessageOnlyToExactValidatedReturn(t *testing.T) {
	const rule, field = "classification_date", "same_field"
	evidence := filingcontract.Evidence{AttachmentID: "a1", Location: "表三", Quote: "2025 年"}
	job := Job{
		Coverage: &filingcontract.Coverage{Subchecks: []filingcontract.AuditSubcheck{
			{RuleID: rule, Key: field, ScopeKey: "material-one", Evidence: []filingcontract.Evidence{evidence}},
			{RuleID: rule, Key: field, ScopeKey: "material-two", Evidence: []filingcontract.Evidence{
				{AttachmentID: "a2", Location: evidence.Location, Quote: evidence.Quote}}},
		}},
		Issues: []filingcontract.Issue{{RuleID: rule, Field: field, Source: "deepseek", Kind: "defect",
			Message: "证据核验后发布的说明", Evidence: []filingcontract.Evidence{evidence}}},
	}
	returned := []filingcontract.ModelReviewReceipt{{RuleID: rule, Field: field, Status: "fail", Kind: "defect"}}
	calls := []stageDetailCall{
		{StageDetailRequest: StageDetailRequest{ID: "one", Validation: "valid", Returned: returned},
			PendingChecks: []filingcontract.ModelPendingCheck{{RuleID: rule, Field: field, ScopeKey: "material-one"}}},
		{StageDetailRequest: StageDetailRequest{ID: "two", Validation: "valid", Returned: returned},
			PendingChecks: []filingcontract.ModelPendingCheck{{RuleID: rule, Field: field, ScopeKey: "material-two"}}},
	}
	detail := buildStageDetail(filingcontract.SummarizingReview, job, calls)
	if detail.Items[0].Message != "证据核验后发布的说明" || detail.Items[1].Message != "" {
		t.Errorf("应只给同原件范围的有效已发布结果显示说明，实际 %+v", detail.Items)
	}
}

// TestStageDetailReusesOnlyProvenLocalCrossChecks 验证在跨材料节点复用已有双边原件证据。
// 参数 t 为本地测试上下文。
// 返回值 无。
func TestStageDetailReusesOnlyProvenLocalCrossChecks(t *testing.T) {
	const field = "form_report_classification_date"
	ref := filingcontract.Evidence{AttachmentID: "form", Location: "表三", Quote: "2025 年"}
	job := Job{Stage: filingcontract.ComparingMaterials,
		InitialReview: &InitialReview{Coverage: &filingcontract.Coverage{Subchecks: []filingcontract.AuditSubcheck{
			{RuleID: "classification_date", Key: field, Title: "定级日期", Status: "checked",
				Evidence: []filingcontract.Evidence{ref, {AttachmentID: "report", Location: "定级报告", Quote: "2025 年"}}},
			{RuleID: "classification_date", Key: "form_report_commission_date", Status: "checked",
				Evidence: []filingcontract.Evidence{ref}},
		}}}}
	detail := buildStageDetail(filingcontract.ComparingMaterials, job, nil)
	if len(detail.Items) != 1 || detail.Items[0].Field != field ||
		detail.Items[0].Action != "reused_cross_material" || detail.Items[0].Executor != "code" ||
		detail.Items[0].RequestCount == nil || *detail.Items[0].RequestCount != 0 {
		t.Errorf("仅复用有双方原件依据的程序检查，实际 %+v", detail)
	}
}

// checkTestCallContent 用途 验证归档批次的单次正文读取和跨备案隔离。
// 参数 t、mux、filing、job、call、status 为测试上下文、路由、备案、批次、请求与预期状态。
// 返回值 无。
func checkTestCallContent(t *testing.T, mux *http.ServeMux, filing, job, call string, status int) {
	t.Helper()
	url := "/api/v1/filings/" + filing + "/prechecks/" + job + "/stage-detail/" + call + "?stage=deepseek_summary"
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, url, nil))
	if recorder.Code != status {
		t.Fatalf("调用正文应返回 %d，实际 %d", status, recorder.Code)
	}
	if status != http.StatusOK {
		return
	}
	var result struct {
		Content    filingcontract.ModelCallContent
		Validation string
	}
	if json.Unmarshal(recorder.Body.Bytes(), &result) != nil ||
		len(result.Content.Request) != 1 || result.Content.Request[0].Text != "脱敏材料片段" ||
		result.Content.Response != "实际 AI 正文" || result.Validation != "valid" {
		t.Fatalf("未返回正确的收发正文和验证状态：%s", recorder.Body.String())
	}
}
