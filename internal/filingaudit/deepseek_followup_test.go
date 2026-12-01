package filingaudit

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// TestFollowupFilingRejectsUnmatchedLevelObjects 用途 验证核准比对对象后才结清双方最终等级。
// 参数 t 为合成材料和预审结果的测试上下文。
// 返回值 无。
func TestFollowupFilingRejectsUnmatchedLevelObjects(t *testing.T) {
	formDoc := auditFixture(form, "备案表.docx", "定级对象名称：合成甲，最终安全保护等级：第二级")
	reportDoc := auditFixture(report, "报告.docx", "定级对象名称：合成乙，最终安全保护等级：第二级")
	files := []reviewedDocument{{doc: formDoc}, {doc: reportDoc}}
	out := structuredFixture(t, "protection_level", "manual", `[{"kind":"compare","field":"form_report_final_level","text":"需核对备案表与报告最终等级。"}]`, nil)
	closeStructuredLevelComparison(&out, files)
	addReportedLevelAgreement(&out, files)
	if strings.Contains(out.Message, "均为第二级") || !strings.Contains(out.Message, "【待比对】") {
		t.Errorf("不同对象仍结清比对：%+v", out)
	}
}

// TestFollowupFilingResumesTimedOutReview 用途 验证请求超时后复用已完成单件，并从中断的原件续审。
// 参数 t 为合成原件、模型替身与检查点的测试上下文。
// 返回值 无。
func TestFollowupFilingResumesTimedOutReview(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 2 {
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		writeBatchCompletion(w, "S1", "合成原文")
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "synthetic-key")
	model.endpoint = server.URL
	docs := []Document{auditFixture(form, "备案表.docx", "合成原文"), auditFixture(report, "报告.docx", "合成原文")}
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	first, err := model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store)
	if !errors.Is(err, context.DeadlineExceeded) || len(first.Materials) != 2 ||
		first.Materials[0].Status != "reviewed" || len(store.results) != 1 {
		t.Fatalf("超时应保留可续审的首份进度：%+v，%v", first, err)
	}
	result, err := model.AssessWithCheckpoints(t.Context(), docs, Unit{}, nil, store)
	if err != nil || calls.Load() != 4 || len(result.Checks) != 11 {
		t.Fatalf("续审只应重跑中断单件与终审：共 %d 次，结果 %+v，%v", calls.Load(), result, err)
	}
}

// TestFollowupFilingWithholdsModelAgreementForDifferentObjects 用途 验证汇总不能绕过对象匹配写已核对。
// 参数 t 为对象不同、等级相同及模型汇总结果的测试上下文。
// 返回值 无。
func TestFollowupFilingWithholdsModelAgreementForDifferentObjects(t *testing.T) {
	formDoc := auditFixture(form, "备案表.docx", "定级对象编号：J001，最终安全保护等级：第二级")
	reportDoc := auditFixture(report, "报告.docx", "定级对象编号：J002，最终安全保护等级：第二级")
	files := []reviewedDocument{{doc: formDoc}, {doc: reportDoc}}
	for _, result := range []Result{
		{RuleID: "protection_level", Status: "pass", Message: "【已核对】备案表与报告最终等级均为第二级。"},
		{RuleID: "protection_level", Status: "pass", findings: []reviewFinding{{
			Kind: findingChecked, Field: finalLevelField, Text: "备案表与报告最终等级均为第二级。",
		}}},
	} {
		addReportedLevelAgreement(&result, files)
		if result.Status != "manual" || strings.Contains(result.Message, "【已核对】") ||
			!strings.Contains(result.Message, "【待核实】") {
			t.Errorf("对象编号冲突时不能保留模型的已核对结论：%+v", result)
		}
	}
}

// TestFollowupFilingRejectsSampleLevelComparison 用途 验证示例等级不得充当实际填报值。
// 参数 t 为合成材料和预审结果的测试上下文。
// 返回值 无。
func TestFollowupFilingRejectsSampleLevelComparison(t *testing.T) {
	formDoc := auditFixture(form, "备案表.docx", "最终安全保护等级：第二级")
	reportDoc := auditFixture(report, "报告.docx", "填写示例：某系统，最终安全保护等级：第二级")
	out := Result{RuleID: "protection_level", Status: "manual", Message: "需核对报告的实填等级。"}
	addReportedLevelAgreement(&out, []reviewedDocument{{doc: formDoc}, {doc: reportDoc}})
	if strings.Contains(out.Message, "均为第二级") {
		t.Errorf("把示例等级作为实际填报：%+v", out)
	}
}

// TestFollowupFilingKeepsCrossMaterialCounterparts 用途 验证共享引用不应合并不同对手材料的差异。
// 参数 t 为合成材料和预审结果的测试上下文。
// 返回值 无。
func TestFollowupFilingKeepsCrossMaterialCounterparts(t *testing.T) {
	reportRef := Evidence{AttachmentID: "report", FileName: "报告.docx", Location: "第 1 页", Quote: "定级对象名称：合成甲"}
	formRef := Evidence{AttachmentID: "form", FileName: "备案表.docx", Location: "第 1 页", Quote: "定级对象名称：合成乙"}
	expertRef := Evidence{AttachmentID: "expert", FileName: "专家意见.docx", Location: "第 1 页", Quote: "定级对象名称：合成丙"}
	first := reviewFinding{Kind: findingCrossDefect, Field: "object_name", Place: "备案表与报告", Text: "备案表填合成乙，报告填合成甲。", Evidence: []Evidence{reportRef, formRef}}
	second := reviewFinding{Kind: findingCrossDefect, Field: "object_name", Place: "专家意见与报告", Text: "专家意见填合成丙，报告填合成甲。", Evidence: []Evidence{reportRef, expertRef}}
	out := mergeReviewFindings([]reviewFinding{first}, []reviewFinding{second})
	if len(out) != 2 {
		t.Errorf("两个不同对手材料的差异被合并且第二条值未出现在描述：%+v", out)
	}
}

// TestFollowupFilingR13TitleDoesNotProveDefect 用途 验证表二标题仅作定位，不能证实选格错误。
// 参数 t 为合成材料和预审结果的测试上下文。
// 返回值 无。
func TestFollowupFilingR13TitleDoesNotProveDefect(t *testing.T) {
	doc := auditFixture(report, "报告.docx", "表二 系统服务安全保护等级矩阵")
	sources, _ := prepareAISources(doc, false)
	out := structuredFixture(t, "protection_level", "fail", `[{"kind":"defect","field":"service_matrix_selection","code":"R13","place":"表二","text":"矩阵勾选位置错误。","evidence":[{"sourceId":"S1","quote":"表二 系统服务安全保护等级矩阵"}]}]`, sources)
	if out.Status != "manual" {
		t.Errorf("表二标题被当成选格错误的证明：%+v", out)
	}
}

// TestFollowupFilingR13ChecksLegacyAndReadableEvidence 用途 验证旧格式和逐条模式统一区分标题、模板矩阵与实际选择。
// 参数 t 为不同原文选格状态和响应格式的测试上下文。
// 返回值 无。
func TestFollowupFilingR13ChecksLegacyAndReadableEvidence(t *testing.T) {
	for _, tc := range []struct{ text, status string }{
		{"表二 系统服务安全保护等级矩阵", "manual"},
		{"表二 填写示例：已勾选社会秩序及严重损害", "manual"},
		{"表二 实际已勾选社会秩序及严重损害，填报等级为第二级", "fail"},
	} {
		doc := auditFixture(report, "报告.docx", tc.text)
		doc.Lines[0].Location = "第 2 页（表二）"
		sources, _ := prepareAISources(doc, false)
		item := aiItem{RuleID: "protection_level", Status: "fail", Message: "R13 表二矩阵选格与填报等级不一致。",
			Evidence: []aiCitation{{"S1", tc.text}}}
		index := map[string]preparedSource{"S1": sources[0]}
		legacy := verifiedAIItem(item, index)
		item.Findings = []aiFinding{{Kind: findingDefect, Field: "service_matrix_selection", Code: "R13",
			Text: item.Message, Evidence: item.Evidence}}
		structured := verifiedAIItem(item, index)
		if legacy.Status != tc.status || structured.Status != tc.status {
			t.Errorf("%s 应得到 %s，旧格式 %s，逐条 %s", tc.text, tc.status, legacy.Status, structured.Status)
		}
		if tc.status == "manual" && (len(legacy.locators) != 1 || len(structured.locators) != 1) {
			t.Errorf("表二待核实应保留定位：%+v，%+v", legacy, structured)
		}
	}
}

// TestFollowupFilingChecksUnmarkedLegacyFailure 用途 验证旧格式无标签的 R09 应校验实际字段和引文。
// 参数 t 为合成材料和预审结果的测试上下文。
// 返回值 无。
func TestFollowupFilingChecksUnmarkedLegacyFailure(t *testing.T) {
	doc := auditFixture(report, "报告.docx", "报告日期：2025年1月1日")
	sources, _ := prepareAISources(doc, false)
	out := verifiedAIItem(aiItem{RuleID: "protection_level", Status: "fail",
		Message:  "R09 报告含重要数据，业务信息安全保护等级为第二级，低于第三级下限。",
		Evidence: []aiCitation{{"S1", "报告日期：2025年1月1日"}}}, map[string]preparedSource{"S1": sources[0]})
	if out.Status != "manual" {
		t.Errorf("自由文本无标签绕过核验：%+v", out)
	}
}

// TestFollowupFilingKeepsFindingsOnSummaryOverflow 用途 验证超长批次回退后保留逐份缺陷及原件依据。
// 参数 t 管理合成报告和超出汇总上限的已核验结论。
// 返回值 无。
func TestFollowupFilingKeepsFindingsOnSummaryOverflow(t *testing.T) {
	const excerpt = "含重要数据，业务信息安全保护等级：第二级"
	doc := auditFixture(report, "合成报告.docx", excerpt)
	doc.Lines[0].Location = "第 1 段（表一）"
	sources, _ := prepareAISources(doc, false)
	check := structuredFixture(t, "protection_level", "fail", `[{"kind":"defect","field":"important_data_floor","place":"表一","text":"等级不符。","evidence":[{"sourceId":"S1","quote":"含重要数据，业务信息安全保护等级：第二级"}]}]`, sources)
	long := reviewFinding{Kind: findingPending, Field: "extra", Place: "其他材料", Text: strings.Repeat("合成补充事项。", 16000)}
	check.findings = append(check.findings, long)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.ContentLength > 241<<10 {
			t.Errorf("模型请求未压缩到单次上限：%d", r.ContentLength)
		}
		writeBatchCompletion(w, "S1", excerpt)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "synthetic-key")
	model.endpoint = server.URL
	results, err := model.summarizeReviews(t.Context(), []reviewedDocument{{doc: doc, checks: []Result{check}}}, Unit{})
	if err != nil || calls.Load() != 1 || len(results) != 11 {
		t.Fatalf("超限后应压缩输入并继续完成 AI 终审，得到 %d 项，调用 %d，错误 %v", len(results), calls.Load(), err)
	}
	level := results[5]
	if level.RuleID != "protection_level" || level.Status != "fail" ||
		!strings.Contains(level.Message, "【明确缺陷】R09") || len(level.findings) < 2 ||
		len(level.Evidence) == 0 || level.Evidence[0].Quote != excerpt {
		t.Errorf("超限回退丢失已核验的 R09 或原件：%+v", level)
	}
}

// TestFollowupFilingResumesOversizedSummaryGroups 用途 验证超限后分组审核，并在后续组超时时复用首个分组。
// 参数 t 管理批次分组、已完成检查点和只在本机提供响应的模型替身。
// 返回值 无。
func TestFollowupFilingResumesOversizedSummaryGroups(t *testing.T) {
	const excerpt = "含重要数据，业务信息安全保护等级：第二级"
	var files []reviewedDocument
	for i := range 16 {
		doc := auditFixture(report, "报告"+strconv.Itoa(i)+".docx", excerpt)
		doc.AttachmentID = doc.FileName
		checks := make([]Result, 0, len(Rules()))
		for _, rule := range Rules() {
			checks = append(checks, Result{RuleID: rule.ID, Status: "manual", Message: strings.Repeat("合成待核", 190),
				Evidence: []Evidence{{AttachmentID: doc.AttachmentID, FileName: doc.FileName, Location: doc.Lines[0].Location, Quote: excerpt}}})
		}
		files = append(files, reviewedDocument{doc: doc, checks: checks})
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > int64(summaryInputLimit+12000) {
			t.Errorf("分组请求仍超出输入范围：%d", r.ContentLength)
		}
		if calls.Add(1) == 2 {
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		writeBatchCompletion(w, "S1", excerpt)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "synthetic-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	results, err := model.summarizeReviewBatch(t.Context(), files, Unit{}, store, "fixture-batch")
	if !errors.Is(err, context.DeadlineExceeded) || len(store.results) != 1 || len(results) != 11 {
		t.Fatalf("首组应保存，中断后带出已核验的 11 项：%d，%d，%v", len(store.results), len(results), err)
	}
	results, err = model.summarizeReviewBatch(t.Context(), files, Unit{}, store, "fixture-batch")
	if !errors.Is(err, ErrSummaryGrouped) || calls.Load() != 3 || len(store.results) != 2 || len(results) != 11 {
		t.Fatalf("续审应只请求尚未完成的一组：调用 %d，保存 %d，返回 %d，错误 %v",
			calls.Load(), len(store.results), len(results), err)
	}
}
