package filingaudit

import (
	"strings"
	"testing"
)

// TestValidateScopedItemsAggregatesCheckKeys 验证同一规则多个检查点聚合为一条规则结论。
func TestValidateScopedItemsAggregatesCheckKeys(t *testing.T) {
	raw := []byte(`{"items":[
		{"ruleId":"unit_information","checkKey":"unit_information.a","status":"manual","message":"检查点A"},
		{"ruleId":"unit_information","checkKey":"unit_information.b","status":"manual","message":"检查点B"}
	]}`)
	got, err := validateScopedItems(raw, nil, []Rule{{ID: UnitInformationRuleID}})
	if err != nil || len(got) != 1 {
		t.Fatalf("多检查点应聚合为一条规则结论：%+v %v", got, err)
	}
	if !strings.Contains(got[0].Message, "检查点A") || !strings.Contains(got[0].Message, "检查点B") {
		t.Fatalf("聚合后丢失检查点：%+v", got[0])
	}
}
