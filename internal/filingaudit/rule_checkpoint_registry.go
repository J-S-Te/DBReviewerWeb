package filingaudit

// checkpointPlanning 是一次子项计划所需的只读输入，避免各规则 planner 依赖全局状态。
type checkpointPlanning struct {
	docs     []Document
	original []Document
	unit     Unit
	hasMain  bool
	hasForm  bool
}

// checkpointPlanner 为一个规则生成原子审核子项。
type checkpointPlanner func(checkpointPlanning) []AuditSubcheck

// ruleCheckpointPlanners 登记已迁移到 D1 的子项计划；其余规则仍使用原有显式调用。
var ruleCheckpointPlanners = map[string]checkpointPlanner{
	"classification_date": planDateCheckpoints,
	UnitInformationRuleID: planUnitSelectionCheckpoints,
}

// planDateCheckpoints 用途 为每份备案表登记表内日期核验，缺备案表时保留缺件回执。
func planDateCheckpoints(input checkpointPlanning) []AuditSubcheck {
	var plan []AuditSubcheck
	for _, doc := range input.docs {
		if doc.Kind == form {
			plan = append(plan, formDateSubcheck(doc))
		}
	}
	if input.hasMain && !input.hasForm {
		plan = append(plan, formDateSubcheck(Document{}))
	}
	return plan
}

// planUnitSelectionCheckpoints 用途 为表一单位类型/行业勾选登记本地子项。
func planUnitSelectionCheckpoints(input checkpointPlanning) []AuditSubcheck {
	return planUnitSelectionSubchecks(input.original)
}

// planRuleCheckpoints 用途 按规则读取已迁移的子项计划；未迁移时返回空。
func planRuleCheckpoints(ruleID string, input checkpointPlanning) []AuditSubcheck {
	planner, ok := ruleCheckpointPlanners[ruleID]
	if !ok {
		return nil
	}
	return planner(input)
}
