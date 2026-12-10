package filingaudit

import (
	"strings"
	"testing"
)

// TestMathMatrixWithoutGrayShadingDoesNotTraverseCells 用途 验证无灰色选中格时只报一条人工待核而不再遍历全表。
func TestMathMatrixWithoutGrayShadingDoesNotTraverseCells(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: []Line{
		{Location: "第 1 段", Text: "R14 定级结论"},
		{Location: "第 2 段", Text: "第二级", Matrix: &matrixCell{Table: 1, X: 0, Y: 0}},
		{Location: "第 3 段", Text: "第三级", Matrix: &matrixCell{Table: 1, X: 1, Y: 1}},
	}}
	issues := mathMatrixIssues([]Document{doc})
	if len(issues) != 1 || issues[0].Status != "pending" ||
		!strings.Contains(issues[0].Message, "未检测到矩阵选中底纹") {
		t.Fatalf("无底纹选中格不得遍历全表：%+v", issues)
	}
}

// TestMathTimeCommissionBeforeFilingIsValid 用途 验证投运早于填表 8 年属于合法区间，不产生时间倒挂缺陷。
func TestMathTimeCommissionBeforeFilingIsValid(t *testing.T) {
	nodes := []TimeNode{
		{Event: "投运", Days: 17671, Location: "第 23 段"},
		{Event: "填表", Days: 20728, Location: "第 22 段"},
	}
	constraints := []TimeConstraint{{FromEvent: "投运", ToEvent: "填表", MinDays: 0, MaxDays: 36500,
		RuleDesc: "投运日期不得晚于填表日期"}}
	if issues := EvaluateTimeGraph(nodes, constraints); len(issues) != 0 {
		t.Fatalf("投运早于填表不应报时间缺陷：%+v", issues)
	}
}

// TestDynamicTargetTopologySuppressesUnapprovedGap 用途 验证已提取的拓扑目标图不再报缺少静态批准区域。
func TestDynamicTargetTopologySuppressesUnapprovedGap(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx",
		TargetImages: []Image{{Topology: true, Location: "第 10 段 · 内嵌图像 image1.png"}}}
	if !hasApprovedTopologyAt(doc, "第 10 段") {
		t.Fatal("动态拓扑目标图应被视为本次已授权视觉区域")
	}
}

// TestConclusionFactDeduplicationKeepsOneFactWithMergedSources 用途 验证同一规则、位置和核心字段的重复结论只保留一条。
func TestConclusionFactDeduplicationKeepsOneFactWithMergedSources(t *testing.T) {
	items := []AuditConclusion{
		{RuleIDs: []string{"system_information"}, CheckKey: "math_entity_alignment:system_name",
			Title: "本地数学前置核查", Conclusion: "defect", Reason: "系统名称前后不一致。",
			Sources: []string{"本地数学前置核查"}, Evidence: []Evidence{{Location: "第 2 段", Quote: "衢州市馆室一体化系统"}}},
		{RuleIDs: []string{"system_information"}, CheckKey: "report_system_name_consistency",
			Title: "系统信息", Conclusion: "defect", Reason: "系统名称前后不一致。",
			Sources: []string{"子项回执"}, Evidence: []Evidence{{Location: "第 2 段", Quote: "台州市馆室一体化系统"}}},
	}
	got := deduplicateConclusionsByFact(items)
	if len(got) != 1 || !slicesContains(got[0].Sources, "本地数学前置核查") ||
		!slicesContains(got[0].Sources, "子项回执") {
		t.Fatalf("同一事实应合并来源：%+v", got)
	}
}

func slicesContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// TestBuildMathPrefilterTimeDirection 用途 验证生产接线构造的投运/填表约束方向正确。
func TestBuildMathPrefilterTimeDirection(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "form", FileName: "备案表.docx", Lines: []Line{
		{Location: "第 1 段", Text: "定级日期：2020-01-01"},
		{Location: "第 2 段", Text: "填表日期：2026-10-13"},
		{Location: "第 3 段", Text: "投入运行日期：2018-05-20"},
	}}
	results := BuildMathPrefilter([]Document{doc}, nil)
	for _, issue := range results.Issues {
		if strings.Contains(issue.CheckKey, "time_violation") {
			t.Fatalf("投运早于填表被错误判为倒挂：%+v", issue)
		}
	}
}
