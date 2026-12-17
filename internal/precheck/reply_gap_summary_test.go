package precheck

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestReplyReportsGapSummary 验证响应层把带缺口完成和缺口类别一起输出。
func TestReplyReportsGapSummary(t *testing.T) {
	job := cleanPrecheckJob()
	job.Coverage.Status = "partial"
	job.Coverage.Gaps = []filingcontract.CoverageGap{
		{Kind: filingcontract.GapKindBudgetSkipped, Reason: "已达到整案模型预算"},
		{Kind: filingcontract.GapKindVisualUnverified, Reason: "该处批准的图像区域缺少可复核的结论"},
	}
	recorder := httptest.NewRecorder()
	reply(recorder, 200, job, nil)
	var body struct {
		CompletedWithGaps bool     `json:"completedWithGaps"`
		GapCodes          []string `json:"gapCodes"`
		Integrity         []struct {
			Code string `json:"code"`
		} `json:"integrityProblems"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON：%v", err)
	}
	if !body.CompletedWithGaps {
		t.Fatal("存在缺口时应标记 completedWithGaps")
	}
	want := []string{string(filingcontract.GapKindBudgetSkipped), string(filingcontract.GapKindVisualUnverified)}
	if len(body.GapCodes) != len(want) || body.GapCodes[0] != want[0] || body.GapCodes[1] != want[1] {
		t.Fatalf("gapCodes = %v，期望 %v", body.GapCodes, want)
	}
}

// TestReplyComprehensiveScope 用途 验证同一份审核记录的状态、建议和缺口代码一致。
// 参数 t 为响应测试上下文。
// 返回值 无。
func TestReplyComprehensiveScope(t *testing.T) {
	for _, tc := range []struct {
		partial bool
		code    string
	}{
		{true, "comprehensive_incomplete"}, {false, ""},
	} {
		job := cleanPrecheckJob()
		detail := &filingcontract.ComprehensiveReview{Published: true, Status: "complete", Reviewed: 1, Unresolved: 1}
		if tc.partial {
			detail.Status = "partial"
			detail.Limitations = []string{"服务中断后果未复核"}
		}
		job.Coverage.Comprehensive = detail
		job.Coverage.Conclusions = []filingcontract.AuditConclusion{{
			ID: "comprehensive:" + strings.Repeat("a", 64), Title: "服务等级", RuleIDs: []string{"protection_level"}, Conclusion: "pending", Reason: "请核对两侧表述",
		}}
		recorder := httptest.NewRecorder()
		reply(recorder, 200, job, nil)
		var result Job
		if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.CompletedWithGaps != tc.partial || result.Advice == nil || result.Advice.Incomplete != tc.partial ||
			result.Advice.PendingIssueCount != 1 || result.Advice.Action != "manual_review" ||
			tc.partial && (len(result.GapCodes) != 1 || result.GapCodes[0] != tc.code) ||
			!tc.partial && len(result.GapCodes) != 0 {
			t.Fatalf("范围与建议不一致 %t %v %+v", result.CompletedWithGaps, result.GapCodes, result.Advice)
		}
		issue := result.Advice.PendingIssues[0]
		if issue.ID != strings.Repeat("a", 64) || issue.Source == "coverage" {
			t.Fatal("跨章疑点应使用可定位的问题摘要，不能误归为未核验范围")
		}
	}
}
