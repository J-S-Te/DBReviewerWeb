package filingaudit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestBatchRenewsProgressBeforeLengthRetry 用途 验证截断续跑保留已完成单件并刷新当前阶段。
// 参数 t 管理隔离 HTTP 模型和检查点。
// 返回值 无。
func TestBatchRenewsProgressBeforeLengthRetry(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 2 {
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":""}}]}`))
			return
		}
		writeBatchCompletion(w, "S1", "合成字段")
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	var retriedAfterLeaseRefresh bool
	batch, err := model.AssessWithCheckpoints(t.Context(), []Document{
		auditFixture(form, "合成备案表.docx", "合成字段"),
		auditFixture(report, "合成定级报告.docx", "合成字段"),
	}, Unit{}, func(stage string, reviews []MaterialReview, total int) error {
		if calls.Load() == 2 && stage == ReviewingMaterials && len(reviews) == 1 && total == 2 {
			retriedAfterLeaseRefresh = reviews[0].FileName == "合成备案表.docx" && reviews[0].Status == "reviewed"
		}
		return nil
	}, store)
	if err != nil || calls.Load() != 4 || !retriedAfterLeaseRefresh ||
		len(batch.Materials) != 2 || len(batch.Checks) != 11 {
		t.Errorf("续跑应保留前一份材料且刷新租约，调用 %d，结果 %+v，错误 %v", calls.Load(), batch, err)
	}
}

// TestStructuredFindingsChecksEachDefect 用途 验证每条缺陷各自绑定可核对的证据。
// 参数 t 用于检查无证据的独立缺陷降为待核实，且表二定位不支持明确结论。
// 返回值 无。
func TestStructuredFindingsChecksEachDefect(t *testing.T) {
	doc := Document{AttachmentID: "r", FileName: "报告.docx", Kind: report, Lines: []Line{
		{"第 1 段（表一）", "含重要数据，业务信息安全保护等级：第二级"},
		{"第 2 段（表二）", "表二 系统服务安全保护等级矩阵"},
		{"第 3 段（结论表）", "系统服务安全保护等级：第三级，最终安全保护等级：第二级"},
	}}
	sources, _ := prepareAISources(doc, false)
	findings := `[
		{"kind":"defect","field":"important_data_floor","code":"R09","text":"重要数据等级过低。","evidence":[{"sourceId":"S1","quote":"不存在的引文"}]},
		{"kind":"defect","field":"final_level_maximum","text":"最终等级未取较高者。","evidence":[{"sourceId":"S3","quote":"系统服务安全保护等级：第三级，最终安全保护等级：第二级"}]},
		{"kind":"pending","field":"service_matrix_visibility","code":"R13","text":"第2段表二仅见标题。","evidence":[{"sourceId":"S2","quote":"表二 系统服务安全保护等级矩阵"}]}
	]`
	result := structuredFixture(t, "protection_level", "fail", findings, sources)
	if result.Status != "fail" || !strings.Contains(result.Message, "【明确缺陷】R14") ||
		!strings.Contains(result.Message, "【待核实】R09") || !strings.Contains(result.Message, "【待核实】R13") {
		t.Errorf("各条缺陷应依据自身引文判定，得到 %+v", result)
	}
	_, refs := summarySources([]reviewedDocument{{doc: doc, checks: []Result{result}}})
	matrix := slices.IndexFunc(refs, func(ref preparedSource) bool {
		return ref.Ref.Location == doc.Lines[1].Location
	})
	if matrix < 0 {
		t.Fatal("汇总缺少表二出处")
	}
	evidence, _ := json.Marshal([]aiCitation{{SourceID: refs[matrix].Prompt.ID, Quote: doc.Lines[1].Text}})
	summary := structuredFixture(t, "protection_level", "fail", `[
		{"kind":"defect","field":"service_matrix_selection","code":"R13","text":"矩阵有填报错误。","evidence":`+
		string(evidence)+`}
	]`, refs)
	if summary.Status != "manual" || strings.Contains(summary.Message, reportDefectPrefix) {
		t.Errorf("表二的待核实定位不得作为已证实缺陷的依据，得到 %+v", summary)
	}
}

// TestStructuredFindingKeepsDistinctPassagesOnSamePage 用途 验证同一页的不同待核实部位可以各自保留。
// 参数 t 用于核对相同字段下不同原件摘录与位置的归属。
// 返回值 无。
func TestStructuredFindingKeepsDistinctPassagesOnSamePage(t *testing.T) {
	doc := Document{AttachmentID: "r", FileName: "报告.pdf", Kind: report, Lines: []Line{
		{"第 2 页", "表二甲区域未展示实际标记"},
		{"第 2 页", "表二乙区域未见可读颜色"},
	}}
	sources, _ := prepareAISources(doc, false)
	check := structuredFixture(t, "protection_level", "fail", `[
		{"kind":"defect","field":"service_matrix_visibility","place":"表二甲区域","text":"需要查看标记。","evidence":[{"sourceId":"S1","quote":"表二甲区域未展示实际标记"}]},
		{"kind":"pending","field":"service_matrix_visibility","place":"表二乙区域","text":"需要查看颜色。","evidence":[{"sourceId":"S2","quote":"表二乙区域未见可读颜色"}]}
	]`, sources)
	if check.Status != "manual" || len(check.findings) != 2 ||
		!strings.Contains(check.Message, "表二甲区域") || !strings.Contains(check.Message, "表二乙区域") {
		t.Errorf("同页不同区域仍是两个待核实事项：%+v", check)
	}
}

// TestStructuredCheckedEvidenceCanSupportPass 用途 验证已核对事实上的引文可支撑通过。
// 参数 t 用于检查字段证据在逐条发现内时的公开状态。
// 返回值 无。
func TestStructuredCheckedEvidenceCanSupportPass(t *testing.T) {
	doc := auditFixture(form, "备案表.docx", "所属单位：合成单位")
	sources, _ := prepareAISources(doc, false)
	result := structuredFixture(t, "system_and_unit", "pass", `[
		{"kind":"checked","field":"unit_name","text":"核对了所属单位。","evidence":[{"sourceId":"S1","quote":"所属单位：合成单位"}]}
	]`, sources)
	if result.Status != "pass" || len(result.Evidence) != 1 {
		t.Errorf("已核对的有效事实应支持原通过结论，得到 %+v", result)
	}
}

// TestStructuredContactComparison 用途 仅用双方实填姓名支撑该跨材料审核结论。
// 参数 t 为终审的两份合成附件和模型返回。
// 返回值 无。
func TestStructuredContactComparison(t *testing.T) {
	for _, test := range []struct {
		name, reportName, citedForm, kind string
	}{
		{"明确不同", "李样", "张样", "cross_defect"},
		{"同名但模型报告不同", "张样", "张样", "checked"},
		{"错引职务", "李样", "合成职务", "pending"},
	} {
		t.Run(test.name, func(t *testing.T) {
			formDoc := auditFixture(form, "备案表.docx",
				"08 网络安全责任部门联系人 姓名：张样 职务/职称：合成职务")
			reportDoc := auditFixture(report, "定级报告.docx", "（五）安全责任",
				"负责人"+test.reportName+"为直接负责的主管人员。")
			formSource := aiSource(1, formDoc, formDoc.Lines[0].Location)
			formSource.OriginalText, formSource.Prompt.Text = formDoc.Lines, formDoc.Lines[0].Text
			reportSource := aiSource(2, reportDoc, reportDoc.Lines[1].Location)
			reportSource.OriginalText, reportSource.Prompt.Text = reportDoc.Lines, reportDoc.Lines[1].Text
			citations, _ := json.Marshal([]aiCitation{
				{SourceID: "S1", Quote: test.citedForm},
				{SourceID: "S2", Quote: test.reportName},
			})
			result := structuredFixture(t, "responsible_person", "fail", `[
				{"kind":"cross_defect","field":"responsibility_contact_name","text":"模型报告两份姓名不同。",
				"evidence":`+string(citations)+`}
			]`, []preparedSource{formSource, reportSource})
			if len(result.findings) != 1 || result.findings[0].Kind != test.kind {
				t.Fatalf("该姓名结论应为 %s，实际 %+v", test.kind, result)
			}
		})
	}
}

// TestStructuredFormChecksUseActualValues 用途 验证有正确引文也不能误判已核验的表内字段。
// 参数 t 为三个不应报缺陷的合成原件字段。
// 返回值 无。
func TestStructuredFormChecksUseActualValues(t *testing.T) {
	for _, test := range []struct {
		rule, field string
		lines       []string
	}{
		{"system_and_unit", "district_code", []string{"行政区划代码：0576"}},
		{"system_and_unit", "filing_affiliation", []string{"隶属关系：□1中央 □2省 □3地 ☑4县 □9其他"}},
		{"classification_date", "filing_form_dates", []string{"定级时间：2026年10月13日", "填表日期：2026-10-13"}},
	} {
		t.Run(test.field, func(t *testing.T) {
			doc := auditFixture(form, "备案表.docx", test.lines...)
			sources, _ := prepareAISources(doc, false)
			var refs []aiCitation
			for _, source := range sources {
				refs = append(refs, aiCitation{SourceID: source.Prompt.ID, Quote: source.Prompt.Text})
			}
			raw, _ := json.Marshal([]aiFinding{{
				Field: test.field, Kind: findingDefect, Text: "模型误判字段不符合要求。", Evidence: refs,
			}})
			check := structuredFixture(t, test.rule, "fail", string(raw), sources)
			if check.Status == "fail" || len(check.findings) != 1 || check.findings[0].Kind != findingChecked {
				t.Fatalf("已满足表内要求，模型误判应按原件校正：%+v", check)
			}
		})
	}
}

// TestStructuredFormImageCannotOverrideReadableValue 用途 验证图像引文不可覆盖可读的实填代码。
// 参数 t 为含文字和图像出处的合成备案表。
// 返回值 无。
func TestStructuredFormImageCannotOverrideReadableValue(t *testing.T) {
	doc := auditFixture(form, "备案表.docx", "行政区划代码：0576")
	doc.Images = []Image{{Location: "第 1 页", MIME: "image/png", Data: []byte{1}}}
	sources, _ := prepareAISources(doc, true)
	check := structuredFixture(t, "system_and_unit", "fail", `[
		{"kind":"defect","field":"district_code","text":"图像中的代码不符合位数要求。",
		"evidence":[{"sourceId":"S2","quote":""}]}
	]`, sources)
	if check.Status == "fail" || len(check.findings) != 1 || check.findings[0].Kind != findingChecked {
		t.Fatalf("同份原件可读的四位代码应通过，实际 %+v", check)
	}
}

// TestStructuredFindingRetainsLongDefectAndAllCitations 用途 验证公开摘要限额不影响内部证据判定及保存。
// 参数 t 为两份合成原件、九条引文和较长独立发现的验证上下文。
// 返回值 无。
func TestStructuredFindingRetainsLongDefectAndAllCitations(t *testing.T) {
	var sources []preparedSource
	var citations []map[string]string
	for i, word := range []string{"甲", "乙", "丙", "丁", "戊", "己", "庚", "辛", "另一份定级报告"} {
		doc := Document{AttachmentID: "form", FileName: "备案表.docx", Kind: form}
		if i == 8 {
			doc = Document{AttachmentID: "report", FileName: "定级报告.docx", Kind: report}
		}
		source := aiSource(i+1, doc, word+"段")
		source.Prompt.Text = "对象字段：" + word
		sources = append(sources, source)
		citations = append(citations, map[string]string{"sourceId": source.Prompt.ID, "quote": source.Prompt.Text})
	}
	raw, _ := json.Marshal([]map[string]any{{"kind": "cross_defect", "field": "unit_name",
		"text": strings.Repeat("详细差异及补正说明", 110), "evidence": citations}})
	check := structuredFixture(t, "system_and_unit", "fail", string(raw), sources)
	stored, _ := json.Marshal(BatchResult{Checks: []Result{check}})
	if check.Status != "fail" || len(check.Evidence) != 8 ||
		!slices.ContainsFunc(check.Evidence, func(ref Evidence) bool { return ref.AttachmentID == "report" }) ||
		len(check.findings) != 1 ||
		len(check.findings[0].Evidence) != 9 || !strings.Contains(string(stored), "对象字段：另一份定级报告") {
		t.Errorf("摘要限额不能改变已证实状态或遗漏第九条内部引文：%+v", check)
	}
}

// TestStructuredMergeDropsUnsupportedLegacyFailure 用途 验证迁移旧说明时独立证据不足不会维持失败。
// 参数 t 为新旧协议混合汇总的验证上下文。
// 返回值 无。
func TestStructuredMergeDropsUnsupportedLegacyFailure(t *testing.T) {
	reportDoc := auditFixture(report, "报告.docx", "表二仅见标题")
	sources, _ := prepareAISources(reportDoc, false)
	single := structuredFixture(t, "protection_level", "manual", `[
		{"kind":"pending","field":"service_matrix_visibility","code":"R13","text":"表二无法核实。","evidence":[{"sourceId":"S1","quote":"表二仅见标题"}]}
	]`, sources)
	results := []Result{{
		RuleID: "protection_level", Status: "fail", Message: "【跨材料缺陷】另一个系统的等级不一致。",
		Evidence: []Evidence{{AttachmentID: "form", FileName: "备案表.docx", Quote: "其他系统名"}},
	}}
	preserveDocumentIssues(results, []reviewedDocument{{doc: reportDoc, checks: []Result{single}}})
	if got := results[0]; got.Status != "manual" || strings.Contains(got.Message, crossMaterialDefectPrefix) ||
		!strings.Contains(got.Message, "另一个系统的等级不一致") {
		t.Errorf("无本条证据的旧失败结论应标为待核实：%+v", got)
	}
}

// TestStructuredFindingMergeKeepsIndependentItems 用途 验证汇总按事项范围归并，不会丢掉独立事项。
// 参数 t 用于核对同义建议、新增待核实与原件引用。
// 返回值 无。
func TestStructuredFindingMergeKeepsIndependentItems(t *testing.T) {
	doc := Document{AttachmentID: "r", FileName: "报告.docx", Kind: report, Lines: []Line{
		{"第 1 段", "无单位间数据交换"},
		{"第 2 段", "正文所指附录不在本次摘录范围"},
	}}
	sources, _ := prepareAISources(doc, false)
	single := structuredFixture(t, "carried_data", "manual", `[
		{"kind":"advice","field":"data_flow_presentation","place":"承载数据章节","code":"R04","text":"把确认无交流的流转情况写成一行。","evidence":[{"sourceId":"S1","quote":"无单位间数据交换"}]},
		{"kind":"pending","field":"flow_appendix","place":"附录","code":"R04","text":"核实附录。","evidence":[{"sourceId":"S2","quote":"正文所指附录不在本次摘录范围"}]}
	]`, sources)
	summary := structuredFixture(t, "carried_data", "manual", `[
		{"kind":"advice","field":"data_flow_presentation","place":"承载数据章节","code":"R04","text":"用一行明确说明无流转。","evidence":[{"sourceId":"S1","quote":"无单位间数据交换"}]},
		{"kind":"advice","field":"data_scale_snapshot","place":"统计口径","code":"R06","text":"增加统计截面及单位。"},
		{"kind":"pending","field":"data_survey","place":"数据摸底调查","text":"核对另一个独立附件。"}
	]`, sources)
	results := []Result{summary}
	preserveDocumentIssues(results, []reviewedDocument{{doc: doc, checks: []Result{single}}})
	got := results[0]
	if strings.Count(got.Message, reportAdvicePrefix) != 2 ||
		!strings.Contains(got.Message, "核对另一个独立附件") ||
		!strings.Contains(got.Message, "核实附录") || len(got.Evidence) != 2 {
		t.Errorf("合并应保留两条独立建议、两个待核实事项和原件：%+v", got)
	}
}

// TestCheckpointRetainsFindingsOutsidePublicSummary 用途 验证完整逐条发现经过检查点保存后仍可读取。
// 参数 t 比较公开 JSON 与检查点序列化后的记录。
// 返回值 无。
func TestCheckpointRetainsFindingsOutsidePublicSummary(t *testing.T) {
	first, last := strings.Repeat("核验摘录", 150), strings.Repeat("完善字段", 150)
	input, _ := json.Marshal([]map[string]string{
		{"kind": "pending", "field": "scope_a", "text": first},
		{"kind": "advice", "field": "scope_b", "text": last},
	})
	check := structuredFixture(t, "system_and_unit", "manual", string(input), nil)
	public, _ := json.Marshal(check)
	if strings.Contains(string(public), "\"findings\"") || strings.Contains(check.Message, last) {
		t.Fatalf("公开摘要须遵循已有字段和容量：%s", public)
	}
	private, err := json.Marshal(BatchResult{Checks: []Result{check}})
	if err != nil || !strings.Contains(string(private), last) {
		t.Fatalf("检查点须保留公开摘要之外的完整事项，错误 %v", err)
	}
	var restored BatchResult
	if err := json.Unmarshal(private, &restored); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(restored)
	if !strings.Contains(string(encoded), last) || restored.Checks[0].Message != check.Message {
		t.Fatal("检查点往返不能遗漏完整事项或改变公开摘要")
	}
}

// TestStructuredFinalComparisonClosesOnlyMatchingField 用途 检查等值核对仅结清所填最终等级。
// 参数 t 用于检查专家意见、分项等级及报告内部缺陷是否完整保留。
// 返回值 无。
func TestStructuredFinalComparisonClosesOnlyMatchingField(t *testing.T) {
	formDoc := auditFixture(form, "备案表.docx", "最终安全保护等级：第二级")
	reportDoc := auditFixture(report, "报告.docx",
		"系统服务安全保护等级：第三级，最终安全保护等级：第二级")
	sources, _ := prepareAISources(reportDoc, false)
	check := structuredFixture(t, "protection_level", "fail", `[
		{"kind":"defect","field":"final_level_maximum","text":"保护等级未取较高者。","evidence":[{"sourceId":"S1","quote":"系统服务安全保护等级：第三级，最终安全保护等级：第二级"}]},
		{"kind":"compare","field":"form_report_final_level","text":"还需比对双方所填最终等级。"},
		{"kind":"compare","field":"business_information_level","text":"还需核对业务信息等级。"},
		{"kind":"pending","field":"expert_level","text":"缺少专家意见。"}
	]`, sources)
	files := []reviewedDocument{{doc: formDoc}, {doc: reportDoc}}
	closeStructuredLevelComparison(&check, files)
	addReportedLevelAgreement(&check, files)
	if check.Status != "fail" || strings.Contains(check.Message, "还需比对双方") ||
		!strings.Contains(check.Message, "均为第二级") || !strings.Contains(check.Message, "R14") ||
		!strings.Contains(check.Message, "核对业务信息等级") || !strings.Contains(check.Message, "缺少专家意见") {
		t.Errorf("结清最终等级应保留其余事项，得到 %+v", check)
	}
}

// structuredFixture 用途 通过实际模型响应解析器建立带内部发现的单项结论。
// 参数 t 为测试上下文，rule、status、findings 和 sources 为合成规则、状态、发现及出处。
// 返回值 已核验的目标规则结论。
func structuredFixture(t *testing.T, rule, status, findings string, sources []preparedSource) Result {
	t.Helper()
	items := make([]map[string]any, 0, len(catalog))
	for _, entry := range catalog {
		row := map[string]any{"ruleId": entry.ID, "status": "manual", "message": "缺少当前材料"}
		if entry.ID == rule {
			row["status"], row["findings"] = status, json.RawMessage(findings)
		}
		items = append(items, row)
	}
	raw, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		t.Fatal(err)
	}
	review, err := validateAIResponse(raw, sources)
	results := review.Checks
	if err != nil {
		t.Fatal(err)
	}
	return results[slices.IndexFunc(results, func(item Result) bool { return item.RuleID == rule })]
}
