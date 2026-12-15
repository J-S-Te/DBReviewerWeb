package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSemanticManualLabelKeepsOriginals 用途 验证待核项中的中文标签不覆盖检查点和父级证据。
// 参数 t 为回包解析、核验、归并和待核分类的测试上下文。
// 返回值 无，实际引文、具体意见或材料待核去向丢失时失败。
func TestSemanticManualLabelKeepsOriginals(t *testing.T) {
	filing := Document{Kind: form, AttachmentID: "f", FileName: "备案表.docx", Lines: wordLines([]string{
		"表一（ / ）单位基本情况", "13 所属行业", "公共服务", "其他行业说明",
	})}
	filing.Lines[1].FormRow = fixtureFormRow(filing, 1, 1, 2)
	filing.Lines[1].FormRow.Cells[1].End = 4
	rep := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx", Lines: wordLines([]string{
		"R02 定级对象描述", "R02-02 物理环境", "系统在园区机房运行。", "信息部负责现场巡查。",
	})}
	for _, tc := range []struct {
		doc         Document
		spec        checkpointRegistration
		label, note string
	}{
		{filing, checkpointRegistration{UnitInformationRuleID, "filing_industry_identity",
			aiSemantic, bundleA, onBoundUnit, ""}, "单位所属行业", "请核实所选行业与单位名录是否一致。"},
		{rep, checkpointRegistration{"assets", "report_physical_environment",
			aiSemantic, bundleB, onReport, "R02-02"}, "部署环境", "请核实网络管理职责归属。"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			job := semanticJob{compact: true, owner: "owner", docs: []Document{tc.doc},
				bundle: tc.spec.Bundle, checks: []checkpointRegistration{tc.spec}}
			job.sources = (&DeepSeek{productionSemantic: true}).semanticSources(tc.doc, job.owner)
			key := tc.spec.CheckpointID
			reply := manualLabelReply(t, job, tc.label, tc.note)
			outcome := semanticOutcome{receipts: semanticJobReceipts(job, reply)}
			coverage := &Coverage{Status: "complete"}
			results, err := reconcileSemanticJobs([]semanticJob{job}, []semanticOutcome{outcome}, coverage, true)
			if err != nil || len(results) != 1 || results[0].Status != "manual" || len(results[0].findings) != 0 {
				t.Fatalf("待核不得升级为通过或缺陷，结果 %+v，错误 %v", results, err)
			}
			coverage.Conclusions = BuildAuditConclusions(coverage, nil, tc.doc)
			if coverage.classifyReviewGaps() || len(coverage.Gaps) != 1 ||
				coverage.Gaps[0].ReviewKind != "material" ||
				len(coverage.Conclusions) != 1 || coverage.Conclusions[0].ReviewKind != "material" {
				t.Fatalf("有证据的待核应交人工复核，缺口 %+v，结论 %+v", coverage.Gaps, coverage.Conclusions)
			}
			card := coverage.Conclusions[0]
			if card.Conclusion != "pending" || card.CheckKey != key || !strings.Contains(card.Reason, tc.note) ||
				len(card.Evidence) != 2 || card.Evidence[0].Quote != tc.doc.Lines[2].Text ||
				card.Evidence[1].Quote != tc.doc.Lines[3].Text {
				t.Fatalf("未保留当前检查点的待核说明与两处实填原文，结论 %+v", card)
			}
		})
	}
}

// manualLabelReply 用途 构造有父级引文的紧凑回包，检验显式待核优先于同项通过码。
// 参数 t 为测试上下文，job 为单项审核计划，label 和 note 分别为中文标签与待核意见。
// 返回值 从紧凑 JSON 协议解码的语义回包，格式错误时中止测试。
func manualLabelReply(t *testing.T, job semanticJob, label, note string) semanticReply {
	t.Helper()
	key := job.checks[0].CheckpointID
	var quotes []semanticQuote
	for _, src := range job.sources[2:] {
		quotes = append(quotes, semanticQuote{BlockID: src.Prompt.ID, ExactQuote: src.Prompt.Text})
	}
	raw, err := json.Marshal(map[string]any{"passed_codes": []string{key},
		"checks": map[string]any{key: map[string]any{
			"status": "manual", "evidence": quotes,
			"findings": []any{map[string]any{
				"kind": "pending", "checkKey": key, "field": label, "description": note,
			}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	reply, ok := readSemanticBundleReply(raw, job)
	if !ok {
		t.Fatal("应能读取完整的待核回包")
	}
	return reply
}

// TestSemanticManualLabelRejectsConflicts 用途 验证中文标签不能替代检查点编号或突破引文范围。
// 参数 t 为检查点归属、结论类型和证据边界的测试上下文。
// 返回值 无，未核实的模型说明被采信或改变审核结论时失败。
func TestSemanticManualLabelRejectsConflicts(t *testing.T) {
	const key = "report_duty_division"
	const note = "请核实部门之间的职责边界。"
	doc := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx", Lines: wordLines([]string{
		"R01 责任主体", "信息中心负责项目建设。", "R05 安全责任", "R05-02 责任人和分工", "运维科负责日常巡检。",
	})}
	job := semanticJob{compact: true, owner: "owner", docs: []Document{doc}, bundle: bundleA,
		checks: []checkpointRegistration{{"responsible_entity", key, aiSemantic, bundleA, onReport, "R05-02"}}}
	model := &DeepSeek{productionSemantic: true}
	other := doc
	other.AttachmentID = "foreign"
	foreign := model.semanticSources(other, "other")[4]
	job.sources = append(model.semanticSources(doc, job.owner), foreign)
	quote := func(src preparedSource) []aiCitation {
		return []aiCitation{{SourceID: src.Prompt.ID, Quote: src.Prompt.Text}}
	}
	fake := []aiCitation{{SourceID: job.sources[4].Prompt.ID, Quote: "原文没有记载的职责"}}
	for _, tc := range []struct {
		name   string
		change func(*aiItem)
	}{
		{"父规则冲突", func(item *aiItem) { item.RuleID = "assets" }},
		{"父检查点冲突", func(item *aiItem) { item.CheckKey = "report_duty_unit" }},
		{"子检查点冲突", func(item *aiItem) { item.Findings[0].CheckKey = "report_duty_unit" }},
		{"子检查点缺失", func(item *aiItem) { item.Findings[0].CheckKey = "" }},
		{"其他字段编号", func(item *aiItem) { item.Findings[0].Field = "report_duty_unit" }},
		{"字段夹带编号", func(item *aiItem) { item.Findings[0].Field = "分工 report_duty_unit" }},
		{"报告章节冲突", func(item *aiItem) { item.Findings[0].Code = "R01" }},
		{"其他章节原文", func(item *aiItem) { item.Evidence = quote(job.sources[1]) }},
		{"其他对象原文", func(item *aiItem) { item.Evidence = quote(foreign) }},
		{"父引文伪造", func(item *aiItem) { item.Evidence = fake }},
		{"子引文伪造不回退", func(item *aiItem) { item.Findings[0].Evidence = fake }},
		{"以待核申请通过", func(item *aiItem) { item.Status = "pass" }},
		{"以待核申报缺陷", func(item *aiItem) { item.Findings[0].Kind = "defect" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := aiItem{RuleID: "responsible_entity", CheckKey: key, Status: "manual",
				Evidence: quote(job.sources[4]), Findings: []aiFinding{
					{CheckKey: key, Field: "职责分工", Kind: "pending", Text: note},
				}}
			tc.change(&item)
			result := semanticJudgment(job.checks[0], item, job, indexPreparedSources(job.sources))
			if result.Status != "manual" || len(result.Evidence) != 0 || strings.Contains(result.Message, note) {
				t.Fatalf("不得采信冲突或无据意见，结果 %+v", result)
			}
		})
	}
}
