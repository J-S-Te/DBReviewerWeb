package filingaudit

import "testing"

// TestAuditIssuesKeepIndependentFindings 用途 验证详细结果保留同规则的独立缺陷及未覆盖范围。
// 参数 t 为合成逐条缺陷及覆盖记录的测试上下文。
// 返回值 无。
func TestAuditIssuesKeepIndependentFindings(t *testing.T) {
	checks := []Result{{RuleID: "protection_level", Status: "fail", findings: []reviewFinding{
		{Kind: findingDefect, Code: "R09", Field: "important_data_floor", Place: "表一", Text: "业务信息等级不符"},
		{Kind: findingDefect, Code: "R14", Field: "final_level_maximum", Place: "结论表", Text: "最终等级不符"},
	}}}
	coverage := &Coverage{Status: "partial"}
	coverage.Add(Document{AttachmentID: "attachment", FileName: "report.pdf"}, "第 5 页", "原件没有可读图片")
	issues := AuditIssues(checks, coverage)
	if len(issues) != 3 || issues[0].Code != "R09" || issues[1].Code != "R14" ||
		issues[0].ID == issues[1].ID || issues[2].Kind != "coverage" || issues[2].Evidence[0].Location != "第 5 页" {
		t.Fatalf("缺陷或覆盖缺口丢失：%+v", issues)
	}
}

// TestPassingBlockDoesNotClearAnotherBlock 用途 验证当前块的通过不会结清其他块的疑点。
// 参数 t 为不同窗口的审核结果测试上下文。
// 返回值 无。
func TestPassingBlockDoesNotClearAnotherBlock(t *testing.T) {
	first := []Result{{RuleID: "protection_level", Status: "manual", Message: "第 6 页矩阵待核实"}}
	next := []Result{{RuleID: "protection_level", Status: "pass", Message: "第 20 页实填等级已核实"}}
	if merged := mergeChecks(first, next, true); len(merged) != 1 || merged[0].Status != "manual" {
		t.Fatalf("独立疑点被后续窗口覆盖：%+v", merged)
	}
}

// TestStructuredFormDefectSurvivesSummary 用途 验证非报告原件的已核验字段缺陷在汇总后仍成立。
// 参数 t 为逐份和汇总结果的测试上下文。
// 返回值 无。
func TestStructuredFormDefectSurvivesSummary(t *testing.T) {
	item := Result{RuleID: "system_and_unit", Status: "pass"}
	preserveNonReportFindings(&item, []reviewedDocument{{doc: Document{Kind: form}, checks: []Result{{
		RuleID: item.RuleID, Status: "fail", Message: "信用代码明确缺项", findings: []reviewFinding{{
			Kind: findingDefect, Field: "credit", Text: "信用代码明确缺项",
			Evidence: []Evidence{{AttachmentID: "form", Quote: "统一社会信用代码：未填写"}},
		}},
	}}}})
	if item.Status != "fail" || len(item.findings) != 1 || item.findings[0].Kind != findingDefect {
		t.Fatalf("单件证据充分的缺陷未保留：%+v", item)
	}
}

// TestCrossMaterialEvidenceMustCompareSameValueKind 用途 验证同值及不同口径不能证明差异。
// 参数 t 为两份不同文件的原文测试上下文。
// 返回值 无。
func TestCrossMaterialEvidenceMustCompareSameValueKind(t *testing.T) {
	first := Evidence{AttachmentID: "first", Quote: "定级时间：2026年9月18日"}
	second := Evidence{AttachmentID: "second", Quote: "定级日期：2026-09-18"}
	if crossFindingHasDifferentValues("classification_date", []Evidence{first, second}) {
		t.Fatal("不同格式的同一天无法证明定级日期差异")
	}
	second.Quote = "投入运行日期：2026-09-19"
	if crossFindingHasDifferentValues("classification_date", []Evidence{first, second}) {
		t.Fatal("不同类别日期不能比较")
	}
	if !crossFindingHasDifferentValues("classification_date", []Evidence{first, second,
		{AttachmentID: "third", Quote: "定级日期：2026-09-20"}}) {
		t.Fatal("已取得的同口径差异未保留")
	}
}
