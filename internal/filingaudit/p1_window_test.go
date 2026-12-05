package filingaudit

import "testing"

// TestRulesForPending 验证 rules 与待核动作同步过滤。
func TestRulesForPending(t *testing.T) {
	rules := []Rule{{ID: "protection_level"}, {ID: "assets"}}
	pending := []ModelPendingCheck{{RuleID: "assets", CheckKey: "assets"}}
	got := rulesForPending(rules, pending)
	if len(got) != 1 || got[0].ID != "assets" {
		t.Fatalf("只应保留有待核动作的规则：%+v", got)
	}
}

// TestPartialRuleResults 验证空窗口保留阶段待核但不发布问题。
func TestPartialRuleResults(t *testing.T) {
	results := partialRuleResults([]Rule{{ID: "protection_level"}})
	if len(results) != 1 || results[0].Status != "manual" || !results[0].SingleMaterial {
		t.Fatalf("空窗口应保留单件 manual：%+v", results)
	}
	if issues := issuesForCheck(results[0]); len(issues) != 0 {
		t.Fatalf("阶段待核不应发布问题：%+v", issues)
	}
}
