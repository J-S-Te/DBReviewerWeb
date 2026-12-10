package filingaudit

import "testing"

// TestMathPrefilterBaseConflictPrunesAndCounts 用途 验证基础实体冲突会触发 DAG 剪枝并累计规则数。
func TestMathPrefilterBaseConflictPrunesAndCounts(t *testing.T) {
	doc := Document{AttachmentID: "obj-a", FileName: "甲.docx"}
	extra := []AuditSubcheck{{RuleID: "object_number", Key: "math_entity_object_number", Status: "issue_found",
		Evidence: []Evidence{{AttachmentID: doc.AttachmentID, FileName: doc.FileName, Location: "表二 02", Quote: "260001"}}}}
	blocked := ruleDAGBlocked([]Document{doc}, nil, extra)
	if len(blocked) == 0 {
		t.Fatal("基础实体冲突应剪枝下游语义包")
	}
	results := MathPrefilterResults{Subchecks: extra, BlockedRules: blocked, PrunedRulesCount: len(blocked)}
	coverage := &Coverage{}
	AttachSkippedRuleExecutions(coverage, results.BlockedRules)
	if results.PrunedRulesCount == 0 || len(coverage.RuleExecutions) == 0 || coverage.RuleExecutions[0].Status != string(DAGStatusSkipped) {
		t.Fatalf("剪枝规则数或覆盖执行记录缺失：%+v / %+v", results, coverage.RuleExecutions)
	}
}

// TestRuleDAGBlockedIsObjectScoped 用途 验证某一对象的阻断规则不会剪枝另一对象的语义任务。
// 参数 t 为 DAG 接线测试上下文。
// 返回值 无。
func TestRuleDAGBlockedIsObjectScoped(t *testing.T) {
	a := Document{AttachmentID: "obj-a", FileName: "甲.docx"}
	b := Document{AttachmentID: "obj-b", FileName: "乙.docx"}
	plan := []AuditSubcheck{{RuleID: "object_number", Key: "object_number", Status: "issue_found",
		Evidence: []Evidence{{AttachmentID: a.AttachmentID, FileName: a.FileName, Location: "表二 02", Quote: "260001"}}}}
	blockedA := ruleDAGBlocked([]Document{a}, nil, plan)
	if blockedA["system_information"] == "" || blockedA["protection_level"] == "" {
		t.Fatalf("甲对象的 object_number 阻断应递归到下游：%+v", blockedA)
	}
	if blockedB := ruleDAGBlocked([]Document{b}, nil, plan); len(blockedB) != 0 {
		t.Fatalf("乙对象不得继承甲对象的阻断：%+v", blockedB)
	}
	coverage := &Coverage{}
	AttachSkippedRuleExecutions(coverage, blockedA)
	if coverage.RuleExecutions[0].Status != string(DAGStatusSkipped) {
		t.Fatalf("跳过规则应写入覆盖执行记录：%+v", coverage.RuleExecutions)
	}
}
