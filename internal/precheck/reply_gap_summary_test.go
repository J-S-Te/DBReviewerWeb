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

// TestTechnicalReviewPublication 用途 验证历史 PDF 缺口与技术待核不能增加业务补正数量。
// 参数 t 为内存预审回执的测试上下文。
// 返回值 无，分类丢失、跨原件误判或建议错误时失败。
func TestTechnicalReviewPublication(t *testing.T) {
	job := cleanPrecheckJob()
	pdf := filingcontract.Evidence{AttachmentID: "pdf", FileName: "表.pdf", Location: "第 1 页"}
	word := filingcontract.Evidence{AttachmentID: "word", FileName: "表.docx", Location: "第 1 页"}
	old := filingcontract.AuditConclusion{ID: "issue:old", Conclusion: "pending", ReviewKind: "material",
		Reason: "识别未执行", Sources: []string{"覆盖回执", "覆盖缺口"}, Evidence: []filingcontract.Evidence{pdf}}
	other := old
	other.ID, other.Evidence = "issue:other", []filingcontract.Evidence{word}
	job.Coverage = &filingcontract.Coverage{Status: "partial",
		PDFParses: []filingcontract.PDFParseStatus{{AttachmentID: "pdf", Status: "parsed", Coverage: "OPEN"}},
		Gaps: []filingcontract.CoverageGap{{ReviewKind: "technical", AttachmentID: pdf.AttachmentID,
			FileName: pdf.FileName, Location: pdf.Location, Reason: old.Reason}},
		Conclusions: []filingcontract.AuditConclusion{old, other,
			{ID: "issue:task", ReviewKind: "technical", Conclusion: "pending", Reason: "模型未返回"},
			{ID: "issue:real", Conclusion: "defect", Reason: "明确错误"}}}
	w := httptest.NewRecorder()
	reply(w, 200, job, nil)
	var got Job
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Advice == nil || !got.Advice.Incomplete || got.Advice.PendingIssueCount != 1 ||
		got.Advice.ConfirmedIssueCount != 1 || got.Advice.PendingIssues[0].ID != "other" {
		t.Fatalf("预审建议混入技术项或吞掉业务事项 %+v", got.Advice)
	}
	if got.Coverage.Conclusions[0].ReviewKind != "technical" || got.Coverage.Conclusions[1].ReviewKind != "material" {
		t.Error("历史原件缺口未正确分类")
	}
}

// TestHistoricalGapSource 用途 验证同一压缩包的 Word、验源驳回与整批技术异常不会串件。
// 参数 t 为不连接数据库的历史快照测试上下文。
// 返回值 无，误改原始记录、屏蔽业务项或把执行故障当待核时失败。
func TestHistoricalGapSource(t *testing.T) {
	c := filingcontract.Coverage{PDFParses: []filingcontract.PDFParseStatus{
		{AttachmentID: "zip", MemberID: "a", Status: "parsed"},
		{AttachmentID: "zip", MemberID: "b", Status: "rejected"},
	}}
	for _, file := range []string{"表.pdf", "报告.docx", "驳回.pdf", ""} {
		gap := filingcontract.CoverageGap{AttachmentID: "zip", FileName: file,
			Reason: "未完成", ReviewKind: "technical", Kind: filingcontract.GapKindFieldUnverified}
		card := filingcontract.AuditConclusion{Conclusion: "pending", ReviewKind: "material",
			Reason: gap.Reason, Sources: []string{"覆盖缺口"},
			Evidence: []filingcontract.Evidence{{AttachmentID: "zip", FileName: file}}}
		if file == "驳回.pdf" {
			gap.Kind = filingcontract.GapKindUnreadable
		}
		if file == "" {
			gap.AttachmentID, gap.Kind, card.Evidence = "", filingcontract.GapKindBudgetSkipped, nil
		}
		c.Gaps = append(c.Gaps, gap)
		c.Conclusions = append(c.Conclusions, card)
	}
	got := ReviewConclusions(&c)
	for i, want := range []string{"technical", "material", "material", "technical"} {
		if got[i].ReviewKind != want || c.Conclusions[i].ReviewKind != "material" {
			t.Errorf("第 %d 项分流错误 %s", i+1, got[i].ReviewKind)
		}
	}
}
