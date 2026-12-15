package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestSignedReportDateSpacing 用途 验证实填表三日期与报告署名后的日期可保留原文比对。
// 参数 t 为日期格式、来源及核验职责的回归上下文。
// 返回值 无，未署名和非法日期不能据此确认为落款或误报双缺失。
func TestSignedReportDateSpacing(t *testing.T) {
	for _, raw := range []string{"2024年 2月 9日", "2024 年　2　月　 9 日"} {
		left := goldenForm("27001", "甲业务系统", "第二级", [4]string{"1", "0", "0", "0"})
		left.Lines = append(left.Lines,
			Line{Location: "第 23 段", Text: "定级时间", Structure: &wordLocation{Table: 3, Row: 4, Column: 1}},
			Line{Location: "第 24 段", Text: raw, Structure: &wordLocation{Table: 3, Row: 4, Column: 2}},
		)
		right := Document{Kind: report, AttachmentID: "report", FileName: "合成定级报告.docx",
			Lines: wordLines([]string{"定级对象名称：甲业务系统", "对象编号：27001",
				"R14 定级结论", "定级结论为第二级。", "合成单位（盖章）", raw})}
		coverage, issues := InitialPreparedAuditReview([]Document{left, right}, nil)
		if !slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
			return check.Key == "core_classification_date" && check.Status == "checked" &&
				strings.Contains(check.Message, "落款") && len(check.Evidence) == 2 &&
				check.Evidence[0].WordAnchor.Column == 2 && check.Evidence[0].Quote == raw &&
				check.Evidence[1].WordAnchor.Paragraph == 6 && check.Evidence[1].Quote == raw
		}) || slices.ContainsFunc(issues, func(issue Issue) bool { return issue.RuleID == "classification_date" }) {
			t.Errorf("实际落款 %q 应在首版保留表三实填格与报告日期段", raw)
		}
		gates := &Coverage{}
		matrix := semanticCoreMatrixWithDatePolicy(semanticObject{documents: []Document{left, right}}, true)
		checks := applySemanticCoreMatrix(nil, matrix, gates)
		AttachUnlocatedDefectGaps(EnforceCoverageGapState(checks, gates), gates)
		if slices.ContainsFunc(gates.Gaps, func(gap CoverageGap) bool {
			return gap.SubcheckRuleID == "classification_date" && gap.Reason == unlocatedDefectGapReason
		}) {
			t.Error("已核实落款与表三日期不应产生模型引文未定位的伪缺陷")
		}
		check, missing := semanticMissingReportDates(right)
		if !missing || !strings.HasPrefix(check.Message, missingClassificationDatePrefix+"2024-02-09") ||
			len(coreClassificationDates(right)) != 0 {
			t.Errorf("独立日期核验须区分落款和定级时间：%+v", check)
		}
		right.Lines[4].Text = "单位（盖章）"
		if _, absent := semanticMissingReportDates(right); absent || len(semanticReportSignatureDates(right)) != 0 {
			t.Error("无署名的独立日期应待核")
		}
		right.Lines[4].Text, right.Lines[5].Text = "合成单位（盖章）", "2023年　2月 29日"
		if _, absent := semanticMissingReportDates(right); absent || len(semanticReportSignatureDates(right)) != 0 {
			t.Error("非法闰日应待核")
		}
	}
}

// TestImpactPriorityAndMatrix 用途 验证双客体的明确取舍、损害结论和矩阵须一致。
// 参数 t 为业务信息及系统服务两份论证的回归上下文。
// 返回值 无，正文、后果、优先声明或着色缺失及矛盾时不能结清。
func TestImpactPriorityAndMatrix(t *testing.T) {
	const priority = "根据《定级指南》的要求，出现上述两个侵害客体时，优先考虑社会秩序、公共利益，另外一个不做考虑。"
	const conclusion = "上述结果的程度表现为一般损害，即对社会秩序、公共利益造成一般损害。"
	const subjects = "所侵害的客体是公民、法人和其他组织的合法权益，同时也侵害社会秩序、公共利益，但不损害国家安全。"
	for i, name := range []string{"业务信息", "系统服务"} {
		spec := checkpointRegistration{RuleID: "protection_level",
			CheckpointID: []string{"business_impact_reason", "service_impact_reason"}[i],
			ReportCheck:  []string{"R08-03", "R12-02"}[i]}
		doc := Document{Kind: report, AttachmentID: "report", FileName: "合成报告.docx",
			Lines: wordLines([]string{
				"2、" + name + "受到破坏时所侵害客体的确定", subjects,
				[]string{"如果记录受损，可能导致业务办理程序出现混乱。", "如果系统无法使用，导致公众无法正常办理业务。"}[i],
				"3、" + name + "受到破坏时对侵害客体的侵害程度的确定", priority + conclusion,
			})}
		for _, pos := range [][2]int{{0, 2}, {1, 0}, {1, 2}} {
			cell := &matrixCell{Table: i + 1, X: pos[0], Y: pos[1], DirectFill: "A6A6A6"}
			cell.ActualText = matrixFixedText(cell)
			doc.Lines = append(doc.Lines, Line{Text: cell.ActualText, Matrix: cell})
		}
		if i == 0 {
			// 业务后果位于程度章，服务后果位于客体章，两者仍各自归属本分项。
			doc.Lines[2].Text, doc.Lines[3].Text = doc.Lines[3].Text, doc.Lines[2].Text
		} else {
			doc.Lines[4].Text = priority + "上述结果的程度表现为：出现一定范围的社会不良影响，即对社会秩序、公共利益造成一般损害。"
		}
		receipt, ok := localSemanticReceipt(spec, semanticObject{documents: []Document{doc}})
		refs := receipt.result.Evidence
		if !ok || receipt.result.Status != "pass" || len(refs) != 3 ||
			refs[0].Location != "第 2 段" || !strings.Contains(refs[0].Quote, "公共利益") ||
			refs[1].Location != "第 5 段" || !strings.Contains(refs[1].Quote, "优先考虑") ||
			refs[2].Location != []string{"第 4 段", "第 3 段"}[i] {
			t.Errorf("%s 应保留客体、取舍及程度、后果三处真实依据：%+v", name, refs)
		}
		verifyCausalMatrixReceipt(t, doc, spec, "pass")
		if i == 1 {
			doc.Lines[0].Text, doc.Lines[3].Text = "R11 客体", "R12 程度"
			if got := localCausalEvidence(doc, spec); len(got) != 3 {
				t.Error("相同报告明确标章时也应核实取舍与矩阵")
			}
		}
		for _, invalid := range []string{
			conclusion,
			"不优先考虑社会秩序、公共利益。" + conclusion,
			"示例：" + priority + conclusion,
			priority + "即对公民、法人和其他组织的合法权益造成一般损害。",
			priority + "上述结果为一般损害。",
			priority + conclusion + "优先考虑公民、法人和其他组织的合法权益。",
			priority + conclusion + "对社会秩序、公共利益造成严重损害。",
		} {
			doc.Lines[4].Text = invalid
			if got := localCausalEvidence(doc, spec); len(got) != 0 {
				t.Errorf("%s 不能采用歧义结论 %q", name, invalid)
			}
		}
		doc.Lines[4].Text = priority + conclusion
		doc.Lines[1].Text = "所侵害的客体是公民、法人和其他组织的合法权益，但不侵害社会秩序、公共利益。"
		if got := localCausalEvidence(doc, spec); len(got) != 0 {
			t.Errorf("%s 不能优先选取前文明确否定的客体", name)
		}
		doc.Lines[1].Text = subjects
		doc.Lines[7].Matrix.Y = 1
		if got := localCausalEvidence(doc, spec); len(got) != 0 {
			t.Errorf("%s 交叉格不一致仍应待核", name)
		}
		verifyCausalMatrixReceipt(t, doc, spec, "manual")
		doc.Lines = doc.Lines[:5]
		if got := localCausalEvidence(doc, spec); len(got) != 0 {
			t.Errorf("%s 缺少矩阵不能仅凭取舍结清", name)
		}
	}
}

// verifyCausalMatrixReceipt 用途 核验模型直接返回的三条有效引文与矩阵的对应关系。
// 参数 t 为测试上下文，doc 为报告，spec 为分项检查点，want 为预期状态。
// 返回值 无，真实三槽引文仍须服从同一份报告的客体取舍核验。
func verifyCausalMatrixReceipt(t *testing.T, doc Document, spec checkpointRegistration, want string) {
	t.Helper()
	spec.Mode, spec.Trigger = aiSemantic, onReport
	job := semanticJob{owner: "object", docs: []Document{doc}, compact: true,
		checks: []checkpointRegistration{spec}}
	job.sources = (&DeepSeek{}).semanticSources(doc, job.owner)
	var slots causalEvidenceSlots
	for _, source := range job.sources {
		cite := aiCitation{SourceID: source.Prompt.ID, Quote: source.Prompt.Text}
		switch {
		case strings.Contains(cite.Quote, "所侵害的客体是"):
			slots.Subject = cite
		case strings.Contains(cite.Quote, "优先考虑"):
			slots.Degree = cite
		case strings.Contains(cite.Quote, "导致"):
			slots.Consequence = cite
		}
	}
	reply := semanticReply{Checks: map[string]semanticModelItem{spec.CheckpointID: {
		aiItem: aiItem{Status: "pass", Causal: &slots},
	}}}
	if got := semanticJobReceipts(job, reply)[0].result; got.Status != want {
		t.Errorf("%s 模型引文与矩阵核验期望 %s，实际 %s", spec.ReportCheck, want, got.Status)
	}
}
