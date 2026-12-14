package precheck

import (
	"slices"
	"strings"

	"grade-business/internal/filingaudit"
)

// Recommendation 汇总当前预审的审核建议及可核对的待办项。
type Recommendation struct {
	Action              string              `json:"action"`
	Summary             string              `json:"summary"`
	MissingMaterials    []string            `json:"missingMaterials,omitempty"`
	FailedChecks        []string            `json:"failedChecks,omitempty"`
	ManualChecks        []string            `json:"manualChecks,omitempty"`
	Incomplete          bool                `json:"incomplete,omitempty"`
	RuleCounts          RuleCounts          `json:"ruleCounts"`
	ConfirmedIssueCount int                 `json:"confirmedIssueCount"`
	PendingIssueCount   int                 `json:"pendingIssueCount"`
	ConfirmedIssues     []filingaudit.Issue `json:"confirmedIssues,omitempty"`
	PendingIssues       []filingaudit.Issue `json:"pendingIssues,omitempty"`
}

// RuleCounts 分别记录有确定结论、待复核、不适用及缺少结论的规则数量。
type RuleCounts struct {
	Verified      int `json:"verified"`
	Pending       int `json:"pending"`
	NotApplicable int `json:"notApplicable"`
	WithoutResult int `json:"withoutResult"`
}

// recommendReview 用途 从当前已完成任务的缺件与核验快照得出建议。
// 参数 job 为携带结果和过期状态的预审任务。
// 返回值 当前任务的审核建议及简明结论，未完成或已过期时为空。
func recommendReview(job Job) *Recommendation {
	if job.Status != "succeeded" || job.Stale {
		return nil
	}
	recommendation := &Recommendation{Action: "pass"}
	_, coverageUncertain := auditCoverageGaps(job.Coverage)
	recommendation.Incomplete = coverageUncertain || (job.Source == "deepseek" && job.Fallback != "") ||
		slices.ContainsFunc(job.MaterialReviews, func(material filingaudit.MaterialReview) bool {
			return material.Status == "unreadable" || material.Status == "failed"
		})
	for _, finding := range job.Findings {
		if strings.HasSuffix(finding.RuleID, ".missing") {
			material := strings.TrimSpace(strings.TrimPrefix(finding.Message, "缺少"))
			recommendation.MissingMaterials = append(recommendation.MissingMaterials, material)
		}
	}
	recommendation.ConfirmedIssues, recommendation.PendingIssues = recommendationIssues(recommendationInputs(job))
	recommendation.ConfirmedIssueCount = len(recommendation.ConfirmedIssues)
	recommendation.PendingIssueCount = len(recommendation.PendingIssues)
	var executions []filingaudit.RuleExecution
	if job.Coverage != nil {
		executions = job.Coverage.RuleExecutions
	}
	legacy := job.Issues == nil
	recommendation.countRules(job.Checks, executions)
	switch {
	case len(recommendation.MissingMaterials) > 0 || recommendation.ConfirmedIssueCount > 0 ||
		legacy && len(recommendation.FailedChecks) > 0:
		recommendation.Action = "correct"
	case recommendation.Incomplete || len(recommendation.FailedChecks) > 0 || len(recommendation.ManualChecks) > 0 ||
		recommendation.PendingIssueCount > 0 ||
		job.MaterialReviewTotal > 0 && job.Source != "deepseek":
		recommendation.Action = "manual_review"
	}
	recommendation.Summary = recommendationSummary(recommendation, job, coverageUncertain, legacy)
	return recommendation
}

// countRules 用途 按规则目录统计结论并保留需查阅的规则标题。
// 参数 results 为批次规则结果，executions 为核验后的执行状态。
// 返回值 无。
func (recommendation *Recommendation) countRules(results []filingaudit.Result, executions []filingaudit.RuleExecution) {
	checks := make(map[string]filingaudit.Result, len(results))
	for _, check := range results {
		if previous, exists := checks[check.RuleID]; exists {
			recommendation.Incomplete = true
			if previous.Status == "fail" {
				continue
			}
		}
		checks[check.RuleID] = check
	}
	states := make(map[string]string, len(executions))
	for _, execution := range executions {
		states[execution.RuleID] = execution.Status
	}
	// 已保存的合并规则只在历史目录中计一次，保留其原始整体判定。
	legacyIdentity := hasOnlyLegacyIdentityRule(checks, states)
	for _, rule := range filingaudit.Rules() {
		if legacyIdentity {
			switch rule.ID {
			case filingaudit.SystemInformationRuleID:
				rule.ID, rule.Title = filingaudit.LegacyIdentityRuleID, filingaudit.LegacyIdentityRuleTitle
			case filingaudit.UnitInformationRuleID:
				continue
			}
		}
		check := checks[rule.ID]
		state := states[rule.ID]
		switch {
		case check.Status == "" || state == "execution_failed",
			check.Status == "manual" && filingaudit.IsIncompleteRuleMessage(check.Message):
			check.Status = ""
		case state == "insufficient_evidence" && check.Status != "manual":
			check.Status = "manual"
		}
		switch check.Status {
		case "pass":
			recommendation.RuleCounts.Verified++
		case "not_applicable":
			recommendation.RuleCounts.NotApplicable++
		case "fail":
			recommendation.RuleCounts.Verified++
			recommendation.FailedChecks = append(recommendation.FailedChecks, rule.Title)
		case "manual":
			recommendation.RuleCounts.Pending++
			recommendation.ManualChecks = append(recommendation.ManualChecks, rule.Title)
		default:
			recommendation.RuleCounts.WithoutResult++
			recommendation.Incomplete = true
		}
	}
}

// hasOnlyLegacyIdentityRule 用途 识别仍使用合并目录的审核批次。
// 参数 checks 为保存的结论，states 为核验后的执行状态。
// 返回值 有合并规则记录且没有拆分规则记录时为真。
func hasOnlyLegacyIdentityRule(checks map[string]filingaudit.Result, states map[string]string) bool {
	_, legacyCheck := checks[filingaudit.LegacyIdentityRuleID]
	_, legacyState := states[filingaudit.LegacyIdentityRuleID]
	if !legacyCheck && !legacyState {
		return false
	}
	for _, id := range []string{filingaudit.SystemInformationRuleID, filingaudit.UnitInformationRuleID} {
		_, hasCheck := checks[id]
		_, hasState := states[id]
		if hasCheck || hasState {
			return false
		}
	}
	return true
}

// recommendationInputs 用途 将仅在统一结论发布的全面审核发现纳入建议，避免重新计入原有问题。
// 参数 job 为当前批次的持久化问题与卡片。
// 返回值 用于汇总的快照，不改写任务或原问题。
func recommendationInputs(job Job) []filingaudit.Issue {
	if job.Coverage == nil {
		return job.Issues
	}
	issues := slices.Clone(job.Issues)
	for _, card := range job.Coverage.Conclusions {
		// 原文跳转使用冒号分隔批次、来源、问题摘要和序号，卡片前缀只用于复核接口。
		id, ok := strings.CutPrefix(card.ID, "comprehensive:")
		if !ok || len(card.RuleIDs) == 0 {
			continue
		}
		status := "pending"
		if card.Conclusion == "defect" {
			status = "confirmed"
		}
		issues = append(issues, filingaudit.Issue{ID: id, RuleID: card.RuleIDs[0], CheckKey: card.CheckKey,
			Subject: card.Title, Status: status, Kind: status, Source: "summary",
			Message: card.Title + " · " + card.Reason, Evidence: card.Evidence, ReviewLocations: card.ReviewLocations})
	}
	return issues
}
