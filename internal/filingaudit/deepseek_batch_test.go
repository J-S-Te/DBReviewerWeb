package filingaudit

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestDeepSeekReviewsFilesBeforeSummary 验证原件分别进入独立请求，终审只接收核验后的依据。
// 参数 t 提供本地模型替身和两份合成材料。
// 返回值 无。
func TestDeepSeekReviewsFilesBeforeSummary(t *testing.T) {
	const formText = "备案表独有字段"
	const reportText = "定级报告独有字段"
	const partlyFilled = "安全主管部门为合成安全管理部，直接负责的主管人员为XXX。"
	const unused = "从未被引用的正文"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		n := calls.Add(1)
		if len(input.Messages) != 2 || input.Messages[0].Role != "system" || input.Messages[1].Role != "user" {
			t.Error("单次请求应只有本轮指令和输入")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		payload := string(input.Messages[1].Content)
		instructions := string(input.Messages[0].Content)
		for _, requirement := range []string{
			"恰好由四位数字组成", "恰好勾选一项", "定级时间和填表日期必须是同一公历日期",
			"必须与定级报告「安全责任」（R05）中直接负责的主管人员姓名相同",
			"同时包含单位内部人员和社会公众人员",
		} {
			if !strings.Contains(payload, requirement) || !strings.Contains(instructions, requirement) {
				t.Errorf("本轮请求的规则或指令缺少 %q", requirement)
			}
		}
		switch n {
		case 1:
			if !strings.Contains(payload, formText) || strings.Contains(payload, reportText) {
				t.Error("备案表请求混入另一份原件")
			}
			if strings.Contains(instructions, "附件1 网络安全等级保护定级报告模版（2025版）") ||
				strings.Contains(payload, "textExcerptTruncated") {
				t.Error("定级报告专项规则及截断标识不应传给备案表")
			}
			if !strings.Contains(instructions, "包括换行的县和其他") ||
				!strings.Contains(instructions, "缺少其他材料不影响这项表内核对") ||
				!strings.Contains(instructions, "服务对象按原件勾选核对") {
				t.Error("备案表单件指令缺少勾选和日期的核对要求")
			}
			writeBatchCompletion(w, "S1", formText)
		case 2:
			if !strings.Contains(payload, reportText) || strings.Contains(payload, formText) {
				t.Error("定级报告请求混入另一份原件")
			}
			if !strings.Contains(payload, partlyFilled) {
				t.Error("同段含占位符时，仍需送审该段已填写的事实")
			}
			for _, requirement := range []string{
				"附件1 网络安全等级保护定级报告模版（2025版）", "网络安全和数据安全保护责任",
				"数据摆渡设备", "云服务模式", "数据处理环节", "未找到", "可替换句",
				"1、2、2", "2、3、4", "4、5、5", "重要数据至少第三级", "核心数据至少第四级", "较高者",
				"R01", "R14", "明确要求、条件要求、模板一致性、参考示例和模板建议",
				"身份证号码缺失不得扣分", "不把建议作为强制要求",
				"条件是否成立不明", "不擅定多客体汇总算法", "模板依据定位",
				"填写框架，需确认后使用", "涂黑情况无法核验",
				"单列本报告「安全责任」中直接负责的主管人员姓名和原文出处",
				"提到其中一种人群不等于排除另一种",
			} {
				if !strings.Contains(instructions, requirement) {
					t.Errorf("定级报告系统消息缺少审核要求 %q", requirement)
				}
			}
			if !strings.Contains(payload, `\"textExcerptTruncated\":true`) {
				t.Error("定级报告的正文摘录被截断时应通知模型")
			}
			writeBatchCompletion(w, "S1", reportText)
		case 3:
			if !strings.Contains(payload, formText) || !strings.Contains(payload, reportText) ||
				strings.Contains(payload, unused) || !strings.Contains(payload, "fileReviews") {
				t.Error("终审输入缺少逐件核验结果或包含未引用的原件正文")
			}
			if !strings.Contains(instructions, "保留定级报告的章节定位、缺项和可替换句") ||
				!strings.Contains(instructions, "建议完善不得升级为缺陷") ||
				!strings.Contains(instructions, "姓名相同即满足本项") ||
				!strings.Contains(instructions, "地理服务范围独立核对") {
				t.Error("终审指令应保留定级报告的问题、修改建议及其依据性质")
			}
			writeBatchCompletion(w, "S2", reportText)
		default:
			t.Errorf("不应调用模型第 %d 次", n)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	model := newDeepSeek(DeepSeekConfig{Model: "deepseek-flash", MaxTokens: 4096, TimeoutSeconds: 5}, "fixture-key")
	model.endpoint = server.URL
	form := auditFixture("filing_form", "备案表.docx", formText, unused)
	report := auditFixture("classification_report", "定级报告.docx",
		reportText, partlyFilled, strings.Repeat("甲", 1001))
	form.AttachmentID, report.AttachmentID = "form-id", "report-id"
	results, err := model.Assess(t.Context(), []Document{form, report}, Unit{})
	if err != nil || calls.Load() != 3 || len(results) != 11 {
		t.Fatalf("需要两次单件审核及一次终审，实际调用 %d 次，结果 %d，错误 %v", calls.Load(), len(results), err)
	}
	if evidence := results[0].Evidence; len(evidence) != 1 || evidence[0].AttachmentID != "report-id" {
		t.Fatalf("终审引用未还原到正确附件：%+v", evidence)
	}
}

// TestPreserveClassificationReportIssue 用途 验证终审与单件结论冲突时保留定级报告补写建议。
// 参数 t 用于核对最终条目的状态、说明和原件定位。
// 返回值 无。
func TestPreserveClassificationReportIssue(t *testing.T) {
	const suggestion = "一、（一）责任主体第2段，安全主管部门未找到。建议补写：由XX单位XX部门主管安全。"
	check := Result{
		RuleID: "responsible_entity", Status: "fail", Message: suggestion,
		Evidence: []Evidence{{AttachmentID: "report-id", Location: "第 2 段", Quote: "（一）责任主体"}},
	}
	results := []Result{{RuleID: check.RuleID, Status: "pass"}}
	preserveDocumentIssues(results, []reviewedDocument{
		{doc: Document{Kind: "filing_form"}, checks: []Result{{
			RuleID: check.RuleID, Status: "fail", Message: "备案表责任单位存在明确差异。",
		}}},
		{doc: Document{Kind: "classification_report"}, checks: []Result{check}},
	})
	got := results[0]
	if got.Status != "fail" || got.Message != suggestion ||
		len(got.Evidence) != 1 || got.Evidence[0] != check.Evidence[0] {
		t.Fatalf("终审应保留明确缺陷、具体建议及原件依据：%+v", got)
	}
}

// TestDeepSeekKeepsReportLevelFindings 用途 验证材料所填等级一致时仍保留报告的三个独立发现。
// 参数 t 提供两份合成材料及逐件、汇总阶段的本地模型替身。
// 返回值 无。
func TestDeepSeekKeepsReportLevelFindings(t *testing.T) {
	const filedLevel = "最终安全保护等级：第二级"
	const businessLevel = "含重要数据，业务信息安全保护等级：第二级"
	const matrix = "表二 系统服务安全保护等级矩阵"
	const reportLevel = "系统服务安全保护等级：第三级，最终安全保护等级：第二级"
	const r09 = "【明确缺陷】R09 表一｜重要数据定级低于第三级｜复核业务信息等级"
	const r13 = "【待核实】R13 表二｜涂黑情况无法核验｜查看原件矩阵"
	const r14 = "【明确缺陷】R14 结论表｜最终等级未取两项较高者｜复核最终等级"
	const comparison = "【已核对】备案表与报告所填最终等级均为第二级。"

	single := aiItem{RuleID: "protection_level", Status: "fail",
		Message:  strings.Join([]string{r09, r13, r14}, "\n"),
		Evidence: []aiCitation{{"S1", businessLevel}, {"S2", matrix}, {"S3", reportLevel}},
	}
	for _, summary := range []aiItem{
		{RuleID: single.RuleID, Status: "pass", Message: comparison + "\n本项通过。",
			Evidence: []aiCitation{{"S1", filedLevel}, {"S4", reportLevel}}},
		{RuleID: single.RuleID, Status: "fail", Message: r14,
			Evidence: []aiCitation{{"S4", reportLevel}}},
	} {
		t.Run(summary.Status, func(t *testing.T) {
			formCheck := aiItem{RuleID: single.RuleID, Status: "manual",
				Message: "【待比对】最终安全保护等级为第二级", Evidence: []aiCitation{{"S1", filedLevel}}}
			model := scriptedFilingAssessment(t, formCheck, single, summary)
			formDoc := auditFixture(form, "备案表.docx", filedLevel)
			reportDoc := auditFixture(report, "定级报告.docx", businessLevel, matrix, reportLevel)
			formDoc.AttachmentID, reportDoc.AttachmentID = "form-id", "report-id"
			results, err := model.Assess(t.Context(), []Document{formDoc, reportDoc}, Unit{})
			if err != nil || len(results) != 11 {
				t.Fatalf("汇总应返回 11 项，得到 %d 项，错误 %v", len(results), err)
			}
			check := results[5]
			if check.RuleID != single.RuleID || check.Status != "fail" {
				t.Errorf("报告内部明确缺陷应保留为 fail，得到 %+v", check)
			}
			if strings.Count(check.Message, comparison) != 1 || strings.Contains(check.Message, "本项通过。") {
				t.Errorf("仅应保留有依据的字段比对，得到 %q", check.Message)
			}
			if !slices.ContainsFunc(check.Evidence, func(e Evidence) bool {
				return e.AttachmentID == "form-id" && e.Quote == filedLevel
			}) {
				t.Errorf("最终等级比对缺少备案表原件依据，得到 %+v", check.Evidence)
			}
			for _, finding := range []string{r09, r13, r14} {
				if strings.Count(check.Message, finding) != 1 {
					t.Errorf("该问题应恰好出现一次：%q，实际说明 %q", finding, check.Message)
				}
			}
			for _, quote := range []string{businessLevel, matrix, reportLevel} {
				found := false
				for _, evidence := range check.Evidence {
					found = found || evidence.AttachmentID == "report-id" && evidence.Quote == quote
				}
				if !found {
					t.Errorf("汇总缺少定级报告原文 %q 的定位", quote)
				}
			}
		})
	}
}

// TestSummaryKeepsIndependentPendingFindings 用途 验证汇总去除改写稿并保留独立待核实事项。
// 参数 t 用于核对同一规则下各项待核实说明及两份原件依据。
// 返回值 无。
func TestSummaryKeepsIndependentPendingFindings(t *testing.T) {
	const original = "【待核实】报告结论表｜未见定级对象名称｜核对报告完整结论表。"
	const rewritten = "【待核实】定级报告结论表仅列等级，没有显示系统名称，请补齐核对。"
	const independent = "备案表单位信息栏｜单位信用代码无法与本地名录比对｜核对名录。"
	const scopeOnly = "【本件无对应内容】缺少备案表单位信息原件。"
	const unmarked = "【待核实】专家意见书的对象名称是否一致。"
	reportEvidence := Evidence{AttachmentID: "report-id", Location: "第3段（结论表）", Quote: "最终安全保护等级：第二级"}
	formEvidence := Evidence{AttachmentID: "form-id", Location: "单位信息栏", Quote: "单位名称：合成单位"}
	review := Result{RuleID: "system_and_unit", Status: "manual",
		Message: original, Evidence: []Evidence{reportEvidence}}
	results := []Result{{RuleID: review.RuleID, Status: "manual",
		Message: rewritten + "【本件无对应内容】未见定级对象名称。" + scopeOnly +
			"【新增待核实】" + independent + unmarked, Evidence: []Evidence{formEvidence}}}
	preserveDocumentIssues(results, []reviewedDocument{{doc: Document{Kind: report}, checks: []Result{review}}})
	got := results[0]
	if got.Status != "manual" || got.Message != original+"\n"+scopeOnly+"\n【待核实】"+independent+"\n"+unmarked {
		t.Errorf("应只保留原事项及独立新增事项，得到 %q", got.Message)
	}
	for _, evidence := range []Evidence{reportEvidence, formEvidence} {
		if !slices.Contains(got.Evidence, evidence) {
			t.Errorf("遗漏原件依据 %+v，实际 %+v", evidence, got.Evidence)
		}
	}
}

// TestSummaryMergesRepeatedCarriedDataAdvice 用途 验证承载数据建议去重时保留独立建议和出处。
// 参数 t 用于核对逐份审核的建议、汇总改写和合并后的原件引用。
// 返回值 无。
func TestSummaryMergesRepeatedCarriedDataAdvice(t *testing.T) {
	const original = "【建议完善】承载数据章节｜补充分类分级、规模和处理活动；涉及单位间流转时写明系统、数据及方向，明确无流转时写明“无”。"
	const rewritten = "【建议完善】承载数据章节｜补充分类分级、规模和处理活动；涉及单位间流转时写明系统、数据及方向，无流转时写明“无”。"
	const independent = "【建议完善】承载数据章节｜补充分类分级、规模和处理活动；涉及单位间流转时写明系统、数据及方向，无对外流转时写明“无”。"
	reportEvidence := Evidence{AttachmentID: "report-id", Location: "第1段（表一）", Quote: "含重要数据"}
	summaryEvidence := Evidence{AttachmentID: "survey-id", Location: "数据流向栏", Quote: "仅在内部流转"}
	review := Result{RuleID: "carried_data", Status: "manual",
		Message: original, Evidence: []Evidence{reportEvidence}}
	results := []Result{{RuleID: review.RuleID, Status: "manual",
		Message: rewritten + "\n" + independent, Evidence: []Evidence{summaryEvidence}}}
	preserveDocumentIssues(results, []reviewedDocument{{doc: Document{Kind: report}, checks: []Result{review}}})
	got := results[0]
	if got.Status != "manual" || got.Message != original+"\n"+independent {
		t.Errorf("应合并重复建议并保留不同流转范围的建议，得到 %q", got.Message)
	}
	for _, evidence := range []Evidence{reportEvidence, summaryEvidence} {
		if !slices.Contains(got.Evidence, evidence) {
			t.Errorf("遗漏原件依据 %+v，实际 %+v", evidence, got.Evidence)
		}
	}
}

// TestReportedLevelAgreementKeepsOneComparison 用途 验证系统比对与模型的改写结果只显示一次。
// 参数 t 用于核对双方原文及已记录的独立待核实事项。
// 返回值 无。
func TestReportedLevelAgreementKeepsOneComparison(t *testing.T) {
	const canonical = "【已核对】备案表与报告所填最终等级均为第二级。"
	const pending = "【待核实】R13 表二缺少可读选项。"
	docs := []reviewedDocument{
		{doc: auditFixture(form, "备案表.docx", "最终安全保护等级：第二级")},
		{doc: auditFixture(report, "报告.docx", "系统服务安全保护等级：第三级，最终安全保护等级：第二级")},
	}
	for _, compared := range []string{
		"【已核对】备案表第1段与定级报告第3段最终安全保护等级均填第二级。",
		"【已核对】备案表第1段最终等级第二级与报告结论表最终等级第二级一致，但不能消解上述报告内部缺陷。",
	} {
		result := Result{RuleID: "protection_level", Status: "fail",
			Message: strings.Join([]string{canonical, pending, compared}, "\n")}
		addReportedLevelAgreement(&result, docs)
		if result.Status != "fail" || result.Message != pending+"\n"+compared || len(result.Evidence) != 2 {
			t.Errorf("应保留一条有双方出处的比对及独立待核实事项，得到 %+v", result)
		}
	}
}

// TestReportedLevelAgreementRequiresExplicitFinalLevels 用途 防止把分项等级或矛盾值当作最终等级。
// 参数 t 用于核对比较依据不足时保留原审核结论。
// 返回值 无。
func TestReportedLevelAgreementRequiresExplicitFinalLevels(t *testing.T) {
	formDoc := auditFixture(form, "备案表.docx", "最终安全保护等级：第二级")
	for _, text := range []string{
		"系统服务安全保护等级：第二级",
		"最终安全保护等级：第三级",
		"最终安全保护等级：第二级，最终安全保护等级：第三级",
	} {
		reportDoc := auditFixture(report, "定级报告.docx", text)
		initial := Result{RuleID: "protection_level", Status: "fail", Message: "报告明确缺陷"}
		got := initial
		addReportedLevelAgreement(&got, []reviewedDocument{{doc: formDoc}, {doc: reportDoc}})
		if got.Status != initial.Status || got.Message != initial.Message || len(got.Evidence) != 0 {
			t.Errorf("依据 %q 不应补填一致结论，得到 %+v", text, got)
		}
	}
}

// TestSummaryDoesNotRepeatReportLevelDefects 用途 验证改写后的报告缺陷只保留单件原行。
// 参数 t 用于断言不同的同编号缺陷、待核事项和新增跨材料问题均保留。
// 返回值 无。
func TestSummaryDoesNotRepeatReportLevelDefects(t *testing.T) {
	const r09 = "【明确缺陷】R09｜第1段（表一）｜含重要数据却定为第二级，低于下限。"
	const otherR09 = "【明确缺陷】R09｜第1段（表一）｜矩阵涂黑标记位于错误列。"
	const r14 = "【明确缺陷】R14｜第3段（结论表）｜最终等级应取两个分项等级的较高者。"
	const r13 = "【待核实】R11、R12、R13｜第2段（表二）｜无可读矩阵和涂黑标记。"
	const cross = "【跨材料缺陷】R09｜备案表和定级报告的重要数据声明不一致。"
	const checked = "【已核对】备案表与报告所填最终等级均为第二级。"
	evidence := []Evidence{
		{AttachmentID: "report-id", Location: "第1段（表一）", Quote: "业务信息安全保护等级：第二级"},
		{AttachmentID: "report-id", Location: "第2段（表二）", Quote: "系统服务安全保护等级矩阵"},
		{AttachmentID: "report-id", Location: "第3段（结论表）", Quote: "最终安全保护等级：第二级"},
	}
	review := Result{RuleID: "protection_level", Status: "fail",
		Message: strings.Join([]string{r09, otherR09, r14, r13}, "\n"), Evidence: evidence}
	results := []Result{{RuleID: review.RuleID, Status: "fail", Evidence: evidence,
		Message: strings.Join([]string{
			"【明确缺陷】R09｜合成定级报告.docx 第1段（表一）｜按表一，重要数据至少三级，当前二级不满足要求。",
			"【明确缺陷】R14｜同文件第3段（结论表）｜系统服务三级，填报总体二级，等级推导有误。",
			cross, checked,
		}, "\n")}}
	preserveDocumentIssues(results, []reviewedDocument{{doc: Document{Kind: report}, checks: []Result{review}}})
	got := results[0]
	want := review.Message + "\n" + cross + "\n" + checked
	if got.Status != "fail" || got.Message != want {
		t.Errorf("汇总应保留原问题和新增差异，合并改写后的重复项，得到 %+v", got)
	}
	if !slices.Equal(got.Evidence, evidence) {
		t.Errorf("汇总应保留所有原件依据，得到 %+v", got.Evidence)
	}
}

// TestPreserveUnlabelledReportFinding 用途 验证旧格式有出处的专项待核实记录不会消失。
// 参数 t 用于断言未标注分类的 R13 疑点及原件定位。
// 返回值 无。
func TestPreserveUnlabelledReportFinding(t *testing.T) {
	const finding = "R13 表二涂黑情况无法核验"
	evidence := Evidence{AttachmentID: "report-id", Location: "表二", Quote: "系统服务等级"}
	results := []Result{{RuleID: "protection_level", Status: "pass", Message: "所填等级一致。"}}
	preserveDocumentIssues(results, []reviewedDocument{{
		doc: Document{Kind: report}, checks: []Result{{
			RuleID: "protection_level", Status: "manual", Message: finding,
			Evidence: []Evidence{evidence},
		}},
	}})
	got := results[0]
	if got.Status != "manual" || !strings.Contains(got.Message, finding) ||
		len(got.Evidence) != 1 || got.Evidence[0] != evidence {
		t.Fatalf("应保留有出处的旧格式专项待核实事项：%+v", got)
	}
}

// TestPreserveUnresolvedReportFinding 用途 验证字段对照通过只能结清待比对字段。
// 参数 t 用于断言报告内部待核查事项和原件定位仍然可见。
// 返回值 无。
func TestPreserveUnresolvedReportFinding(t *testing.T) {
	const unresolved = "【待核实】R13 表二｜涂黑情况无法核验｜查看原件矩阵"
	const compare = "【待比对】最终安全保护等级为第二级"
	evidence := Evidence{AttachmentID: "report-id", Location: "表二", Quote: "系统服务安全保护等级矩阵"}
	results := []Result{{RuleID: "protection_level", Status: "pass", Message: "备案表与报告的等级一致"}}
	preserveDocumentIssues(results, []reviewedDocument{{
		doc: Document{Kind: report}, checks: []Result{{
			RuleID: "protection_level", Status: "manual", Message: unresolved + "\n" + compare,
			Evidence: []Evidence{evidence},
		}},
	}})
	got := results[0]
	if got.Status != "manual" || got.Message != unresolved ||
		len(got.Evidence) != 1 || got.Evidence[0] != evidence {
		t.Fatalf("应保留报告内部待核实项，已完成比对的字段无需再次列为待比对：%+v", got)
	}
}

// TestReportSendsStandalonePlaceholder 用途 验证模型可核对报告表格中的单独占位值。
// 参数 t 用于断言报告占位文字及位置保留在送审来源。
// 返回值 无。
func TestReportSendsStandalonePlaceholder(t *testing.T) {
	doc := Document{Kind: report, Lines: []Line{{Location: "第 2 段", Text: "XXX"}}}
	sources, truncated := prepareAISources(doc, false)
	if truncated || len(sources) != 1 || sources[0].Prompt.Text != "XXX" ||
		sources[0].Prompt.Location != "第 2 段" {
		t.Fatalf("定级报告的单独占位仍需送审，得到 %+v，截断 %v", sources, truncated)
	}
}

// TestResponsiblePersonRequiresExpertImage 用途 验证专家签字只能引用专家意见材料的图像。
// 参数 t 用于比较报告图像与专家意见图像对主管人员审核结论的影响。
// 返回值 无。
func TestResponsiblePersonRequiresExpertImage(t *testing.T) {
	item := aiItem{RuleID: "responsible_person", Status: "pass", Message: "已核对专家签字",
		Evidence: []aiCitation{{SourceID: "S1"}}}
	for _, test := range []struct{ category, status string }{
		{report, "manual"},
		{expert, "pass"},
	} {
		got := verifiedAIItem(item, map[string]preparedSource{
			"S1": {Prompt: promptSource{Category: test.category, Image: true}},
		})
		if got.Status != test.status {
			t.Errorf("%s 图像结论为 %s，期望 %s", test.category, got.Status, test.status)
		}
	}
}

// scriptedFilingAssessment 用途 返回按顺序输出合成检查项的本地模型替身。
// 参数 t 管理替身生命周期，responses 是连续三次调用各自的目标检查项。
// 返回值 使用本地响应的备案审核模型客户端。
func scriptedFilingAssessment(t *testing.T, responses ...aiItem) *DeepSeek {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		index := int(calls.Add(1)) - 1
		if index >= len(responses) {
			t.Error("出现多余的模型请求")
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		override := responses[index]
		items := make([]aiItem, 0, len(catalog))
		for _, rule := range catalog {
			item := aiItem{RuleID: rule.ID, Status: "manual", Message: "需人工核实"}
			if rule.ID == override.RuleID {
				item = override
			}
			items = append(items, item)
		}
		body, _ := json.Marshal(map[string]any{"items": items})
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
	}))
	t.Cleanup(func() {
		server.Close()
		if int(calls.Load()) != len(responses) {
			t.Errorf("期望 %d 次模型请求，实际 %d 次", len(responses), calls.Load())
		}
	})
	model := newDeepSeek(DeepSeekConfig{Model: "deepseek-flash", MaxTokens: 4096, TimeoutSeconds: 5}, "fixture-key")
	model.endpoint = server.URL
	return model
}

// TestDeepSeekRequiresCompleteFileReviews 验证未读原件阻止终审并保留已完成的逐件记录。
// 参数 t 提供合成原件和本地 HTTP 模型替身。
// 返回值 无。
func TestDeepSeekRequiresCompleteFileReviews(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writeBatchCompletion(w, "S1", "独立原件")
	}))
	defer server.Close()
	model := newDeepSeek(DeepSeekConfig{Model: "deepseek-flash", MaxTokens: 4096, TimeoutSeconds: 5}, "fixture-key")
	model.endpoint = server.URL
	batch, err := model.AssessBatch(t.Context(), []Document{
		auditFixture("filing_form", "备案表.docx", "独立原件"),
		{FileName: "损坏的定级报告.docx", Kind: "classification_report"},
	}, Unit{}, nil)
	if !errors.Is(err, ErrNoEvidence) || calls.Load() != 1 || len(batch.Checks) != 0 ||
		len(batch.Materials) != 2 || batch.Materials[0].Status != "reviewed" ||
		batch.Materials[1].Status != "unreadable" {
		t.Fatalf("不完整批次不能给出 AI 终审结论：调用 %d 次，批次 %+v，错误 %v", calls.Load(), batch, err)
	}
}

// TestDeepSeekSummarizesManualFindings 验证原件都已审核但依据不足时仍完成 AI 终审。
// 参数 t 提供合成原件和两轮模型替身。
// 返回值 无。
func TestDeepSeekSummarizesManualFindings(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writeBatchCompletion(w, "", "")
	}))
	defer server.Close()
	model := newDeepSeek(DeepSeekConfig{Model: "deepseek-flash", MaxTokens: 4096, TimeoutSeconds: 5}, "fixture-key")
	model.endpoint = server.URL
	results, err := model.Assess(t.Context(), []Document{
		auditFixture("filing_form", "备案表.docx", "备案表原文"),
	}, Unit{})
	if err != nil || calls.Load() != 2 || len(results) != 11 || results[0].Status != "manual" {
		t.Fatalf("原件都已审核时应汇总为待核实结论：调用 %d 次、结果 %d 项、错误 %v", calls.Load(), len(results), err)
	}
}

// writeBatchCompletion 以合成证据写入一份正式规则响应。
// 参数 w、source、quote 分别为响应、出处标识和本次核对的摘录。
// 返回值 无。
func writeBatchCompletion(w http.ResponseWriter, source, quote string) {
	items := make([]aiItem, 0, len(Rules()))
	for _, rule := range Rules() {
		item := aiItem{RuleID: rule.ID, Status: "manual", Message: "需人工核实"}
		if rule.ID == "object_number" {
			item.Status, item.Message, item.Evidence = "pass", "原件已核对", []aiCitation{{SourceID: source, Quote: quote}}
		}
		items = append(items, item)
	}
	body, _ := json.Marshal(map[string]any{"items": items})
	fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, body)
}
