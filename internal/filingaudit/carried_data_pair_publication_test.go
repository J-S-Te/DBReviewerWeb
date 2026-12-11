package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestCarriedDataPairPublication 用途 验证双边一致性结论引用实际值并区分部署与数据存储。
// 参数 t 为合成表六及包含多云配置和承载数据章节的报告测试上下文。
// 返回值 无。
func TestCarriedDataPairPublication(t *testing.T) {
	filing := legacyTextFilingFixture(legacyTextParagraphs())
	doc := Document{Kind: report, AttachmentID: "report", FileName: "定级报告.docx", Lines: wordLines([]string{
		"（二）定级对象构成",
		"本系统云计算部署模式为其他（公有云+政务云）；公有云基本情况：甲平台；政务云基本情况：乙平台。",
		"（四）承载数据",
		"本系统承载的数据主要包括调查问卷、录音文件。上述数据均属于一般数据。与外部统计系统通过接口交换调查问卷。",
	})}
	docs := []Document{filing, doc}
	spec := checkpointRegistration{"carried_data", filingReportDataPair, aiSemantic, bundleE, onPairedObject, "R04"}
	job := semanticJob{compact: true, owner: "test-object", docs: docs, checks: []checkpointRegistration{spec}}
	for _, doc := range docs {
		job.sources = append(job.sources, (&DeepSeek{}).semanticSources(doc, job.owner)...)
	}
	job.sources = compactSemanticSources(job.sources, job)
	if !slices.ContainsFunc(job.sources, func(src preparedSource) bool {
		return src.Ref.AttachmentID == doc.AttachmentID && src.Ref.Location == "第 2 段" &&
			strings.Contains(src.Prompt.Text, "乙平台")
	}) {
		t.Fatal("语义包应能联读 R02 多云平台名称和部署类型")
	}
	got := semanticJobReceipts(job, semanticReply{PassedCodes: []string{filingReportDataPair}})[0]
	if got.result.Status != "manual" || !strings.Contains(got.result.Message, "报告 R04 缺少可定位的数据存储位置") ||
		strings.Contains(got.result.Message, "报告 R04 缺少可定位的拟定数据级别") ||
		strings.Contains(got.result.Message, "报告 R04 缺少可定位的对外流转对象及方式") ||
		!strings.Contains(got.result.Message, "部署模式包含公有云、政务云") {
		t.Fatalf("待核内容必须说明真实缺口：%+v", got.result)
	}
	for _, match := range []struct{ attachment, text string }{
		{filing.AttachmentID, "合成政务云"}, {doc.AttachmentID, "调查问卷"},
	} {
		if !slices.ContainsFunc(got.result.Evidence, func(ref Evidence) bool {
			return ref.AttachmentID == match.attachment && strings.Contains(ref.Quote, match.text)
		}) {
			t.Fatalf("待核缺少实际值证据：%s", match.text)
		}
	}
	coverage := &Coverage{}
	recordSemanticManualGap(coverage, job, got)
	issues := []Issue{{ID: "responsibility", RuleID: spec.RuleID, CheckKey: reportDataResponsibilityField,
		Kind: "pending", Status: "pending", Source: "deepseek", Message: "请核实负责数据安全管理的部门"}}
	cards := BuildAuditConclusions(coverage, issues, docs...)
	for key, title := range map[string]string{filingReportDataPair: "表六与报告 R04 数据填报一致性",
		reportDataResponsibilityField: "数据安全管理部门及分工"} {
		if !slices.ContainsFunc(cards, func(card AuditConclusion) bool {
			return card.CheckKey == key && card.Title == title
		}) {
			t.Fatalf("%s 卡片应展示检查项名称，实际 %+v", key, cards)
		}
	}
}

// TestTableSixCountCardUsesRepresentativeLocations 用途 验证长清单卡只展示题签和数量依据。
// 参数 t 为含表一数量栏和多张表六的卡片上下文。
// 返回值 无。
func TestTableSixCountCardUsesRepresentativeLocations(t *testing.T) {
	filing := Document{AttachmentID: "form", FileName: "备案表.docx"}
	refs := []Evidence{
		filing.evidenceAt("第 25 段", "本次备案定级对象数量：1个"),
		filing.evidenceAt("第 30 段", "表六（1/3）数据摸底调查表"),
		filing.evidenceAt("第 31 段", "分类甲"),
		filing.evidenceAt("第 51 段", "分类乙"),
		filing.evidenceAt("第 71 段", "分类丙"),
	}
	item := AuditConclusion{CheckKey: "filing_table_6_count", Evidence: refs}
	preview := buildConclusionCitationPreview(item, conclusionSourceIndex{})
	if preview == nil || !slices.Equal(preview.Evidence, refs[:2]) || len(item.Evidence) != 5 {
		t.Fatalf("卡片应只显示代表位置，保留完整证据：%+v", preview)
	}
}

// TestBundleDVerifiedCausalEvidenceSettlesHeading 用途 验证可复核的因果通过只结清本报告的无引文占位。
// 参数 t 为同一个检查点在两份报告中分别存在覆盖缺口的测试上下文。
// 返回值 无。
func TestBundleDVerifiedCausalEvidenceSettlesHeading(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: wordLines([]string{
		"2、业务信息受到破坏时所侵害客体的确定",
		"所侵害的客体是社会秩序、公共利益。",
		"如果申请材料被篡改，将导致正常业务办理程序出现混乱。",
		"3、业务信息受到破坏时对侵害客体的侵害程度的确定",
		"上述结果的程度表现为一般损害。",
	})}
	other := doc
	other.AttachmentID = "other"
	spec := checkpointRegistration{"protection_level", "business_impact_reason", aiSemantic, bundleD, onReport, "R08-03"}
	job := semanticJob{compact: true, owner: "test-object", docs: []Document{doc}, checks: []checkpointRegistration{spec}}
	job.sources = (&DeepSeek{}).semanticSources(doc, job.owner)
	var slots causalEvidenceSlots
	for _, source := range job.sources {
		citation := aiCitation{SourceID: source.Prompt.ID, Quote: source.Prompt.Text}
		switch source.Ref.Location {
		case "第 3 段":
			slots.Subject, slots.Consequence = citation, citation
		case "第 5 段":
			slots.Degree = citation
		}
	}
	reply := semanticReply{Checks: map[string]semanticModelItem{
		spec.CheckpointID: {aiItem: aiItem{Status: "pass", Causal: &slots}},
	}}
	got := semanticJobReceipts(job, reply)[0]
	if got.result.Status != "pass" || len(got.result.Evidence) != 3 ||
		got.result.Evidence[0].Location != "第 2 段" {
		t.Fatalf("错误槽位应按独立原文重建可核验的因果结论：%+v", got.result)
	}
	coverage := &Coverage{}
	for _, material := range []Document{doc, other} {
		coverage.Gaps = append(coverage.Gaps, CoverageGap{
			Kind: GapKindFieldUnverified, Reason: "请核对原件是否明确记载本检查项所需内容。",
			AttachmentID: material.AttachmentID, FileName: material.FileName, Location: "第 4 段",
			SubcheckRuleID: spec.RuleID, SubcheckKey: spec.CheckpointID,
		})
	}
	recordSemanticPass(coverage, job, got)
	settleTerminalCoverage(coverage, nil, []Document{doc, other})
	if len(coverage.Gaps) != 1 || coverage.Gaps[0].AttachmentID != other.AttachmentID {
		t.Fatalf("不得清除未核对报告的占位：%+v", coverage.Gaps)
	}
}
