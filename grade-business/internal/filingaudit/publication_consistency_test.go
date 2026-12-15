package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestReceiptConflictByPhysicalPair 用途 同一对原文的待核不能又被模型记为通过，保留其他对象及其他行。
// 参数 t 为终审回执测试上下文。
// 返回值 无。
func TestReceiptConflictByPhysicalPair(t *testing.T) {
	formRef := Evidence{AttachmentID: "f", Location: "第 20 段", Quote: "☑与本行业其他单位系统连接"}
	reportRef := Evidence{AttachmentID: "r", Location: "第 6 段", Quote: "与其他系统不存在互联情况"}
	local := AuditSubcheck{RuleID: "business_description", Key: interconnectionConsistencyField, Status: "insufficient_evidence", ScopeKey: "form", Message: "互联声明不一致，请核实归属", Evidence: []Evidence{formRef, reportRef}}
	ai := local
	ai.Status, ai.ScopeKey, ai.Message = "checked", "report", "已核对本检查点的原件依据"
	ai.Evidence = []Evidence{reportRef, formRef}
	ai.Evidence[0].Quote = "本业务与其他系统不存在互联情况。"
	other := ai
	other.Evidence = slices.Clone(ai.Evidence)
	other.Evidence[1].ScopeID = "other"
	separate := ai
	separate.Evidence = slices.Clone(ai.Evidence)
	separate.Evidence[0].Location = "第 8 段"
	for _, items := range [][]AuditSubcheck{{ai, other, local, separate}, {local, other, separate, ai}} {
		checks := []Result{{RuleID: local.RuleID, Status: "pass", Evidence: ai.Evidence}}
		coverage := &Coverage{Subchecks: items, RuleExecutions: []RuleExecution{{RuleID: local.RuleID, Status: "checked"}}}
		ReconcileTerminalAuditSummary(checks, coverage, nil)
		if len(coverage.Subchecks) != 3 || slices.ContainsFunc(coverage.Subchecks, func(x AuditSubcheck) bool {
			return x.Status == "checked" && x.Evidence[0].Location == reportRef.Location && x.Evidence[1].ScopeID == ""
		}) {
			t.Errorf("同证据出现互斥回执或误删独立位置，剩余 %d 项", len(coverage.Subchecks))
		}
		if checks[0].Status != "manual" || coverage.RuleExecutions[0].Status != "insufficient_evidence" {
			t.Errorf("有双侧待核仍通过 %s %s", checks[0].Status, coverage.RuleExecutions[0].Status)
		}
	}
}

// TestNameCardAcrossCheckpoints 用途 验证同一名称原件只有一张卡，旧标识跨批次延续且不借用其他对象证据。
// 参数 t 为名称发布及历史对比上下文。
// 返回值 无。
func TestNameCardAcrossCheckpoints(t *testing.T) {
	refs := []Evidence{{AttachmentID: "a", Location: "第 2 段", Quote: "甲市登记系统"}, {AttachmentID: "b", Location: "第 7 段", Quote: "乙市登记系统"}}
	rule := SystemInformationRuleID
	coverage := &Coverage{Subchecks: []AuditSubcheck{
		{RuleID: rule, Title: "定级对象名称", Key: "core_object_name", ScopeKey: "m", Evidence: refs, Status: "issue_found", Message: "备案表与报告定级对象名称不一致"},
		{RuleID: rule, Title: "名称归属", Key: reportConclusionNameField, ScopeKey: "n", Evidence: refs, Status: "insufficient_evidence", Message: reportConclusionNameAssociationPending},
	}}
	issues := []Issue{{RuleID: rule, Source: "summary", Kind: "pending", Status: "pending", Message: "系统名称存在明确差异。"}}
	cards := BuildAuditConclusions(coverage, issues)
	if len(cards) != 1 || cards[0].Conclusion != "defect" || len(cards[0].Evidence) != 2 {
		t.Errorf("同一名称差异重复 %d 张", len(cards))
	}
	old := AuditConclusion{CheckKey: "math_entity_alignment:system_name", Domain: "system", Conclusion: "defect", Evidence: refs}
	current := old
	current.CheckKey = "core_object_name"
	_, _, diff := CompareAuditConclusions([]AuditConclusion{current}, []AuditConclusion{old})
	if diff.Matched != 1 {
		t.Errorf("标识变更触发假新增")
	}
	current.Evidence = slices.Clone(refs)
	current.Evidence[1].AttachmentID = "another"
	if auditConclusionMatchScore(current, old) != 0 {
		t.Error("不同报告混合")
	}
	coverage.Subchecks[1].Evidence = current.Evidence
	if len(BuildAuditConclusions(coverage, nil)) != 2 {
		t.Error("误删其他报告待核")
	}
}

// TestOptionalCommissionDateSummary 用途 核对报告未声明投运时间时不重复追问已核实定级日期。
// 参数 t 为日期规则状态回归上下文。
// 返回值 无。
func TestOptionalCommissionDateSummary(t *testing.T) {
	filing := carriedGradeFormFixture(t, "档案系统", "申请数据", "一般数据", "第二级")
	doc := carriedGradeReportFixture("申请数据为一般数据。", "第二级")
	doc.Lines = wordLines([]string{"定级对象名称：档案系统", "（一）责任主体", "甲机构负责日常管理。", "（二）定级对象构成", "本系统部署于政务云。", "（十四）定级结论", "最终安全保护等级：第二级", "2025年6月1日"})
	refs := []Evidence{filing.evidenceAt("第 20 段", "2025年6月1日"), doc.evidenceAt("第 9 段", "2025年6月1日")}
	check := Result{RuleID: "classification_date", Status: "manual", Message: "已定位备案表实填定级时间，报告的同对象、同口径日期仍待核对。"}
	coverage := &Coverage{RuleExecutions: []RuleExecution{{RuleID: check.RuleID, Status: "insufficient_evidence"}}, Subchecks: []AuditSubcheck{
		{RuleID: check.RuleID, Key: "core_classification_date", Status: "checked", Evidence: refs},
		{RuleID: check.RuleID, Key: "core_commission_date", Status: "not_applicable", Evidence: []Evidence{filing.evidenceAt("第 3 段", "2025年3月1日")}, Message: "备案表已填写投入运行日期，报告未声明同口径日期，跨材料比对不适用。"},
	}}
	reconcileSettledDateSummary(&check, coverage, []Document{filing, doc})
	if check.Status != "pass" || coverage.RuleExecutions[0].Status != "checked" || strings.Contains(check.Message, "仍待核对") || !strings.Contains(check.Message, "不适用") {
		t.Error(check.Status, check.Message)
	}
}

// TestUnscopedNameRecap 用途 单一双侧差异不另发泛化摘要，保留其他原因、无来源和多对象分支。
// 参数 t 为终审规则原始输出上下文。
// 返回值 无。
func TestUnscopedNameRecap(t *testing.T) {
	refs := []Evidence{{AttachmentID: "form", Location: "第 1 段", Quote: "甲平台"}, {AttachmentID: "report", Location: "第 2 段", Quote: "乙平台"}}
	item := AuditSubcheck{RuleID: SystemInformationRuleID, Key: "core_object_name", Status: "issue_found", Evidence: refs, Message: "表二与报告实填对象名不一致"}
	for _, single := range []bool{true, false} {
		docs := []Document{{AttachmentID: "form", Kind: form}, {AttachmentID: "report", Kind: report}}
		if !single {
			docs = append(docs, Document{AttachmentID: "other", Kind: report})
		}
		checks := []Result{{RuleID: item.RuleID, Status: "manual", Message: "系统名称存在明确差异。\n定级对象名称不一致。\n请核实报告正文中的系统名称。"}}
		ReconcileTerminalAuditSummary(checks, &Coverage{Subchecks: []AuditSubcheck{item}}, docs)
		msg := checks[0].Message
		if !strings.Contains(msg, "请核实报告正文") || (strings.Contains(msg, "存在明确差异") || strings.Contains(msg, "定级对象名称不一致")) == single {
			t.Errorf("单对象 %t 处理错误 %s", single, msg)
		}
	}
}

// TestCountEvidenceWithinPhysicalCell 用途 确认多段总量栏直接定位万条所在段落，容量数字不能替代条数。
// 参数 t 为多段 Word 表格回归上下文。
// 返回值 无。
func TestCountEvidenceWithinPhysicalCell(t *testing.T) {
	for _, row := range []struct{ text, status string }{{"□___万条", "issue_found"}, {"☑_21_万条", "checked"}} {
		var xml strings.Builder
		xml.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
		writeObjectFieldRows(&xml, [][]string{{"06 个人信息涉及情况", "☑涉及一般个人信息 □不涉及"}, {"07 数据总量", "5 TB"}})
		xml.WriteString("</w:tbl></w:body></w:document>")
		doc := parseSyntheticFilingDocx(t, strings.Replace(xml.String(), "5 TB", "5 TB</w:t></w:r></w:p><w:p><w:r><w:t>"+row.text, 1))
		at := slices.IndexFunc(doc.Lines, func(line Line) bool { return strings.Contains(line.Text, "万条") })
		if at < 0 {
			t.Fatal("测试文档未包含条数")
		}
		checks := PlanAuditSubchecks([]Document{doc}, Unit{})
		if !slices.ContainsFunc(checks, func(item AuditSubcheck) bool {
			return item.Key == "filing_form_branch_personal_count" && item.Status == row.status && item.target.Location == doc.Lines[at].Location &&
				slices.ContainsFunc(item.Evidence, func(ref Evidence) bool { return ref.Location == doc.Lines[at].Location && ref.Quote == row.text })
		}) {
			t.Errorf("%s 应定位万条原句", row.status)
		}
	}
}

// TestNameAliasWithParagraphAnchor 用途 旧版段落定位和新版格位指向相同两处名称时只发布一次，冲突格位仍保留。
// 参数 t 为跨版本回执回归上下文。
// 返回值 无。
func TestNameAliasWithParagraphAnchor(t *testing.T) {
	refs := []Evidence{
		{AttachmentID: "f", Location: "第 3 段", Quote: "甲登记系统", WordAnchor: WordEvidenceAnchor{Paragraph: 3, Table: 1, Row: 2, Column: 3}},
		{AttachmentID: "r", Location: "第 6 段", Quote: "乙登记系统", WordAnchor: WordEvidenceAnchor{Paragraph: 6, Table: 2, Row: 2, Column: 1}},
	}
	current := AuditSubcheck{RuleID: SystemInformationRuleID, Key: "core_object_name", Status: "issue_found", Evidence: refs}
	for _, conflict := range []bool{false, true} {
		old := current
		old.Key = "math_entity_alignment:system_name"
		old.Evidence = slices.Clone(refs)
		old.Evidence[1].WordAnchor = WordEvidenceAnchor{}
		if conflict {
			old.Evidence[0].WordAnchor.Row++
		}
		cov := &Coverage{Subchecks: []AuditSubcheck{old, current}}
		ReconcileTerminalAuditSummary(nil, cov, nil)
		if (len(cov.Subchecks) == 1) == conflict || cov.Subchecks[len(cov.Subchecks)-1].Key != current.Key {
			t.Errorf("格位冲突 %t，回执 %d", conflict, len(cov.Subchecks))
		}
	}
}

// TestNameMathSourceIdentity 用途 数学回执的文件名占位只能由唯一附件映射补回，不跨归档成员取证。
// 参数 t 为原件身份回归上下文。
// 返回值 无。
func TestNameMathSourceIdentity(t *testing.T) {
	docs := []Document{{Kind: form, AttachmentID: "A", FileName: "表.docx"}, {Kind: report, AttachmentID: "B", FileName: "报告.docx"}}
	refs := []Evidence{docs[0].evidenceAt("第 1 段", "甲登记系统"), docs[1].evidenceAt("第 3 段", "乙登记系统")}
	current := AuditSubcheck{RuleID: SystemInformationRuleID, Key: "core_object_name", Status: "issue_found", Evidence: refs}
	old := current
	old.Key = "math_entity_alignment:system_name"
	old.Evidence = slices.Clone(refs)
	for i := range old.Evidence {
		old.Evidence[i].Kind = "math"
		old.Evidence[i].FileName = refs[i].AttachmentID
	}
	for _, group := range [][]Document{nil, docs, append(slices.Clone(docs), Document{Kind: report, AttachmentID: "B", FileName: "其他报告.docx"})} {
		cov := &Coverage{Subchecks: []AuditSubcheck{old, current}}
		ReconcileTerminalAuditSummary(nil, cov, group)
		if (len(cov.Subchecks) == 1) != (len(group) == 2) {
			t.Errorf("原件 %d 回执 %d", len(group), len(cov.Subchecks))
		}
	}
}
