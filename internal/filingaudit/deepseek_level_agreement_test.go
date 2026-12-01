package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestReportedLevelAgreementClosesReplayComparison 用途 验证归档汇总结清最终等级并保留其余问题。
// 参数 t 用于核对相同最终等级、独立等级待核事项、明确缺陷及其出处。
// 返回值 无。
func TestReportedLevelAgreementClosesReplayComparison(t *testing.T) {
	const stale = "【待比对】合成备案表.docx 第1段已载“最终安全保护等级：第二级”；" +
		"合成定级报告.docx 结论表在本轮摘录仅见等级值但未提供具体值，" +
		"无法与备案表最终等级及业务信息等级、系统服务等级逐项核对。"
	const defect = "【明确缺陷】R14｜最终等级低于系统服务等级。"
	const matrix = "【待核实】R13｜表二未见矩阵涂黑。"
	const expert = "【待比对】专家意见所载等级与报告结论是否一致。"
	formDoc := auditFixture(form, "合成备案表.docx", "最终安全保护等级：第二级")
	reportDoc := auditFixture(report, "合成定级报告.docx",
		"系统服务安全保护等级：第三级，最终安全保护等级：第二级")
	ref := Evidence{AttachmentID: reportDoc.AttachmentID, FileName: reportDoc.FileName,
		Location: "第2段（表二）", Quote: "系统服务安全保护等级矩阵"}
	result := Result{RuleID: "protection_level", Status: "fail",
		Message: strings.Join([]string{defect, matrix, stale, expert}, "\n"), Evidence: []Evidence{ref}}

	addReportedLevelAgreement(&result, []reviewedDocument{{doc: formDoc}, {doc: reportDoc}})

	if result.Status != "fail" || strings.Contains(result.Message, "未提供具体值") ||
		strings.Contains(result.Message, "无法与备案表最终等级") {
		t.Errorf("须结清已证实的最终等级比较并保留失败状态，得到 %+v", result)
	}
	for _, want := range []string{defect, matrix, expert,
		"【待比对】合成定级报告.docx 结论表与备案表的业务信息等级、系统服务等级",
		"【已核对】备案表与报告所填最终等级均为第二级。"} {
		if !strings.Contains(result.Message, want) {
			t.Errorf("遗漏 %q，得到 %q", want, result.Message)
		}
	}
	if len(result.Evidence) != 3 || !slices.Contains(result.Evidence, ref) ||
		result.Evidence[0].AttachmentID != formDoc.AttachmentID ||
		result.Evidence[1].AttachmentID != reportDoc.AttachmentID {
		t.Errorf("须保留原有出处和双方最终等级原文，得到 %+v", result.Evidence)
	}
}

// TestReportedLevelAgreementKeepsIndependentComparisonSentences 用途 验证只清除已完成的待比对事项。
// 参数 t 用于核对同一行独立事项、不明语义及报告范围。
// 返回值 无。
func TestReportedLevelAgreementKeepsIndependentComparisonSentences(t *testing.T) {
	const stale = "备案表所填最终等级待与报告比对。"
	const expert = "专家意见和表二矩阵仍需单独核对。"
	const unknown = "备案表与定级报告最终等级虽均为第二级，仍需核实专家签字所指对象。"
	const pending = "【待比对】"
	formDoc := auditFixture(form, "备案表.docx", "最终安全保护等级：第二级")
	reportDoc := auditFixture(report, "定级报告.docx", "最终安全保护等级：第2级")
	for _, tc := range []struct {
		name, message, remaining string
	}{
		{"仅最终等级", pending + stale, ""},
		{"同行另有待核事项", pending + stale + expert, pending + expert},
		{"含其他核验条件", pending + unknown, pending + unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := Result{RuleID: "protection_level", Status: "manual", Message: tc.message}
			addReportedLevelAgreement(&result, []reviewedDocument{{doc: formDoc}, {doc: reportDoc}})
			if !strings.HasPrefix(result.Message, "【已核对】") {
				t.Errorf("遗漏最终等级比对，得到 %q", result.Message)
			}
			_, remaining, _ := strings.Cut(result.Message, "\n")
			if remaining != tc.remaining {
				t.Errorf("待比对事项应为 %q，得到 %q", tc.remaining, remaining)
			}
		})
	}
}
