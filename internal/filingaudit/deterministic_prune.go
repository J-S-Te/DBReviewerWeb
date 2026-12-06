package filingaudit

import (
	"slices"
	"time"
)

// PruneCandidate 保存一条可完全由本地确定性规则结清的规则结论。
// 阶段 1 只用于计量剪枝命中率，不改变模型调用；接入调用前剪枝在后续改动中完成。
type PruneCandidate struct {
	RuleID string
	Result Result
}

// localDeterministicRules 列出不依赖另一份材料配对、可仅凭本批原件结清的规则。
// 其余规则都含跨材料比较（R05 姓名、R14 等级、报告日期、报告名称、表六流转等），
// 只剪其中一部分会让规则结论失真，因此暂不进入候选。
var localDeterministicRules = []string{UnitInformationRuleID}

// PruneCandidates 用途 计算本批可由本地确定性规则结清的规则。
// 参数 docs 为本批原件，unit 为同批关联单位名录，asOf 为审核时点。
// 返回值 带原件证据且有明确结论的候选规则；没有候选时返回空切片。
func PruneCandidates(docs []Document, unit Unit, asOf time.Time) []PruneCandidate {
	results := Evaluate(docs, unit, asOf)
	var candidates []PruneCandidate
	for _, result := range results {
		if !slices.Contains(localDeterministicRules, result.RuleID) {
			continue
		}
		if !locallyDetermined(result) {
			continue
		}
		candidates = append(candidates, PruneCandidate{RuleID: result.RuleID, Result: result})
	}
	return candidates
}

// locallyDetermined 用途 判断本地结论是否已带原件证据地结清。
// 参数 result 为本地规则结论。
// 返回值 结论为通过或缺陷且至少有一条证据时为真；待核实不算结清。
func locallyDetermined(result Result) bool {
	if result.Status != "pass" && result.Status != "fail" {
		return false
	}
	return slices.ContainsFunc(result.Evidence, func(ref Evidence) bool {
		return ref.AttachmentID != "" && ref.Quote != ""
	})
}
