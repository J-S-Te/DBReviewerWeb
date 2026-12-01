package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestFilingRejectsUnrelatedLevelEvidence 用途 验证等级下限缺陷须由本条原件证明。
// 参数 t 为合成审核回归测试上下文。
// 返回值 无。
func TestFilingRejectsUnrelatedLevelEvidence(t *testing.T) {
	doc := auditFixture(report, "报告.docx", "报告日期：2025年1月1日")
	sources, _ := prepareAISources(doc, false)
	out := structuredFixture(t, "protection_level", "fail", `[{"kind":"defect","field":"important_data_floor","code":"R09","text":"重要数据安全保护等级低于第三级。","evidence":[{"sourceId":"S1","quote":"报告日期：2025年1月1日"}]}]`, sources)
	if out.Status != "manual" || !strings.Contains(out.Message, reportUnresolvedPrefix) || len(out.locators) != 1 {
		t.Errorf("无关且逐字匹配引文被采纳，状态 %s，说明 %q", out.Status, out.Message)
	}
}

// TestFilingRejectsLegacyUnrelatedLevelEvidence 用途 验证只返回旧式说明时也不能凭无关引文判错。
// 参数 t 为合成原件和旧式模型响应的上下文。
// 返回值 无。
func TestFilingRejectsLegacyUnrelatedLevelEvidence(t *testing.T) {
	doc := auditFixture(report, "报告.docx", "报告日期：2025年1月1日")
	sources, _ := prepareAISources(doc, false)
	out := verifiedAIItem(aiItem{RuleID: "protection_level", Status: "fail",
		Message:  "【明确缺陷】R09 重要数据安全保护等级低于第三级。",
		Evidence: []aiCitation{{"S1", doc.Lines[0].Text}}}, map[string]preparedSource{"S1": sources[0]})
	if out.Status != "manual" || !strings.Contains(out.Message, reportUnresolvedPrefix) {
		t.Errorf("旧式问题凭日期引文判错：%+v", out)
	}
}

// TestFilingChecksReportContextInSummary 用途 验证汇总不能把否定句的局部摘录当作数据声明。
// 参数 t 为模拟已摘录的说明和可重新定位的报告原件的测试上下文。
// 返回值 无。
func TestFilingChecksReportContextInSummary(t *testing.T) {
	doc := auditFixture(report, "报告.docx", "不含重要数据，业务信息安全保护等级：第二级")
	check := Result{RuleID: "protection_level", Status: "manual", Evidence: []Evidence{{
		FileName: doc.FileName, Location: doc.Lines[0].Location, Quote: "含重要数据，业务信息安全保护等级：第二级",
	}}}
	_, sources := summarySources([]reviewedDocument{{doc: doc, checks: []Result{check}}})
	out := structuredFixture(t, "protection_level", "fail", `[
		{"kind":"defect","field":"important_data_floor","text":"重要数据等级低于第三级。","evidence":[
		{"sourceId":"S1","quote":"含重要数据，业务信息安全保护等级：第二级"}]}
	]`, sources)
	if out.Status != "manual" || slices.ContainsFunc(out.findings, func(f reviewFinding) bool { return f.Kind == findingDefect }) {
		t.Errorf("汇总采用了否定句中截取的肯定片段：%+v", out)
	}
}

// TestFilingChecksFiledLevelValues 用途 验证按实填数据级别和分项等级判断不同类型的数值缺陷。
// 参数 t 为等级证据正反例的测试上下文。
// 返回值 无。
func TestFilingChecksFiledLevelValues(t *testing.T) {
	for _, tc := range []struct{ name, field, quote, status string }{
		{"核心数据下限", dataFloorField, "含有核心数据，业务信息安全保护等级为第三级", "fail"},
		{"重要数据已达下限", dataFloorField, "含重要数据，业务信息安全保护等级：第三级", "manual"},
		{"示例不能用于判错", dataFloorField, "例如，含重要数据，业务信息安全保护等级：第二级", "manual"},
		{"条件句不能用于判错", dataFloorField, "如为测试样例，含重要数据，业务信息安全保护等级：第二级", "manual"},
		{"最终等级过高", maximumLevelField, "业务信息保护等级：第二级，系统服务保护等级：第三级，最终等级：第四级", "fail"},
		{"各项证实一致", maximumLevelField, "业务信息保护等级：第二级，系统服务保护等级：第三级，最终等级：第三级", "manual"},
		{"无法证实最终等级过高", maximumLevelField, "系统服务安全保护等级：第三级，最终等级：第四级", "manual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := auditFixture(report, "报告.docx", tc.quote)
			sources, _ := prepareAISources(doc, false)
			out := verifiedAIItem(aiItem{RuleID: "protection_level", Status: "fail", Findings: []aiFinding{{
				Kind: findingDefect, Field: tc.field, Text: "模型声称重要数据业务等级为第二级，系统服务等级也填为第二级。",
				Evidence: []aiCitation{{"S1", tc.quote}},
			}}}, map[string]preparedSource{"S1": sources[0]})
			if out.Status != tc.status {
				t.Errorf("希望得到 %s，实际结果 %+v", tc.status, out)
			}
			if out.Status == "fail" && strings.Contains(out.Message, "模型声称") {
				t.Errorf("明确缺陷说明必须采用已核验的值：%s", out.Message)
			}
		})
	}
}

// TestFilingRejectsInternalLevelFindingLabeledAsCrossDefect 用途 验证模型不能用无关的跨文件引文证明报告内等级错误。
// 参数 t 为同时包含备案表和报告的证据校验测试上下文。
// 返回值 无。
func TestFilingRejectsInternalLevelFindingLabeledAsCrossDefect(t *testing.T) {
	formSources, _ := prepareAISources(auditFixture(form, "备案表.docx", "备案日期：2025年1月1日"), false)
	reportSources, _ := prepareAISources(auditFixture(report, "报告.docx", "报告日期：2025年1月2日"), false)
	reportSources[0].Prompt.ID = "S2"
	sources := append(formSources, reportSources...)
	const message = "【跨材料缺陷】R14 最终等级未取两个分项等级的较高者。"
	const findings = `[{"kind":"cross_defect","field":"final_level_maximum","text":"最终等级未取两个分项等级的较高者。","evidence":[{"sourceId":"S1","quote":"备案日期：2025年1月1日"},{"sourceId":"S2","quote":"报告日期：2025年1月2日"}]}]`
	out := structuredFixture(t, "protection_level", "fail", findings, sources)
	legacy := verifiedAIItem(aiItem{RuleID: "protection_level", Status: "fail", Message: message,
		Evidence: []aiCitation{{"S1", "备案日期：2025年1月1日"}, {"S2", "报告日期：2025年1月2日"}}},
		map[string]preparedSource{"S1": sources[0], "S2": sources[1]})
	if out.Status != "manual" || legacy.Status != "manual" {
		t.Errorf("报告内部缺陷不能凭无关的跨文件引文判错：%+v %+v", out, legacy)
	}
}

// TestFilingKeepsNonReportIssueInManualSummary 用途 验证保留备案表单件问题和汇总中的独立待核事项。
// 参数 t 为合成审核回归测试上下文。
// 返回值 无。
func TestFilingKeepsNonReportIssueInManualSummary(t *testing.T) {
	doc := auditFixture(form, "备案表.docx", "备案单位：合成甲")
	sources, _ := prepareAISources(doc, false)
	single := structuredFixture(t, "system_and_unit", "fail", `[{"kind":"defect","field":"filing_unit_name","place":"备案表第1段","text":"备案单位名称已填为历史名称，需更正。","evidence":[{"sourceId":"S1","quote":"备案单位：合成甲"}]}]`, sources)
	summary := structuredFixture(t, "system_and_unit", "manual", `[{"kind":"pending","field":"object_name","text":"另需核实定级对象名称。"}]`, nil)
	out := []Result{summary}
	preserveDocumentIssues(out, []reviewedDocument{{doc: doc, checks: []Result{single}}})
	if out[0].Status != "manual" || !strings.Contains(out[0].Message, "另需核实定级对象名称") ||
		!strings.Contains(out[0].Message, "历史名称") || len(out[0].Evidence) != 1 ||
		out[0].Evidence[0].Quote != "备案单位：合成甲" {
		t.Errorf("单件状态 %s，汇总状态 %s，说明 %q，依据 %d", single.Status, out[0].Status, out[0].Message, len(out[0].Evidence))
	}
}

// TestFilingClosesOnlyBilateralLevelInCompoundFinding 用途 验证结清双方等级比对时保留专家意见待核事项。
// 参数 t 为合成审核回归测试上下文。
// 返回值 无。
func TestFilingClosesOnlyBilateralLevelInCompoundFinding(t *testing.T) {
	formDoc := auditFixture(form, "备案表.docx", "最终安全保护等级：第二级")
	reportDoc := auditFixture(report, "报告.docx", "最终安全保护等级：第二级")
	files := []reviewedDocument{{doc: formDoc}, {doc: reportDoc}}
	for _, scope := range []string{"专家意见最终等级", "业务保护等级", "系统保护等级", "材料所填等级对应的变动原因"} {
		out := structuredFixture(t, "protection_level", "manual", `[{"kind":"compare","field":"form_report_final_level","text":"需核对备案表与报告最终等级，并核查`+scope+`。"}]`, nil)
		closeStructuredLevelComparison(&out, files)
		addReportedLevelAgreement(&out, files)
		if !strings.Contains(out.Message, scope) || !strings.Contains(out.Message, "均为第二级") ||
			strings.Contains(out.Message, "需核对备案表与报告最终等级") {
			t.Errorf("双方最终等级结清后应保留 %q，实际 %q", scope, out.Message)
		}
	}
}

// TestFilingMergesLevelDefectAcrossDifferentCitations 用途 验证保留不同原文的同时归并同一等级缺陷。
// 参数 t 为合成审核回归测试上下文。
// 返回值 无。
func TestFilingMergesLevelDefectAcrossDifferentCitations(t *testing.T) {
	doc := Document{AttachmentID: "synthetic", FileName: "报告.docx", Kind: report, Lines: []Line{
		{"第 1 段（表一）", "含重要数据，业务信息安全保护等级：第二级"},
		{"第 3 段（结论表）", "业务信息安全保护等级：第二级"},
		{"第 4 段（承载数据）", "合成事件属于重要数据"},
	}}
	sources, _ := prepareAISources(doc, false)
	single := structuredFixture(t, "protection_level", "fail", `[{"kind":"defect","field":"important_data_floor","code":"R09","place":"表一","text":"含重要数据，却把业务信息安全保护等级定为二级，低于下限。","evidence":[{"sourceId":"S1","quote":"含重要数据，业务信息安全保护等级：第二级"}]}]`, sources)
	summary := structuredFixture(t, "protection_level", "fail", `[{"kind":"defect","field":"important_data_floor","code":"R09","place":"结论表","text":"业务信息定为第二级，未达到重要数据的第三级要求。","evidence":[{"sourceId":"S3","quote":"合成事件属于重要数据"},{"sourceId":"S2","quote":"业务信息安全保护等级：第二级"}]}]`, sources)
	out := []Result{summary}
	preserveDocumentIssues(out, []reviewedDocument{{doc: doc, checks: []Result{single}}})
	if out[0].Status != "fail" || strings.Count(out[0].Message, "【明确缺陷】R09") != 1 ||
		len(out[0].Evidence) != 3 {
		t.Errorf("同一对象和等级仍重复展示：%s", out[0].Message)
	}
	checkpoint, err := json.Marshal(BatchResult{Checks: out})
	if err != nil || strings.Contains(string(checkpoint), `\u0000`) {
		t.Fatalf("等级缺陷检查点必须可保存为 JSONB：%s，%v", checkpoint, err)
	}
	var restored BatchResult
	if err := json.Unmarshal(checkpoint, &restored); err != nil ||
		len(restored.Checks) != 1 || len(restored.Checks[0].findings) != 1 ||
		restored.Checks[0].findings[0].LevelKey.Actual != "2" {
		t.Fatalf("等级归并依据应在检查点恢复后可复用：%+v，%v", restored, err)
	}
}

// TestFilingMergesFinalLevelUsingDifferentComponents 用途 验证不同分项证明同一最终等级缺陷时只展示一条。
// 参数 t 为两轮使用不同分项引文的合成审核上下文。
// 返回值 无。
func TestFilingMergesFinalLevelUsingDifferentComponents(t *testing.T) {
	doc := auditFixture(report, "报告.docx", "业务信息保护等级：第三级", "系统服务保护等级：第四级", "最终等级：第二级")
	for i := range doc.Lines {
		doc.Lines[i].Location = []string{"表一", "表二", "结论表"}[i]
	}
	sources, _ := prepareAISources(doc, false)
	single := structuredFixture(t, "protection_level", "fail", `[
		{"kind":"defect","field":"final_level_maximum","place":"表一","text":"与业务信息等级不符。","evidence":[
		{"sourceId":"S1","quote":"业务信息保护等级：第三级"},{"sourceId":"S3","quote":"最终等级：第二级"}]}
	]`, sources)
	summary := structuredFixture(t, "protection_level", "fail", `[
		{"kind":"defect","field":"final_level_maximum","place":"表二","text":"低于系统服务等级。","evidence":[
		{"sourceId":"S2","quote":"系统服务保护等级：第四级"},{"sourceId":"S3","quote":"最终等级：第二级"}]}
	]`, sources)
	out := []Result{summary}
	preserveDocumentIssues(out, []reviewedDocument{{doc: doc, checks: []Result{single}}})
	if out[0].Status != "fail" || len(out[0].findings) != 1 || len(out[0].Evidence) != 3 {
		t.Errorf("不同分项引文应支持同一处最终等级缺陷：%+v", out[0])
	}
}

// TestFilingKeepsNamedObjectsSeparate 用途 验证同一原件不同对象的等级缺陷和数据声明不得混并。
// 参数 t 为含两个对象和四处原件引用的测试上下文。
// 返回值 无。
func TestFilingKeepsNamedObjectsSeparate(t *testing.T) {
	doc := auditFixture(report, "报告.docx", "定级对象名称：合成甲，含重要数据，业务信息保护等级：第二级",
		"定级对象名称：合成乙，含重要数据，业务信息保护等级：第二级")
	sources, _ := prepareAISources(doc, false)
	out := structuredFixture(t, "protection_level", "fail", `[
		{"kind":"defect","field":"important_data_floor","place":"表一","text":"核验甲对象。","evidence":[
		{"sourceId":"S1","quote":"定级对象名称：合成甲，含重要数据，业务信息保护等级：第二级"}]},
		{"kind":"defect","field":"important_data_floor","place":"表一","text":"核验乙对象。","evidence":[
		{"sourceId":"S2","quote":"定级对象名称：合成乙，含重要数据，业务信息保护等级：第二级"}]}
	]`, sources)
	if out.Status != "fail" || len(out.findings) != 2 || len(out.Evidence) != 2 ||
		!strings.Contains(out.Message, "合成甲") || !strings.Contains(out.Message, "合成乙") {
		t.Errorf("同一原件中的不同定级对象必须各自保留：%+v", out)
	}
}
