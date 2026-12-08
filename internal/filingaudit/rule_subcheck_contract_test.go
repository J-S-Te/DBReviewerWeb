package filingaudit

import (
	"slices"
	"testing"
)

// TestRuleSubcheckContractCoversCatalog 用途 验证 12 条正式规则都有子项合同或明确的模型回执声明。
func TestRuleSubcheckContractCoversCatalog(t *testing.T) {
	if len(ruleSubcheckContracts) != len(catalog) {
		t.Fatalf("合同应覆盖 %d 条规则，实际 %d", len(catalog), len(ruleSubcheckContracts))
	}
	for _, rule := range catalog {
		contract, ok := ruleSubcheckContractFor(rule.ID)
		if !ok {
			t.Fatalf("规则 %s 缺少子项合同", rule.ID)
		}
		if contract.ModelOnly {
			continue
		}
		if len(contract.Keys) == 0 || len(contract.Materials) == 0 {
			t.Fatalf("规则 %s 的合同缺少 key 或材料范围", rule.ID)
		}
		for _, kind := range contract.Materials {
			if kind != form && kind != report {
				t.Fatalf("规则 %s 合同材料非法：%s", rule.ID, kind)
			}
		}
	}
}

// TestRuleSubcheckContractFullFormPlan 用途 验证完整备案表+报告的计划覆盖所有本地合同 key。
func TestRuleSubcheckContractFullFormPlan(t *testing.T) {
	formDoc := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportDoc := goldenReport("26001", "甲业务系统", "第二级", "", false)
	plan := PlanAuditSubchecks([]Document{formDoc, reportDoc}, Unit{})
	for _, contract := range ruleSubcheckContracts {
		if contract.ModelOnly {
			continue
		}
		found := false
		for _, check := range plan {
			if check.RuleID != contract.RuleID {
				continue
			}
			if slices.Contains(contract.Keys, check.Key) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("计划缺少合同子项：%s（任一 %v）", contract.RuleID, contract.Keys)
		}
	}
}

// TestRuleSubcheckContractGapWhenPlanEmpty 用途 验证有适用材料但计划完全没有规则子项时登记覆盖缺口。
func TestRuleSubcheckContractGapWhenPlanEmpty(t *testing.T) {
	formDoc := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	reportDoc := goldenReport("26001", "甲业务系统", "第二级", "", false)
	coverage := &Coverage{Status: "complete"}
	recordRuleContractGaps(coverage, nil, []Document{formDoc, reportDoc})
	if len(coverage.ContractGaps) == 0 {
		t.Fatal("计划为空时应登记必审子项缺口")
	}
	full := PlanAuditSubchecks([]Document{formDoc, reportDoc}, Unit{})
	coverage = &Coverage{Status: "complete"}
	recordRuleContractGaps(coverage, full, []Document{formDoc, reportDoc})
	if len(coverage.ContractGaps) != 0 {
		t.Fatalf("完整计划不应产生合同缺口：%+v", coverage.ContractGaps)
	}
}
