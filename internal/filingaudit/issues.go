package filingaudit

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

// Issue 是可逐条定位、确认或驳回的一项审核记录。
type Issue struct {
	ID       string     `json:"issueId"`
	RuleID   string     `json:"ruleId,omitempty"`
	Code     string     `json:"code,omitempty"`
	Field    string     `json:"field,omitempty"`
	Subject  string     `json:"subject,omitempty"`
	Place    string     `json:"place,omitempty"`
	Kind     string     `json:"kind"`
	Status   string     `json:"status"`
	Message  string     `json:"message"`
	Source   string     `json:"source"`
	Evidence []Evidence `json:"evidence,omitempty"`
}

// AuditIssues 用途 从已核验的审核项和覆盖缺口生成完整的逐条结果。
// 参数 checks、coverage 为本任务最终审核结论及覆盖信息。
// 返回值 按规则目录及证据顺序排列的独立缺陷和待办。
func AuditIssues(checks []Result, coverage *Coverage) []Issue {
	issues := make([]Issue, 0)
	seen := make(map[string]bool)
	for _, check := range checks {
		for _, issue := range issuesForCheck(check) {
			if !seen[issue.ID] {
				issues = append(issues, issue)
				seen[issue.ID] = true
			}
		}
	}
	if coverage != nil {
		for _, gap := range coverage.Gaps {
			issue := IdentifyIssue(Issue{Kind: "coverage", Status: "pending", Source: "coverage", Message: gap.Reason,
				Evidence: []Evidence{{AttachmentID: gap.AttachmentID, FileName: gap.FileName, Location: gap.Location}}})
			if !seen[issue.ID] {
				issues = append(issues, issue)
				seen[issue.ID] = true
			}
		}
	}
	return issues
}

// issuesForCheck 用途 将一个规则下的可复核发现逐项展开并兼容旧式模型结论。
// 参数 check 为已通过模型证据门禁或本地规则的结果。
// 返回值 与该规则关联的独立问题。
func issuesForCheck(check Result) []Issue {
	var issues []Issue
	for _, finding := range check.findings {
		status := "pending"
		switch finding.Kind {
		case findingDefect, findingCrossDefect:
			status = "confirmed"
		case findingPending, findingCompare:
		default:
			continue
		}
		source := finding.Source
		if source == "" {
			source = "deepseek"
		}
		issues = append(issues, IdentifyIssue(Issue{RuleID: check.RuleID, Code: finding.Code,
			Field: finding.Field, Subject: finding.LevelKey.Subject, Place: finding.Place, Kind: finding.Kind, Status: status,
			Message: finding.Text, Source: source, Evidence: distinctFindingEvidence(finding.Evidence, finding.Locators)}))
	}
	if len(issues) == 0 && (check.Status == "fail" || check.Status == "manual") {
		status, kind := "pending", findingPending
		if check.Status == "fail" {
			status, kind = "confirmed", findingDefect
		}
		issues = append(issues, IdentifyIssue(Issue{RuleID: check.RuleID, Kind: kind, Status: status,
			Message: check.Message, Source: "summary", Evidence: check.Evidence}))
	}
	return issues
}

// IdentifyIssue 用途 用规范字段和原件位置生成稳定的问题标识。
// 参数 issue 为待持久化的缺陷或复核事项。
// 返回值 已设置 ID 的问题，说明与出处不受影响。
func IdentifyIssue(issue Issue) Issue {
	parts := []string{issue.RuleID, issue.Code, issue.Field, issue.Subject, issue.Place, issue.Kind, issue.Message}
	for _, evidence := range issue.Evidence {
		parts = append(parts, evidence.AttachmentID, evidence.FileName, evidence.Location, evidence.Quote)
	}
	issue.ID = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(parts, "\x00"))))
	return issue
}
