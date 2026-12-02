package filingaudit

import (
	"slices"
	"testing"
)

// TestAuditIssuesPromotesLocatedPendingIssue 用途 验证明确缺陷替换同一处旧待核事项，沿用其标识。
// 参数 t 为带规则、位置、对象和两侧引文的合成审查结果测试上下文。
// 返回值 无。
func TestAuditIssuesPromotesLocatedPendingIssue(t *testing.T) {
	form := Evidence{AttachmentID: "filing", FileName: "备案表.docx", ScopeID: "filing_form",
		Location: "第 7 段", Quote: "最终等级：三级"}
	report := Evidence{AttachmentID: "report", FileName: "定级报告.docx", ScopeID: "classification_report",
		Location: "第 15 段", Quote: "最终等级：二级"}
	pending := reviewFinding{Kind: "pending", Code: "R14", Field: "form_report_final_level",
		Subject: "业务系统", Place: "报告 第 3.1 节", Text: "需核对两份原件的最终等级。",
		Evidence: []Evidence{report}}
	confirmed := pending
	confirmed.Kind, confirmed.Text = "cross_defect", "备案表三级与定级报告二级不一致。"
	confirmed.Place = "报告  第 3.1 节"
	confirmed.Evidence = []Evidence{form, report}
	old := Result{RuleID: "protection_level", Status: "manual", findings: []reviewFinding{pending}}
	current := Result{RuleID: "protection_level", Status: "fail",
		findings: mergeReviewFindings(old.findings, []reviewFinding{confirmed})}
	previous := AuditIssues([]Result{old}, nil)
	if len(previous) != 1 || previous[0].Status != "pending" {
		t.Fatalf("预期已保存的唯一待核事项：%+v", previous)
	}
	for _, findings := range [][]reviewFinding{current.findings, {confirmed, pending}} {
		current.findings = findings
		issued := AuditIssues([]Result{current}, nil)
		if len(issued) != 1 || issued[0].ID != previous[0].ID || issued[0].Status != "confirmed" ||
			issued[0].Message != confirmed.Text || !slices.Equal(issued[0].Evidence, confirmed.Evidence) {
			t.Fatalf("确认后应沿用旧问题标识并保留已核实的双边引文：%+v", issued)
		}
	}
}

// TestAuditIssuesKeepDifferentPlacesWithSharedEvidence 用途 验证同段原文支撑的独立位置不被合并。
// 参数 t 为两处不同章节和共用引文的合成测试上下文。
// 返回值 无。
func TestAuditIssuesKeepDifferentPlacesWithSharedEvidence(t *testing.T) {
	ref := Evidence{AttachmentID: "report", FileName: "定级报告.docx",
		ScopeID: "classification_report", Location: "第 15 段", Quote: "等级填写错误"}
	first := reviewFinding{Kind: "defect", Code: "R14", Field: "report_level", Subject: "业务系统",
		Place: "第 3.1 节", Text: "等级填写错误。", Evidence: []Evidence{ref}}
	second := first
	second.Place = "第 31 节"
	results := []Result{{RuleID: "protection_level", Status: "fail",
		findings: mergeReviewFindings([]reviewFinding{first}, []reviewFinding{second, first})}}
	issued := AuditIssues(results, nil)
	if len(issued) != 2 || issued[0].ID == issued[1].ID ||
		issued[0].Place != first.Place || issued[1].Place != second.Place {
		t.Fatalf("两处章节实际位置不同，应各保留一个明确问题：%+v", issued)
	}
}

// TestAuditIssuesDoNotPromoteAmbiguousOrOtherEvidence 用途 验证无精确归属的待核事项不会被错误吞并。
// 参数 t 为共用段落、不同检查目的及不同证据类型的测试上下文。
// 返回值 无。
func TestAuditIssuesDoNotPromoteAmbiguousOrOtherEvidence(t *testing.T) {
	ref := Evidence{AttachmentID: "report", ScopeID: "classification_report", Location: "第 15 段", Quote: "列示系统配置"}
	pending := reviewFinding{Kind: "pending", Field: "report_level", Subject: "业务系统", Place: "结论表",
		Text: "核实负责人的说明。", Evidence: []Evidence{ref}}
	otherPending := pending
	otherPending.Text = "核实对象规模的说明。"
	confirmed := pending
	confirmed.Kind, confirmed.Subject = "defect", ""
	confirmed.Text = pending.Text
	typed := pending
	typed.Kind, typed.Evidence = "defect", []Evidence{ref}
	typed.Evidence[0].Kind = "image"
	typed.Text = "图像依据对应的确认记录。"
	otherScope := pending
	otherScope.Kind, otherScope.Evidence = "defect", []Evidence{ref}
	otherScope.Evidence[0].ScopeID = "filing_form"
	otherScope.Text = "备案表范围的确认记录。"
	findings := mergeReviewFindings([]reviewFinding{pending},
		[]reviewFinding{otherPending, confirmed, typed, otherScope})
	issued := AuditIssues([]Result{{RuleID: "protection_level", Status: "fail", findings: findings}}, nil)
	if len(issued) != 5 {
		t.Fatalf("其他检查目的、缺归属、不同证据类型和范围应分别保留：%+v", issued)
	}
}

// TestAuditIssuesPreserveEvidenceKindOnLegacyCollision 用途 区分旧标识相同的文字与图像证据。
// 参数 t 为同一标签对应两种实际引用类型的测试上下文。
// 返回值 无。
func TestAuditIssuesPreserveEvidenceKindOnLegacyCollision(t *testing.T) {
	ref := Evidence{AttachmentID: "report", ScopeID: "classification_report", Location: "第 15 段",
		Quote: "配置值未填"}
	text := reviewFinding{Kind: "defect", Field: "report_level", Subject: "业务系统", Place: "结论表",
		Text: "配置值未填。", Evidence: []Evidence{ref}}
	image := text
	image.Evidence = []Evidence{ref}
	image.Evidence[0].Kind = "image"
	check := Result{RuleID: "protection_level", Status: "fail", findings: []reviewFinding{text}}
	original := AuditIssues([]Result{check}, nil)
	check.findings = mergeReviewFindings(check.findings, []reviewFinding{image, image})
	issues := AuditIssues([]Result{check}, nil)
	if len(issues) != 2 || issues[0].ID != original[0].ID || issues[0].ID == issues[1].ID ||
		issues[0].Evidence[0].Kind != "" || issues[1].Evidence[0].Kind != "image" {
		t.Fatalf("图像与正文引文应分别保留，且正文继续使用历史标识：%+v", issues)
	}
}
