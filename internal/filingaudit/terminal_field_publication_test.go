package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestTerminalCreditMergesOnlyCurrentDirectoryDifference 用途 验证对账使用同值格和同一对来源值。
// 参数 t 为同一备案表及含其他名录值、佐证范围和独立事实的测试上下文。
// 返回值 无。
func TestTerminalCreditMergesOnlyCurrentDirectoryDifference(t *testing.T) {
	const actual = "913000000000000001"
	const directory = "913000000000000002"
	const another = "913000000000000003"
	doc := identityWordFixture(t, [][]string{
		{"01", "单位名称", "合成测试单位"},
		{"02", "统一社会信用代码", actual},
	}, "合成系统")
	plan := planIdentitySubchecks([]Document{doc}, Unit{Name: "合成测试单位", Code: directory})
	credit := identityReceipt(t, plan, unitCreditField, "issue_found")
	name := identityReceipt(t, plan, filingUnitNameSpec.key, "checked")
	proof := credit.Evidence[0]
	contextRef := name.Evidence[0]
	rewrite := "表一 02 统一社会信用代码填“" + actual + "”，与名录中合成测试单位的代码“" + directory +
		"”不一致，需核实哪一方为法人真实代码。"
	mixed := "签章位置待核，" + rewrite
	other := proof
	other.ScopeID = "另一个资质材料范围"
	checks := []Result{{RuleID: UnitInformationRuleID, Status: "fail",
		Message: rewrite + "\n" + mixed, Evidence: []Evidence{proof, contextRef},
		findings: []reviewFinding{
			{Kind: "defect", Source: "deepseek", Field: unitCreditField, Text: rewrite, Evidence: []Evidence{other}},
			{Kind: "defect", Source: "deepseek", Field: unitCreditField,
				Text: strings.ReplaceAll(rewrite, directory, another), Evidence: []Evidence{proof}},
			{Kind: "defect", Source: "deepseek", Field: unitCreditField, Text: rewrite, Evidence: []Evidence{proof}},
			{Kind: "defect", Source: "human", Field: unitCreditField, Text: rewrite, Evidence: []Evidence{proof}},
			{Kind: "defect", Source: "local_rules", Field: unitCreditField, Text: credit.Message, Evidence: []Evidence{proof}},
			{Kind: "pending", Source: "deepseek", Field: unitCreditField, Text: rewrite, Evidence: []Evidence{proof}},
		}}}
	coverage := &Coverage{Status: "complete", Subchecks: plan}
	for range 2 {
		ReconcileTerminalAuditSummary(checks, coverage, []Document{doc})
	}
	got := checks[0]
	if !strings.Contains(got.Message, mixed) || len(protectionMessageLines(got.Message)) != 2 || len(got.findings) != 4 ||
		!slices.ContainsFunc(got.findings, func(f reviewFinding) bool {
			return f.Source == "local_rules" && f.Field == unitCreditField && strings.Contains(f.Text, directory)
		}) ||
		!slices.ContainsFunc(got.findings, func(f reviewFinding) bool { return strings.Contains(f.Text, another) }) ||
		!slices.ContainsFunc(got.findings, func(f reviewFinding) bool { return f.Source == "human" }) ||
		!slices.ContainsFunc(got.findings, func(f reviewFinding) bool { return slices.Contains(f.Evidence, other) }) {
		t.Fatalf("只应归并同一目录差异，独立事实、范围和人工意见应保留: %+v", got)
	}
}

// TestTerminalR14RespectsIndependentEvidenceAndCoverage 用途 验证最终等级字段结清后仍保留其他执行和业务缺口。
// 参数 t 为同对象与引用丢失或范围错误的测试上下文。
// 返回值 无。
func TestTerminalR14RespectsIndependentEvidenceAndCoverage(t *testing.T) {
	const absence = "报告 R14 最终等级值未从当前引文检出，无法判断与表一 14 的第二级=1 相符。"
	const missingR12 = "R12 系统服务等级论证依据仍待核。"
	f, r := filingCurrentCountLevelFixtures("测试业务系统", "第二级", "1个", "0个")
	docs := []Document{f, r}
	plan := PlanAuditSubchecks(docs, Unit{})
	for _, scenario := range []struct {
		name      string
		change    func(*AuditSubcheck)
		wantClean bool
	}{
		{"有效双侧回执", func(*AuditSubcheck) {}, true},
		{"其他报告范围", func(r *AuditSubcheck) { r.Evidence[2].ScopeID = "不同报告范围" }, false},
		{"有冲突的第二个等级", func(r *AuditSubcheck) { r.Evidence[2].Quote = "第三级" }, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			receipts := slices.Clone(plan)
			for i := range receipts {
				if receipts[i].Key == filingCurrentReportLevelField {
					receipts[i].Evidence = slices.Clone(receipts[i].Evidence)
					scenario.change(&receipts[i])
				}
			}
			coverage := &Coverage{Status: "partial", Subchecks: receipts,
				Gaps: []CoverageGap{{Location: "跨材料比对", Reason: "定级对象编号仍有独立技术缺项"}}}
			checks := []Result{{RuleID: "object_number", Status: "manual",
				Message: absence + "\n" + missingR12, Evidence: []Evidence{
					f.evidenceAt(f.Lines[1].Location, f.Lines[1].Text),
				}}}
			ReconcileTerminalAuditSummary(checks, coverage, docs)
			check := checks[0]
			if strings.Contains(check.Message, "未从当前引文检出") == scenario.wantClean ||
				!strings.Contains(check.Message, missingR12) || check.Status != "manual" ||
				len(coverage.Gaps) != 1 || coverage.Status != "partial" {
				t.Fatalf("不应覆盖其他范围或尚未完成的核验: %+v", check)
			}
		})
	}
}
