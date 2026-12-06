package filingaudit

// ruleRegistration 是 D1 注册表的单条声明：规则、分组、适用材料与本地确定性实现。
// 目录文本仍由 rules.go 的 catalog 提供；注册表只集中运行时映射，避免多处 switch/if 分派。
type ruleRegistration struct {
	ID        string
	Group     string
	Materials []string
	Local     func(*evaluation, auditInput)
}

// ruleRegistry 先纳入 unit_information 与 object_number 两条低耦合规则，后续逐条迁移。
var ruleRegistry = []ruleRegistration{
	{ID: "object_number", Group: "identity", Materials: []string{form, report}, Local: evaluateObjectNumber},
	{ID: UnitInformationRuleID, Group: "identity", Materials: []string{form, report}, Local: evaluateUnitInformation},
}

// ruleRegistrationFor 用途 按规则标识读取注册表条目。
// 参数 id 为稳定规则标识。
// 返回值 命中的条目及是否存在。
func ruleRegistrationFor(id string) (ruleRegistration, bool) {
	for _, entry := range ruleRegistry {
		if entry.ID == id {
			return entry, true
		}
	}
	return ruleRegistration{}, false
}

// init 把注册表条目接入本地求值分派；未迁移的规则继续使用 evaluate.go 中的显式登记。
func init() {
	for _, entry := range ruleRegistry {
		ruleEvaluators[entry.ID] = entry.Local
	}
}
