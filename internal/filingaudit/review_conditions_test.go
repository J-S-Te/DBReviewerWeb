package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestConditionalSubmissionFields 用途 核对勾选项自身的补填条件，不能从旁边的未选项借值。
// 参数 t 为物理表格测试上下文。
// 返回值 无。
func TestConditionalSubmissionFields(t *testing.T) {
	for _, tc := range []struct{ selected, status string }{
		{"□1与其他行业系统连接 √2与本行业其他单位系统连接 □9其它", "checked"},
		{"☑3与本单位其他系统连接 □9其他____", "checked"},
		{"√1与其他行业系统连接 ____ □9其他", "insufficient_evidence"},
		{"√1与其他行业系统连接（系统名称：___）", "insufficient_evidence"},
		{"√9其它____", "insufficient_evidence"},
		{"√9其他", "checked"},
		{"√9其它", "checked"},
		{"√9其他：专线交换", "checked"},
	} {
		got := filingDetailSubcheckFixture(t, "07 网络互联情况", tc.selected, filingInterconnectionField)
		if got.Status != tc.status {
			t.Errorf("互联项 %s 状态 %s，希望 %s", tc.selected, got.Status, tc.status)
		}
	}
}

// TestPersonalCountGuidanceOnContradiction 用途 仅在同表个人信息矛盾且万条可见空白时提供修正提示。
// 参数 t 为仅读取本地合成表格的测试上下文。
// 返回值 无。
func TestPersonalCountGuidanceOnContradiction(t *testing.T) {
	for _, tc := range []struct {
		data, quantity string
		hint           bool
	}{
		{"预约用户手机号码", "√1 12GB □2____万条", true},
		{"预约用户手机号码", "√1 12GB √2__2___万条", false},
		{"预约用户手机号码", "√1 12GB", false},
		{"设备运行负载", "√1 12GB □2____万条", false},
	} {
		f := branchWordFixture(t, "表六（1/1）数据摸底调查表", [][]string{{"01 数据名称", tc.data}, {"06 个人信息涉及情况", "□3涉及一般个人信息 √4不涉及"}, {"07 数据总量", tc.quantity}})
		checks := planFilingPersonalConditions(f, filingSubcheckTables(f, 6)[0])
		if len(checks) != 1 || strings.Contains(checks[0].Message, "万条") != tc.hint {
			t.Errorf("%s %s 的条件提示错误 %+v", tc.data, tc.quantity, checks)
		}
	}
}

// TestReviewSubjectTitles 用途 同域检查点使用具体处置对象作为标题。
// 参数 t 为终审发布测试上下文。
// 返回值 无。
func TestReviewSubjectTitles(t *testing.T) {
	for _, tc := range []struct{ rule, key, subject string }{
		{"classification_date", "core_commission_date", "投"},
		{"assets", "report_physical_environment", "物理"},
		{"unit_information", "filing_unit_lead_responsibility", "分管"},
		{"object_number", "filing_table_6_count", "表六"},
	} {
		cov := &Coverage{Subchecks: []AuditSubcheck{{RuleID: tc.rule, Key: tc.key, Title: "同域事项", Status: "insufficient_evidence", Message: "请核对该字段的取值", Evidence: []Evidence{{FileName: "测试表.docx", Location: "第 3 段", Quote: "测试原文"}}}}}
		cards := BuildAuditConclusions(cov, nil)
		if len(cards) != 1 || !strings.Contains(cards[0].Title, tc.subject) {
			t.Errorf("应标明具体审核项 %s %+v", tc.key, cards)
		}
	}
}

// TestCommissionComparisonApplicability 用途 不把报告未设投运时间栏当成漏填，同时保留不完整原件和歧义。
// 参数 t 为对应同一对象的合成表、报告测试上下文。
// 返回值 无。
func TestCommissionComparisonApplicability(t *testing.T) {
	f := goldenForm("26201", "合成办事系统", "第二级", [4]string{"1", "0", "0", "0"})
	f.Lines = append(f.Lines, Line{Location: "第 28 段", Text: "投入运行日期：2024年6月8日"})
	for _, tc := range []struct{ info, status string }{
		{"本系统于2024年1月建设，由本单位负责运行维护。", "not_applicable"},
		{"实际投入运行日期：未填写", "insufficient_evidence"},
		{"本系统于2025年3月18日正式投入生产运行。", "issue_found"},
		{"2025年3月18日起正式对外服务。", "insufficient_evidence"},
		{"本系统于2025年3月18日开始对外提供业务服务。", "insufficient_evidence"},
		{"预计2024年10月上线。", "insufficient_evidence"},
		{"实际投入运行日期：2024年6月8日", "checked"},
		{"实际投入运行日期：2024年6月9日", "issue_found"},
	} {
		r := Document{Kind: report, FileName: "测试定级报告.docx", AttachmentID: "report-2", Lines: wordLines([]string{"R01 责任主体", tc.info, "R02 定级对象构成", "本系统部署在自建机房。", "R14 定级结论", "最终确定为第二级。"})}
		object := semanticObject{id: "subject", documents: []Document{f, r}}
		matrix := semanticCoreMatrixWithDatePolicy(object, true)
		i := slices.IndexFunc(matrix, func(x AuditSubcheck) bool { return x.Key == "core_commission_date" })
		if i < 0 {
			t.Fatal("投运日期未进入字段矩阵")
		}
		if matrix[i].Status != tc.status {
			t.Errorf("报告 %s 期望 %s 实际 %+v", tc.info, tc.status, matrix[i])
		}
		if tc.status == "not_applicable" {
			client := newDeepSeek(defaultDeepSeekConfig(), "local")
			client.productionSemantic = true
			sources := append(client.semanticSources(f, object.id), client.semanticSources(r, object.id)...)
			for _, job := range client.planSemanticJobs(object, sources, Unit{}) {
				for _, s := range job.checks {
					if s.CheckpointID == "report_commission_date" {
						t.Error("未设投运字段不应再分配提取任务")
					}
				}
			}
		}
	}
}
