package filingaudit

import "testing"

// TestDiffRejectsCrossObjectAndCrossFieldMatches 用途 同文案或同段落不能串到另一对象或其他检查点。
// 参数 t 为测试上下文。
// 返回值 无，错误匹配时失败。
func TestDiffRejectsCrossObjectAndCrossFieldMatches(t *testing.T) {
	prior := AuditConclusion{CheckKey: "data", Domain: "data", RuleIDs: []string{"assets"}, Reason: "未填写",
		Evidence: []Evidence{{AttachmentID: "a", Location: "第 1 段", ScopeID: "x", Quote: "同一原文"}}}
	other := prior
	other.Evidence = []Evidence{{AttachmentID: "a", Location: "第 1 段", ScopeID: "y", Quote: "同一原文"}}
	field := prior
	field.CheckKey = "flow"
	for _, next := range []AuditConclusion{other, field} {
		_, _, diff := CompareAuditConclusions([]AuditConclusion{next}, []AuditConclusion{prior})
		if diff.New != 1 || diff.Matched != 0 {
			t.Errorf("不同对象或不同检查应独立：%+v", diff)
		}
	}
}

// TestCoveredDiffRequiresPositiveReceipt 用途 历史问题消失时只认可原范围已核对的结论。
// 参数 t 为同版重审上下文。
// 返回值 无，漏审、歧义或不适用误作已修复时失败。
func TestCoveredDiffRequiresPositiveReceipt(t *testing.T) {
	anchor := Evidence{AttachmentID: "form", FileName: "备案表", ScopeID: "a", Location: "第 5 段", Quote: "原文"}
	prior := AuditConclusion{ID: "old", RuleIDs: []string{"assets"}, CheckKey: "device",
		Conclusion: "defect", Evidence: []Evidence{anchor}}
	for _, test := range []struct {
		status, scope string
		gap, fixed    bool
	}{
		{"checked", "b", false, false}, {"checked", "a", true, false}, {"not_applicable", "a", false, false},
		{"execution_failed", "a", false, false}, {"checked", "a", false, true},
	} {
		ref := anchor
		ref.ScopeID = test.scope
		coverage := Coverage{Subchecks: []AuditSubcheck{{RuleID: "assets", Key: "device", Status: test.status, Evidence: []Evidence{ref}}}}
		if test.gap {
			coverage.Gaps = []CoverageGap{{SubcheckRuleID: "assets", SubcheckKey: "device"}}
		}
		coverage.ComparePreviousConclusions([]AuditConclusion{prior})
		diff := coverage.ConclusionDiff
		if (diff.Fixed == 1) != test.fixed || diff.Fixed != len(coverage.FixedConclusions) || len(diff.Unverified)+diff.Fixed != 1 {
			t.Errorf("%+v 修复计数错误 %+v", test, diff)
		}
	}
}
