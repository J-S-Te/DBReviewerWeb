package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestQualityCountArithmeticUsesPhysicalTableReceipts 用途 验证表一数量误报只由同一张表的本地通过回执过滤。
// 参数 t 为测试上下文。
// 返回值 无。
func TestQualityCountArithmeticUsesPhysicalTableReceipts(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "count-form", FileName: "备案表.docx", Lines: wordLines([]string{
		"本次备案的定级对象数量", "2", "第二级定级对象数", "2", "第三级定级对象数", "0",
		"第四级定级对象数", "0", "第五级定级对象数", "0",
		"定级对象总数（含本次备案）", "30", "第一级定级对象数", "0", "第二级定级对象数", "30",
		"第三级定级对象数", "0", "第四级定级对象数", "0", "第五级定级对象数", "0",
	})}
	doc.Lines[0].FormRow = fixtureFormRow(doc, 1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9)
	doc.Lines[10].FormRow = fixtureFormRow(doc, 1, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21)
	other := doc
	other.AttachmentID = "other-form"
	findings := []QualityFinding{
		{Type: "fact_conflict", Category: "classification", Severity: "defect",
			Message:  "本次备案定级对象数量与总数、二级数不一致",
			Evidence: []Evidence{anchoredFilingLine(doc, doc.Lines[0]), anchoredFilingLine(doc, doc.Lines[10])}},
		{Type: "fact_conflict", Category: "classification", Severity: "defect",
			Message:  "两份备案表的定级对象总数不一致",
			Evidence: []Evidence{anchoredFilingLine(doc, doc.Lines[1]), anchoredFilingLine(other, other.Lines[11])}},
	}
	review := &QualityReview{Findings: findings}
	plan := planObjectNumberSubchecks([]Document{doc})
	got := filterQualityPublicationFindings(review, plan, []Document{doc, other}, nil)
	if len(got.Findings) != 1 || got.Findings[0].Message != findings[1].Message || got.Dropped != 1 {
		t.Fatalf("只应过滤已验算的同表算术误报：%+v", got)
	}
	carried := findings[0]
	carried.CarriedOver, carried.Severity = true, "review"
	carried.Message = "历史审核发现本次未复现，待复查：" + carried.Message
	if got := filterQualityPublicationFindings(&QualityReview{Findings: []QualityFinding{carried}},
		plan, []Document{doc}, nil); len(got.Findings) != 0 {
		t.Fatalf("同版本的历史算术误报也应结清：%+v", got)
	}
	plan = slices.DeleteFunc(plan, func(check AuditSubcheck) bool { return check.Key == filingCountRelation })
	got = filterQualityPublicationFindings(review, plan, []Document{doc, other}, nil)
	if len(got.Findings) != 2 {
		t.Fatalf("未验收同表数量关系时不应使用单项通过结清：%+v", got)
	}
}

// TestTerminalNotApplicableClosesUnexecutedRules 用途 验证不适用规则的旧技术占位会核销且独立失败仍可见。
// 参数 t 为测试上下文。
// 返回值 无。
func TestTerminalNotApplicableClosesUnexecutedRules(t *testing.T) {
	word := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: wordLines([]string{"定级结论"})}
	checks := []Result{{RuleID: "seals", Status: "manual"}, {RuleID: "filing_certificate", Status: "manual"}}
	coverage := &Coverage{RuleExecutions: ruleExecutions(Rules(), checks)}
	coverage.AddKind(GapKindModelIncomplete, Document{}, "审核规则", "部分规则缺少经核验的结论")
	RecordUnexecutedModelRules(coverage, []Rule{
		{ID: "seals", Title: "报告用章"}, {ID: "filing_certificate", Title: "备案证明"},
	})
	PublishLocalSealChecks(checks, coverage, []Document{word})
	for i := range coverage.RuleExecutions {
		if coverage.RuleExecutions[i].RuleID != "filing_certificate" &&
			coverage.RuleExecutions[i].RuleID != "seals" {
			coverage.RuleExecutions[i].Status = "checked"
		}
	}
	issues := PublishTerminalAuditIssues(checks, coverage, []Document{word})
	if slices.ContainsFunc(issues, func(i Issue) bool { return strings.Contains(i.Message, "报告用章") }) ||
		!slices.ContainsFunc(issues, func(i Issue) bool { return strings.Contains(i.Message, "AI 未完成规则核验：备案证明") }) {
		t.Fatalf("仅应保留真实未执行的备案证明：%+v", issues)
	}
	for i := range coverage.RuleExecutions {
		if coverage.RuleExecutions[i].RuleID == "filing_certificate" {
			coverage.RuleExecutions[i].Status = "not_applicable"
		}
	}
	checks[1].Status = "not_applicable"
	issues = PublishTerminalAuditIssues(checks, coverage, []Document{word})
	if len(issues) != 0 || len(coverage.Gaps) != 0 || coverage.Status != "complete" {
		t.Fatalf("已不适用的规则不应留下无出处待核：%+v %+v", issues, coverage.Gaps)
	}
}

// TestTerminalSemanticPassClosesOnlyTitlePlaceholder 用途 验证有效语义通过只吸收当前对象的章节标题占位。
// 参数 t 为测试上下文。
// 返回值 无。
func TestTerminalSemanticPassClosesOnlyTitlePlaceholder(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", ScopeID: "one",
		Lines: wordLines([]string{"（四）承载数据", "数据存储于本地机房数据库", "外部备份位置尚待确认"})}
	other := doc
	other.ScopeID = "two"
	const key = "report_data_storage_location"
	coverage := &Coverage{Subchecks: []AuditSubcheck{{RuleID: "carried_data", Key: key, Status: "checked",
		Title: "承载数据存储位置", ScopeKey: fieldSubcheckScope(doc, ""), Evidence: []Evidence{anchoredFilingLine(doc, doc.Lines[1])}}}}
	for _, target := range []Document{doc, other} {
		coverage.recordGap(CoverageGap{AttachmentID: target.AttachmentID, FileName: target.FileName, ScopeID: target.ScopeID,
			Location: target.Lines[0].Location, Kind: GapKindFieldUnverified, SubcheckRuleID: "carried_data", SubcheckKey: key,
			SubcheckScopeKey: fieldSubcheckScope(target, target.Lines[0].Location),
			Reason:           "承载数据存储位置待人工核验"})
	}
	coverage.recordGap(CoverageGap{AttachmentID: doc.AttachmentID, FileName: doc.FileName, ScopeID: doc.ScopeID,
		Location: doc.Lines[2].Location, Kind: GapKindFieldUnverified, SubcheckRuleID: "carried_data", SubcheckKey: key,
		Reason: "外部备份位置尚待确认"})
	coverage.Subchecks = append(coverage.Subchecks, AuditSubcheck{RuleID: "carried_data", Key: key,
		Status: "insufficient_evidence", Message: "承载数据存储位置待人工核验",
		target:   doc.evidenceAt(doc.Lines[0].Location, ""),
		ScopeKey: fieldSubcheckScope(doc, doc.Lines[0].Location)})
	issues := PublishTerminalAuditIssues(nil, coverage, []Document{doc, other})
	if len(coverage.Subchecks) != 1 || len(coverage.Gaps) != 2 || len(issues) != 2 || coverage.Gaps[0].ScopeID != other.ScopeID ||
		coverage.Gaps[1].Location != doc.Lines[2].Location {
		t.Fatalf("应保留其他对象和实际未决位置：%+v %+v", coverage.Gaps, issues)
	}
}

// TestTerminalCoverageRequiresAcceptedSemanticEvidence 用途 验证仅实际验收的原件回执可结清章节标题。
// 参数 t 为测试上下文。
// 返回值 无。
func TestTerminalCoverageRequiresAcceptedSemanticEvidence(t *testing.T) {
	for _, tc := range []struct {
		rule, key, title, body string
	}{
		{"assets", "form_report_technology_usage", "（二）定级对象构成", "本系统独立部署，未采用新技术"},
		{"protection_level", "business_impact_reason", "（三）业务信息受到破坏时的侵害程度", "档案外泄会造成严重损害"},
		{"carried_data", "report_data_storage_location", "（四）承载数据", "数据存储于本地机房数据库"},
		{"carried_data", "report_data_responsibility", "（四）承载数据", "信息管理部负责数据安全"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx",
				Lines: wordLines([]string{tc.title, tc.body})}
			ref := anchoredFilingLine(doc, doc.Lines[1])
			const placeholder = "请核对原件是否明确记载本检查项所需内容。"
			gap := CoverageGap{Kind: GapKindModelIncomplete, AttachmentID: doc.AttachmentID,
				FileName: doc.FileName, Location: doc.Lines[0].Location, SubcheckRuleID: tc.rule,
				SubcheckKey: tc.key, Reason: placeholder}
			for _, status := range []string{"insufficient_evidence", "checked"} {
				coverage := &Coverage{Status: "partial", Gaps: []CoverageGap{gap},
					Subchecks: []AuditSubcheck{{RuleID: tc.rule, Key: tc.key,
						Status: status, Evidence: []Evidence{ref}}}}
				settleTerminalCoverage(coverage, nil, []Document{doc})
				if (len(coverage.Gaps) == 0) != (status == "checked") {
					t.Fatalf("回执为 %s 时占位结清状态错误：%+v", status, coverage.Gaps)
				}
			}
		})
	}
}
