package filingaudit

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestEvaluateFilingRules 核对真实材料片段可生成 11 项且引用实际原文。
// 参数 t 提供无个人信息的合成材料和断言。
// 返回值 无。
func TestEvaluateFilingRules(t *testing.T) {
	docs := []Document{
		auditFixture("filing_form", "备案表.doc", "定级对象编号：合成-A01", "定级对象总数：1",
			"单位名称：合成测试单位", "系统名称：合成系统", "行政区划代码：0576",
			"隶属关系：□1中央 □2省 □3地 ☑4县 □9其他",
			"统一社会信用代码：913308020000000001", "定级时间：2026年1月22日",
			"填表日期：2026年1月22日",
			"投入运行时间：2025-12-01", "承载业务：受理测试工单", "新技术新应用：无",
			"云计算场景：未采用", "大数据场景：否"),
		auditFixture("classification_report", "定级报告.docx", "定级对象编号：合成-A01",
			"单位名称：合成测试单位", "系统名称：合成系统", "定级时间：2026-01-22",
			"投入运行时间：2025年12月1日", "盖章状态：未盖章", "承载业务：受理测试工单",
			"新技术新应用：无", "承载数据：测试工单", "是否单位间数据流转：有",
			"数据流转对象：外部测试单位"),
		auditFixture("expert_opinion", "专家意见书.pdf", "单位名称：另一单位",
			"系统名称：合成系统", "定级时间：2026/1/22", "专家签字：张某"),
		auditFixture("data_survey", "数据摸底调查.docx", "承载数据：测试工单",
			"是否单位间数据流转：无"),
	}
	got := Evaluate(docs, Unit{Name: "合成测试单位", Code: "913308020000000001", District: "柯城区"},
		time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC))
	if len(got) != 11 {
		t.Fatalf("规则数为 %d", len(got))
	}
	expected := map[string]string{
		"object_number": "pass", "system_and_unit": "fail", "classification_date": "pass",
		"seals": "fail", "responsible_person": "manual", "protection_level": "manual",
		"assets": "manual", "business_description": "pass", "carried_data": "fail",
		"responsible_entity": "manual", "filing_certificate": "not_applicable",
	}
	for _, row := range got {
		if row.Status != expected[row.RuleID] {
			t.Errorf("%s 得到 %s (%s)，预期 %s", row.RuleID, row.Status, row.Message, expected[row.RuleID])
		}
		for _, evidence := range row.Evidence {
			if evidence.AttachmentID == "" || evidence.Location == "" || evidence.Quote == "" {
				t.Errorf("%s 引用不完整", row.RuleID)
			}
		}
	}
	if !strings.Contains(got[8].Message, "流转") || len(got[8].Evidence) < 2 {
		t.Fatal("数据流转冲突缺少具体问题和两侧证据")
	}
}

// TestFilingFormUnitFields 用途 核对表一代码格式及实际勾选数，保留相应原件依据。
// 参数 t 为合成备案表和独立名录的测试上下文。
// 返回值 无。
func TestFilingFormUnitFields(t *testing.T) {
	const firstOptions = "□1中央 □2省（自治区、直辖市） □3地（区、市、州、盟）"
	const checkedOptions = "☑4县（区、市、旗） □9其他"
	for _, test := range []struct {
		name, code, first, last, status, problem string
	}{
		{"实际勾选单项", "0576", firstOptions, checkedOptions, "pass", ""},
		{"其他选项", "0000", firstOptions, "□4县 ☑9其他", "pass", ""},
		{"未选其他的预留文字", "0576", firstOptions, "☑4县 □9其他 XXX", "pass", ""},
		{"全角数字", "０５７６", firstOptions, checkedOptions, "pass", ""},
		{"旧六位编码", "330802", firstOptions, checkedOptions, "fail", "四位"},
		{"字母", "0A76", firstOptions, checkedOptions, "fail", "四位"},
		{"分隔符", "05-76", firstOptions, checkedOptions, "fail", "四位"},
		{"少一位", "576", firstOptions, checkedOptions, "fail", "四位"},
		{"全为空框", "0576", firstOptions, "□4县 □9其他", "fail", "未勾选"},
		{"有多个勾选", "0576", firstOptions, "☑4县 ☑9其他", "fail", "勾选多项"},
		{"旧版丢失符号", "0576", "(1中央 (2省 (3地", "(4县 (9其他", "manual", "勾选状态"},
		{"下一栏勾选不计入", "0576", firstOptions, "", "manual", "勾选状态"},
	} {
		t.Run(test.name, func(t *testing.T) {
			formDoc := auditFixture(form, "备案表.doc", "单位名称：合成单位", "系统名称：合成系统",
				"统一社会信用代码：TEST-CREDIT", "05 行政区划代码", test.code,
				"11 隶属关系", test.first, test.last, "12 单位类型", "☑4企业")
			docs := []Document{formDoc,
				auditFixture(report, "定级报告.docx", "单位名称：合成单位", "系统名称：合成系统"),
				auditFixture(expert, "专家意见.docx", "单位名称：合成单位", "系统名称：合成系统"),
			}
			unit := Unit{Name: "合成单位", Code: "TEST-CREDIT", District: "柯城区"}
			result := EvaluateForReview(docs, unit, time.Now())[1]
			if result.Status != test.status || !strings.Contains(result.Message, test.problem) {
				t.Fatalf("预期 %s %s，实际 %+v", test.status, test.problem, result)
			}
			if !slices.ContainsFunc(result.Evidence, func(ref Evidence) bool {
				return ref.AttachmentID == formDoc.AttachmentID && strings.Contains(ref.Quote, test.code)
			}) {
				t.Fatalf("缺少保留前导零的代码原文：%+v", result.Evidence)
			}
		})
	}
}

// TestFilingFormDates 用途 确认同一备案表内两个日期独立比对并引用各自实填值。
// 参数 t 为合成原件和不同日期写法的测试上下文。
// 返回值 无。
func TestFilingFormDates(t *testing.T) {
	for _, test := range []struct {
		name, filledDate, status string
	}{
		{"不同写法同一天", "2026 年 10 月 13日", "manual"},
		{"差一天且定级报告缺少", "2026 年 10 月 14日", "fail"},
		{"只填写年月", "2026 年 10 月", "manual"},
	} {
		t.Run(test.name, func(t *testing.T) {
			docs := []Document{auditFixture(form, "备案表.doc", "04 定级时间", "2026年 10月 13 日",
				"填表日期："+test.filledDate, "投入运行日期：2018-05-20", "审核日期：2026-10-15")}
			result := EvaluateForReview(docs, Unit{}, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))[2]
			if result.Status != test.status || (test.status == "fail" &&
				!strings.Contains(result.Message, "定级时间与填表日期")) {
				t.Fatalf("预期 %s，实际 %+v", test.status, result)
			}
			if !slices.ContainsFunc(result.Evidence, func(ref Evidence) bool {
				return strings.Contains(ref.Quote, "填表日期：") &&
					strings.Contains(ref.Quote, test.filledDate)
			}) {
				t.Fatalf("缺少填表日期的原件引文：%+v", result.Evidence)
			}
		})
	}
}

// TestFilingFormDatesAcrossObjects 用途 防止不同表三的缺失日期跨对象错配。
// 参数 t 为包含两个表三的合成备案表。
// 返回值 无。
func TestFilingFormDatesAcrossObjects(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "表三（1/2）定级对象定级情况",
		"04 定级时间", "2026年10月13日", "填表日期：", "",
		"表三（2/2）定级对象定级情况", "04 定级时间", "", "填表日期：2026年10月14日")
	result := EvaluateForReview([]Document{doc}, Unit{}, time.Now())[2]
	if result.Status != "manual" || strings.Contains(result.Message, "日期不一致") {
		t.Fatalf("两张表缺少的日期应分别核实，实际 %+v", result)
	}
	doc = auditFixture(form, "备案表.doc", "表三（1/2）定级对象定级情况",
		"定级时间：2026-10-13", "填表日期：2026-10-13",
		"表三（2/2）定级对象定级情况", "定级时间：2026-10-14", "填表日期：2026-10-14")
	result = EvaluateForReview([]Document{doc}, Unit{}, time.Now())[2]
	if result.Status != "manual" || strings.Contains(result.Message, "存在明确差异") {
		t.Fatalf("不同对象分别填报一致时，缺外部材料须待核实，实际 %+v", result)
	}
}

// TestFilingFormFieldsNeverUseNextColumn 用途 防止 PDF 相邻栏的文字冒充本栏填报值。
// 参数 t 为合成的跨栏 PDF 抽取结果。
// 返回值 无。
func TestFilingFormFieldsNeverUseNextColumn(t *testing.T) {
	doc := auditFixture(form, "备案表.pdf", "行政区划代码", "06 单位负责人",
		"隶属关系 □1中央 □2省 □3地 ☑4县 单位类型 □1党政机关 ☑9其他")
	result := EvaluateForReview([]Document{doc}, Unit{}, time.Now())[1]
	if result.Status != "manual" || !strings.Contains(result.Message, "未提取到备案表行政区划代码") ||
		!strings.Contains(result.Message, "无法确认备案表隶属关系的勾选状态") {
		t.Fatalf("相邻栏的文字及方框不得用于本栏的判断，实际 %+v", result)
	}
}

// TestEvaluateTemplateCannotPass 验证缺件、模板占位和图形线索不能冒充核验通过。
// 参数 t 提供从模板特点归纳的合成数据。
// 返回值 无。
func TestEvaluateTemplateCannotPass(t *testing.T) {
	docs := []Document{auditFixture("classification_report", "定级报告.docx",
		"姓名（签字）", "单位（盖章）", "定级时间：XXXX年XX月XX日", "网络拓扑图：见附图",
		"主管人员：测试人员 身份证号码：110101199001011234")}
	got := Evaluate(docs, Unit{}, time.Now())
	for _, row := range got {
		if row.Status != "manual" {
			t.Errorf("没有可核实材料时 %s 返回 %s", row.RuleID, row.Status)
		}
		for _, evidence := range row.Evidence {
			if strings.Contains(evidence.Quote, "110101199001011234") {
				t.Fatal("证据摘要披露完整个人编号")
			}
		}
	}
}

// auditFixture 构造带位置的合成材料。
// 参数 kind 和 name 表示来源类型和文件名，lines 为原文。
// 返回值 独立的材料视图。
func auditFixture(kind, name string, lines ...string) Document {
	doc := Document{Kind: kind, FileName: name, AttachmentID: kind + "-attachment"}
	for _, line := range lines {
		doc.Lines = append(doc.Lines, Line{Location: "正文段落", Text: line})
	}
	return doc
}
