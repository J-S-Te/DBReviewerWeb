package filingaudit

import "testing"

// TestRuleRegistryEntriesAreConsistent 用途 验证注册表条目与规则目录、规则组、材料范围及求值分派一致。
// 参数 t 为规则注册表测试上下文。
// 返回值 无。
func TestRuleRegistryEntriesAreConsistent(t *testing.T) {
	if len(ruleRegistry) == 0 {
		t.Fatal("注册表不应为空")
	}
	seen := make(map[string]bool, len(ruleRegistry))
	for _, entry := range ruleRegistry {
		if seen[entry.ID] {
			t.Fatalf("注册表重复规则：%s", entry.ID)
		}
		seen[entry.ID] = true
		if !HasRule(entry.ID) {
			t.Fatalf("注册表引用目录外规则：%s", entry.ID)
		}
		grouped := false
		for _, group := range auditRuleGroups {
			if group.id == entry.Group && slicesContainsString(group.rules, entry.ID) {
				grouped = true
			}
		}
		if !grouped {
			t.Fatalf("规则 %s 的分组 %s 与 auditRuleGroups 不一致", entry.ID, entry.Group)
		}
		if entry.Local == nil || ruleEvaluators[entry.ID] == nil {
			t.Fatalf("规则 %s 未接入本地求值", entry.ID)
		}
		for _, material := range entry.Materials {
			if material != form && material != report {
				t.Fatalf("规则 %s 材料范围非法：%s", entry.ID, material)
			}
		}
	}
	for _, id := range []string{"object_number", UnitInformationRuleID} {
		if !seen[id] {
			t.Fatalf("首个原型应包含规则 %s", id)
		}
	}
}
