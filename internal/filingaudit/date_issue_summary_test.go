package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

const dateGenericStatusLine = "原件内有独立事项需继续核实。"
const dateActualOrderLine = "投入运行日期2024年4月2日早于定级日期，时间关系合理。"
const dateNoReportComparisonLine = "报告未记载同口径定级或投入运行日期，不作差异。"

// TestDateSummaryKeepsOnlyActionableReviewItems 用途 复现真实终态把已核事实和免比说明作为待办的错误。
// 参数 t 为带同版日期证据的发布结果测试上下文。
// 返回值 无。
func TestDateSummaryKeepsOnlyActionableReviewItems(t *testing.T) {
	start := Evidence{AttachmentID: "form", Location: "第 224 段", Quote: "2024 年 4月 2日"}
	grade := Evidence{AttachmentID: "form", Location: "第 286 段", Quote: "2026年10月22日"}
	message := strings.Join([]string{dateGenericStatusLine, dateActualOrderLine, dateNoReportComparisonLine,
		"【已核对】备案表定级时间与填表日期为同一天"}, "\n")
	check := Result{RuleID: "classification_date", Status: "manual", Message: message,
		Evidence: []Evidence{start, grade}, findings: []reviewFinding{
			{Field: crossDateFieldPrefix + "classification_date", Kind: "pending",
				Text: "定级报告侧未定位到可与备案表比对的定级时间实填原文。", Evidence: []Evidence{grade}},
			{Field: crossDateFieldPrefix + "commission_date", Kind: "pending",
				Text: "定级报告侧未定位到可与备案表比对的投入运行日期实填原文。", Evidence: []Evidence{start}},
		},
	}
	issues := AuditIssues([]Result{check}, nil)
	if len(issues) != 2 || check.Message != message {
		t.Fatalf("只应产生两条有原件依据的待核，规则说明仍保留：%+v", issues)
	}
	if !slices.Equal(issues[0].Evidence, []Evidence{grade}) ||
		!slices.Equal(issues[1].Evidence, []Evidence{start}) {
		t.Fatalf("应保留两条日期的原件定位：%+v", issues)
	}
}

// TestDateSummaryPreservesIndependentIssues 用途 保留独立的日期缺项、技术失败和有证据的冲突。
// 参数 t 为多个保守边界样本的测试上下文。
// 返回值 无。
func TestDateSummaryPreservesIndependentIssues(t *testing.T) {
	formRef := Evidence{AttachmentID: "form", Location: "第 3 段", Quote: "2026年10月22日"}
	reportRef := Evidence{AttachmentID: "report", Location: "第 19 段", Quote: "定级日期：2026年10月23日"}
	const conflict = "备案表和报告的定级日期不一致。"
	const missing = "备案表表三 04 定级时间缺少实际填写。"
	for _, test := range []struct {
		name, rule, status, message, want string
		findings                          []reviewFinding
		keepCount                         int
	}{
		{"独立缺项", "classification_date", "manual",
			dateActualOrderLine + "\n" + missing, missing, nil, 1},
		{"真实矛盾", "classification_date", "fail",
			dateGenericStatusLine + "\n" + dateNoReportComparisonLine, conflict,
			[]reviewFinding{{Kind: "cross_defect", Field: crossDateFieldPrefix + "classification_date",
				Text: conflict, Evidence: []Evidence{formRef, reportRef}}}, 1},
		{"同句确有待核", "classification_date", "manual",
			"投入运行日期2024年4月2日早于定级日期，时间关系合理，但报告的另一日期栏有两处实填。", "另一日期栏", nil, 1},
		{"技术占位未被独立事项解决", "classification_date", "manual",
			incompleteReviewMessage + "\n" + dateGenericStatusLine, dateGenericStatusLine, nil, 1},
		{"只有整体待核提示", "classification_date", "manual", dateGenericStatusLine, dateGenericStatusLine, nil, 1},
		{"范围限制", "other", "manual", dateActualOrderLine, dateActualOrderLine, nil, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := issuesForCheck(Result{RuleID: test.rule, Status: test.status, Message: test.message,
				findings: test.findings})
			if len(got) != test.keepCount || !strings.Contains(got[0].Message, strings.TrimSuffix(test.want, "。")) {
				t.Errorf("独立事项应继续发布：%+v", got)
			}
			if test.status == "fail" && len(got) != 0 && got[0].Status != "confirmed" {
				t.Errorf("已确认的实际矛盾不能转成待核：%+v", got)
			}
		})
	}
}
