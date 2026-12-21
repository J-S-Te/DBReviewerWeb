package filingassistant

import (
	"fmt"
	"strings"
)

type deepCheckCompareCoverage struct {
	Base    deepCheckCoverage `json:"base"`
	Current deepCheckCoverage `json:"current"`
}

type deepCheckPersistedIssue struct {
	IssueID        string         `json:"issueId"`
	Base           deepCheckIssue `json:"base"`
	Current        deepCheckIssue `json:"current"`
	MessageChanged bool           `json:"messageChanged"`
}

type deepCheckUncomparableIssue struct {
	Side    string         `json:"side"`
	Reason  string         `json:"reason"`
	IssueID string         `json:"issueId"`
	Issue   deepCheckIssue `json:"issue"`
}

type deepCheckCompareIssues struct {
	Resolved     []deepCheckIssue             `json:"resolved"`
	Persisted    []deepCheckPersistedIssue    `json:"persisted"`
	Added        []deepCheckIssue             `json:"added"`
	Uncomparable []deepCheckUncomparableIssue `json:"uncomparable"`
}

type deepCheckCompareCounts struct {
	Resolved     int `json:"resolved"`
	Persisted    int `json:"persisted"`
	Added        int `json:"added"`
	Uncomparable int `json:"uncomparable"`
}

type deepCheckCompareQualifiers struct {
	ResolvedMeaning  string `json:"resolvedMeaning"`
	PersistedMeaning string `json:"persistedMeaning"`
	NotPassProof     string `json:"notPassProof"`
	MatchingRule     string `json:"matchingRule"`
}

type deepCheckCompareView struct {
	TaskID                 string                     `json:"taskId"`
	BaseCheckID            string                     `json:"baseCheckId"`
	CurrentCheckID         string                     `json:"currentCheckId"`
	BaseRevision           int64                      `json:"baseRevision"`
	CurrentRevision        int64                      `json:"currentRevision"`
	BaseResourceVersion    string                     `json:"baseResourceVersion"`
	CurrentResourceVersion string                     `json:"currentResourceVersion"`
	BaseResultDigest       string                     `json:"baseResultDigest"`
	CurrentResultDigest    string                     `json:"currentResultDigest"`
	SameRevision           bool                       `json:"sameRevision"`
	SameResourceVersion    bool                       `json:"sameResourceVersion"`
	SameObject             bool                       `json:"sameObject"`
	BaseObjectIndex        int                        `json:"baseObjectIndex"`
	CurrentObjectIndex     int                        `json:"currentObjectIndex"`
	Coverage               deepCheckCompareCoverage   `json:"coverage"`
	Issues                 deepCheckCompareIssues     `json:"issues"`
	Counts                 deepCheckCompareCounts     `json:"counts"`
	Qualifiers             deepCheckCompareQualifiers `json:"qualifiers"`
	Limitations            []string                   `json:"limitations"`
}

const (
	compareResolvedMeaning  = "resolved 仅表示该 issueId 在上次归档中出现、本次归档中未见；不表示已核实改正或问题已关闭。"
	comparePersistedMeaning = "persisted 仅表示同一稳定 issueId 在两次归档中均出现；messageChanged 仅比较 message 原文，其他字段与证据请查看 base/current。"
	compareNotPassProof     = "本对比只展示两份历史归档问题的集合差异，不是通过证明、验收结论或当前草稿的实时检查；空组或计数为零均不代表通过。"
	compareMatchingRule     = "仅按两份归档中非空且各自唯一的 issueId 精确配对；重复、缺失或无法安全配对的项归入 uncomparable，不推断为已修正、仍存在或新增。"
)

func compareIssueCopy(issue deepCheckIssue) deepCheckIssue {
	copied := issue
	if copied.Evidence == nil {
		copied.Evidence = []deepCheckEvidence{}
	}
	return copied
}

func compareCoverageCopy(coverage deepCheckCoverage) deepCheckCoverage {
	copied := coverage
	if copied.Gaps == nil {
		copied.Gaps = []deepCheckGap{}
	}
	if copied.Limitations == nil {
		copied.Limitations = []string{}
	}
	return copied
}

// compareDeepChecks 是纯内存集合比较：只暴露归档公开issue/coverage，按唯一非空issueId精确配对；重复/缺失不猜。不写库、不调用模型。
func compareDeepChecks(base, current storedDeepCheck) deepCheckCompareView {
	baseGroups := make(map[string][]int)
	currentGroups := make(map[string][]int)
	baseMissing, currentMissing := 0, 0
	for index, issue := range base.Result.Issues {
		if strings.TrimSpace(issue.IssueID) == "" {
			baseMissing++
		} else {
			baseGroups[issue.IssueID] = append(baseGroups[issue.IssueID], index)
		}
	}
	for index, issue := range current.Result.Issues {
		if strings.TrimSpace(issue.IssueID) == "" {
			currentMissing++
		} else {
			currentGroups[issue.IssueID] = append(currentGroups[issue.IssueID], index)
		}
	}
	view := deepCheckCompareView{TaskID: base.TaskID, BaseCheckID: base.ID, CurrentCheckID: current.ID, BaseRevision: base.Revision, CurrentRevision: current.Revision,
		BaseResourceVersion: base.ResourceVersion, CurrentResourceVersion: current.ResourceVersion, BaseResultDigest: base.ResultDigest, CurrentResultDigest: current.ResultDigest,
		SameRevision: base.Revision == current.Revision, SameResourceVersion: base.ResourceVersion == current.ResourceVersion, SameObject: base.ObjectIndex == current.ObjectIndex,
		BaseObjectIndex: base.ObjectIndex, CurrentObjectIndex: current.ObjectIndex,
		Coverage:    deepCheckCompareCoverage{Base: compareCoverageCopy(base.Result.Coverage), Current: compareCoverageCopy(current.Result.Coverage)},
		Issues:      deepCheckCompareIssues{Resolved: []deepCheckIssue{}, Persisted: []deepCheckPersistedIssue{}, Added: []deepCheckIssue{}, Uncomparable: []deepCheckUncomparableIssue{}},
		Qualifiers:  deepCheckCompareQualifiers{ResolvedMeaning: compareResolvedMeaning, PersistedMeaning: comparePersistedMeaning, NotPassProof: compareNotPassProof, MatchingRule: compareMatchingRule},
		Limitations: []string{},
	}
	pairedCurrent := make(map[int]bool)
	for _, issue := range base.Result.Issues {
		id := issue.IssueID
		if strings.TrimSpace(id) == "" {
			view.Issues.Uncomparable = append(view.Issues.Uncomparable, deepCheckUncomparableIssue{Side: "base", Reason: "missing_issue_id", IssueID: "", Issue: compareIssueCopy(issue)})
			continue
		}
		if len(baseGroups[id]) > 1 || len(currentGroups[id]) > 1 {
			view.Issues.Uncomparable = append(view.Issues.Uncomparable, deepCheckUncomparableIssue{Side: "base", Reason: "duplicate_issue_id", IssueID: id, Issue: compareIssueCopy(issue)})
			continue
		}
		if positions := currentGroups[id]; len(positions) == 1 {
			currentIssue := current.Result.Issues[positions[0]]
			pairedCurrent[positions[0]] = true
			view.Issues.Persisted = append(view.Issues.Persisted, deepCheckPersistedIssue{IssueID: id, Base: compareIssueCopy(issue), Current: compareIssueCopy(currentIssue), MessageChanged: issue.Message != currentIssue.Message})
			continue
		}
		if len(currentGroups[id]) == 0 {
			if currentMissing > 0 {
				view.Issues.Uncomparable = append(view.Issues.Uncomparable, deepCheckUncomparableIssue{Side: "base", Reason: "ambiguous_due_to_missing_issue_id", IssueID: id, Issue: compareIssueCopy(issue)})
			} else {
				view.Issues.Resolved = append(view.Issues.Resolved, compareIssueCopy(issue))
			}
		}
	}
	for index, issue := range current.Result.Issues {
		id := issue.IssueID
		if strings.TrimSpace(id) == "" {
			view.Issues.Uncomparable = append(view.Issues.Uncomparable, deepCheckUncomparableIssue{Side: "current", Reason: "missing_issue_id", IssueID: "", Issue: compareIssueCopy(issue)})
			continue
		}
		if len(baseGroups[id]) > 1 || len(currentGroups[id]) > 1 {
			view.Issues.Uncomparable = append(view.Issues.Uncomparable, deepCheckUncomparableIssue{Side: "current", Reason: "duplicate_issue_id", IssueID: id, Issue: compareIssueCopy(issue)})
			continue
		}
		if pairedCurrent[index] {
			continue
		}
		if len(baseGroups[id]) == 0 {
			if baseMissing > 0 {
				view.Issues.Uncomparable = append(view.Issues.Uncomparable, deepCheckUncomparableIssue{Side: "current", Reason: "ambiguous_due_to_missing_issue_id", IssueID: id, Issue: compareIssueCopy(issue)})
			} else {
				view.Issues.Added = append(view.Issues.Added, compareIssueCopy(issue))
			}
		}
	}
	view.Counts = deepCheckCompareCounts{Resolved: len(view.Issues.Resolved), Persisted: len(view.Issues.Persisted), Added: len(view.Issues.Added), Uncomparable: len(view.Issues.Uncomparable)}
	if !view.SameObject {
		view.Limitations = append(view.Limitations, fmt.Sprintf("两次检查的对象序号不同（base=%d，current=%d），不能当作同一对象的修正结论。", base.ObjectIndex, current.ObjectIndex))
	}
	if !view.SameRevision {
		view.Limitations = append(view.Limitations, fmt.Sprintf("两次检查的修订不同（base=%d，current=%d），仅比较各自归档时的问题标识，不代表当前草稿。", base.Revision, current.Revision))
	}
	if !view.SameResourceVersion {
		view.Limitations = append(view.Limitations, "两次检查的资源版本不同，规则与提示口径可能变化，新增或消失不必然代表草稿变化。")
	}
	if base.Result.Status != deepCheckComplete || current.Result.Status != deepCheckComplete {
		view.Limitations = append(view.Limitations, "至少一份归档的执行覆盖状态为 partial，覆盖不完整；问题未出现或减少不等于已核实改正或通过。")
	}
	if view.Counts.Uncomparable > 0 {
		view.Limitations = append(view.Limitations, "存在重复、缺失或无法安全配对的 issueId，相关项仅列入 uncomparable，未计入 resolved、persisted 或 added。")
	}
	return view
}
