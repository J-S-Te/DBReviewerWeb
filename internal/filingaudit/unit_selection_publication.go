package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var unitNameRecapHeading = regexp.MustCompile(`^(?:备案表)?(?:表一01)?单位名称`)
var sameUnitDirectoryRecap = regexp.MustCompile(
	`^(?:与|和|同)(?:封面备案单位(?:和|与|及)?)?(?:系统绑定|本地单位|系统)?名录(?:单位)?(?:名称)?(?:一致|相同|相符)$`)

const verifiedUnitNameSummary = "【已核对】备案表表一 01 实填单位名称与本次绑定单位名录一致。"

// reconcileUnitSelectionPublishedSummary 用途 在本次同法人查验后收拢已发布的重复和正向说明。
// 参数 check 为单位规则，rows 为同表两栏，name 为已经和本次单位名录核实的名称。
// 返回值 无。独立问题、不同法人和尚无实填卡的说明继续保留。
func reconcileUnitSelectionPublishedSummary(check *Result, rows [2]unitSelectionRow, name identityFieldReading) {
	if unitSelectionHasProofCard(check, rows[0]) && unitSelectionHasProofCard(check, rows[1]) {
		reconcileJointUnitSelectionProof(check, rows, name, true)
	}
	lines := protectionMessageLines(check.Message)
	remaining := slices.DeleteFunc(slices.Clone(lines), func(line string) bool {
		text := unitNameRecapHeading.ReplaceAllString(auditIssueTextKey(line), "")
		rest, matched := strings.CutPrefix(text, comparable(name.text))
		return matched && sameUnitDirectoryRecap.MatchString(rest)
	})
	if len(remaining) == len(lines) {
		return
	}
	if !slices.Contains(remaining, verifiedUnitNameSummary) {
		// 名称回执确认表一01和单位名录。封面结论仍由其已有原件依据承担。
		remaining = append(remaining, verifiedUnitNameSummary)
	}
	check.Message = strings.Join(remaining, "\n")
}

// unitSelectionHasProofCard 用途 验证已发布的本地待核确实带该栏实填引用。
// 参数 check 为终态单位规则，row 为当前表中对应实填。
// 返回值 单一且完整的局部原件已有同范围主卡时为真。
func unitSelectionHasProofCard(check *Result, row unitSelectionRow) bool {
	return unitSelectionReady(row) && slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Kind == "pending" && finding.Source == "local_rules" &&
			unitSelectionFindingInScope(finding, row, identityFieldReading{})
	})
}
