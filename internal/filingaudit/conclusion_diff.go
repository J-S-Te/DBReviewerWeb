package filingaudit

import "strings"

// ConclusionDiff 汇总本次与上一批次的统一结论变化。
type ConclusionDiff struct {
	New            int     `json:"new"`
	Changed        int     `json:"changed"`
	Existing       int     `json:"existing"`
	Fixed          int     `json:"fixed"`
	RecallExpected int     `json:"recallExpected"`
	RecallMatched  int     `json:"recallMatched"`
	RecallRate     float64 `json:"recallRate"`
}

// CompareAuditConclusions 用途 将本次统一结论与上一批次对照，标记新增、变化、仍存在和已修复。
// 参数 current、previous 为本次和上一批次结论。
// 返回值 更新后的本次结论、已修复结论及汇总。
func CompareAuditConclusions(current, previous []AuditConclusion) ([]AuditConclusion, []AuditConclusion, ConclusionDiff) {
	used := make([]bool, len(previous))
	diff := ConclusionDiff{}
	for index := range current {
		item := &current[index]
		match := -1
		for priorIndex, prior := range previous {
			if used[priorIndex] || prior.Domain != item.Domain {
				continue
			}
			matched := auditConclusionEvidenceOverlap(item.Evidence, prior.Evidence)
			if !matched && len(item.Evidence) == 0 && len(prior.Evidence) == 0 {
				matched = auditConclusionTextsOverlap(item.Reason, prior.Reason)
			}
			if matched {
				match = priorIndex
				break
			}
		}
		if match < 0 {
			item.Change = "new"
			diff.New++
			continue
		}
		used[match] = true
		prior := previous[match]
		if prior.Conclusion == "defect" {
			diff.RecallExpected++
			diff.RecallMatched++
		}
		item.PreviousConclusion = prior.Conclusion
		if item.Conclusion != prior.Conclusion || auditConclusionTextKey(item.Reason) != auditConclusionTextKey(prior.Reason) {
			item.Change = "changed"
			diff.Changed++
		} else {
			item.Change = "existing"
			diff.Existing++
		}
	}
	var fixed []AuditConclusion
	for index, prior := range previous {
		if !used[index] {
			if prior.Conclusion == "defect" {
				diff.RecallExpected++
			}
			prior.Change = "fixed"
			fixed = append(fixed, prior)
			diff.Fixed++
		}
	}
	if diff.RecallExpected > 0 {
		diff.RecallRate = float64(diff.RecallMatched) / float64(diff.RecallExpected)
	}
	return current, fixed, diff
}

func auditConclusionTextsOverlap(first, second string) bool {
	a, b := auditConclusionTextKey(first), auditConclusionTextKey(second)
	return a != "" && b != "" && (a == b || strings.Contains(a, b) || strings.Contains(b, a))
}
