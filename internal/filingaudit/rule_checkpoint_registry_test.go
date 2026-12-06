package filingaudit

import "testing"

// TestCheckpointPlannersCoverRules 用途 验证子项计划注册表只引用目录规则，且首批迁移规则可生成计划。
func TestCheckpointPlannersCoverRules(t *testing.T) {
	for ruleID := range ruleCheckpointPlanners {
		if !HasRule(ruleID) {
			t.Fatalf("子项计划引用目录外规则：%s", ruleID)
		}
	}
	for _, ruleID := range []string{"classification_date", UnitInformationRuleID, "object_number", "assets"} {
		if _, ok := ruleCheckpointPlanners[ruleID]; !ok {
			t.Fatalf("首批迁移规则 %s 缺少计划器", ruleID)
		}
	}
	doc := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	input := checkpointPlanning{docs: []Document{doc}, original: []Document{doc}, hasMain: true, hasForm: true}
	dates := planRuleCheckpoints("classification_date", input)
	if len(dates) == 0 || dates[0].RuleID != "classification_date" {
		t.Fatalf("日期计划器应返回备案表日期子项：%+v", dates)
	}
	unknown := planRuleCheckpoints("unknown_rule", input)
	if len(unknown) != 0 {
		t.Fatalf("未迁移规则不应生成子项：%+v", unknown)
	}
}

// TestCheckpointFamilyPlannersRegistered 用途 验证 identity/filing 计划族均已登记且未知名称返回空。
func TestCheckpointFamilyPlannersRegistered(t *testing.T) {
	for _, name := range []string{"identity", "filing_detail", "filing_branch", "filing_table"} {
		if _, ok := checkpointFamilyPlanners[name]; !ok {
			t.Fatalf("计划族 %s 未登记", name)
		}
	}
	doc := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	input := checkpointPlanning{docs: []Document{doc}, original: []Document{doc}, unit: Unit{}, hasMain: true, hasForm: true}
	if got := planCheckpointFamily("unknown", input); len(got) != 0 {
		t.Fatalf("未知计划族不应生成子项：%+v", got)
	}
	if got, want := planCheckpointFamily("filing_detail", input), planFilingDetailSubchecks([]Document{doc}); len(got) != len(want) {
		t.Fatalf("filing_detail 注册表分派应与直接调用一致：%d vs %d", len(got), len(want))
	}
}
