package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestReportDataResponsibilityRetainsTheUnitProof 用途 验证误引表六时仍能发布报告明确声明的单位责任。
// 参数 t 为隔离回执验收测试上下文。
// 返回值 无。
func TestReportDataResponsibilityRetainsTheUnitProof(t *testing.T) {
	const key = "report_data_responsibility"
	const declaration = "合成公共服务单位为该定级对象的定级责任单位，承担定级对象的网络安全和数据安全保护责任"
	doc := Document{Kind: report, AttachmentID: "report", FileName: "合成报告.docx", Lines: wordLines([]string{
		"（一）责任主体", "综合管理部是该系统安全主管部门，" + declaration + "。",
		"（四）承载数据", "本系统处理订单数据。", "（五）安全责任", "日常网络安全工作由综合管理部负责落实。",
	})}
	filing := Document{Kind: form, AttachmentID: "filing", FileName: "合成备案表.docx"}
	job := semanticJob{compact: true, owner: "object", docs: []Document{filing, doc},
		checks: []checkpointRegistration{{RuleID: "carried_data", CheckpointID: key, Mode: aiExtract,
			Bundle: bundleE, Trigger: onReport, ReportCheck: "R04-04"}}}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	job.sources = append(model.semanticSources(doc, job.owner), preparedSource{
		Prompt: promptSource{ID: "filing-f06", Category: form, Text: "综合管理部负责数据安全管理",
			Metadata: &sourceMetadata{ObjectID: job.owner, DocType: form, SectionCode: "F06"}},
		Ref: filing.evidenceAt("第 20 段", ""), proof: &proofSections{doc: filing}})
	wrong := json.RawMessage(`{"block_id":"filing-f06","exact_quote":"综合管理部负责数据安全管理","extracted_value":"综合管理部","role_verified":true}`)
	got := semanticJobReceipts(job, semanticReply{Facts: map[string][]json.RawMessage{key: {wrong}}})[0]
	if got.absent || got.result.Status != "manual" || len(got.result.Evidence) != 1 ||
		got.result.Evidence[0].Location != doc.Lines[1].Location ||
		got.result.Evidence[0].Quote != declaration ||
		!strings.Contains(got.result.Message, "合成公共服务单位") || !strings.Contains(got.result.Message, "部门及分工") {
		t.Fatalf("应保留报告的单位级责任与待核部门分工：%+v", got.result)
	}
	coverage := &Coverage{}
	checks, err := reconcileSemanticJobs([]semanticJob{job}, []semanticOutcome{{receipts: []semanticReceipt{got}}}, coverage, true)
	if err != nil {
		t.Fatal(err)
	}
	issues := PublishTerminalAuditIssues(checks, coverage, job.docs)
	conclusions := BuildAuditConclusionsWithResults(coverage, issues, checks, job.docs...)
	if !slices.ContainsFunc(conclusions, func(card AuditConclusion) bool {
		return card.CheckKey == key && card.Conclusion == "pending" && slices.ContainsFunc(card.Evidence, func(ref Evidence) bool {
			return ref.AttachmentID == doc.AttachmentID && ref.Location == doc.Lines[1].Location && ref.Quote == declaration
		})
	}) {
		t.Fatal("终审卡必须保留实际责任原文")
	}
	unitOnly := declaration
	src := preparedSource{proof: &proofSections{doc: doc}}
	if semanticFactRole(key, "合成公共服务单位", Evidence{Quote: unitOnly}, src, true) {
		t.Fatal("定级责任单位不能充当已验收的数据管理部门")
	}
	if !semanticFactRole(key, "数据管理处", Evidence{Quote: "数据管理处负责本系统的数据安全管理"}, src, true) {
		t.Fatal("报告实际明确给出的部门和职责仍应正常通过")
	}

}
