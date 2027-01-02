package precheck

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"grade-business/internal/filingcontract"
)

// Recommendation 汇总当前预审的审核建议及可核对的待办项。
type Recommendation struct {
	Action              string                 `json:"action"`
	Summary             string                 `json:"summary"`
	MissingMaterials    []string               `json:"missingMaterials,omitempty"`
	FailedChecks        []string               `json:"failedChecks,omitempty"`
	ManualChecks        []string               `json:"manualChecks,omitempty"`
	Incomplete          bool                   `json:"incomplete,omitempty"`
	RuleCounts          RuleCounts             `json:"ruleCounts"`
	ConfirmedIssueCount int                    `json:"confirmedIssueCount"`
	PendingIssueCount   int                    `json:"pendingIssueCount"`
	ConfirmedIssues     []filingcontract.Issue `json:"confirmedIssues,omitempty"`
	PendingIssues       []filingcontract.Issue `json:"pendingIssues,omitempty"`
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
		slices.ContainsFunc(job.MaterialReviews, func(material filingcontract.MaterialReview) bool {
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
	var executions []filingcontract.RuleExecution
	if job.Coverage != nil {
		executions = job.Coverage.RuleExecutions
	}
	legacy := job.Issues == nil && (job.Coverage == nil || len(job.Coverage.Conclusions) == 0)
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
func (recommendation *Recommendation) countRules(results []filingcontract.Result, executions []filingcontract.RuleExecution) {
	checks := make(map[string]filingcontract.Result, len(results))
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
	for _, rule := range filingcontract.Rules() {
		if legacyIdentity {
			switch rule.ID {
			case filingcontract.SystemInformationRuleID:
				rule.ID, rule.Title = filingcontract.LegacyIdentityRuleID, filingcontract.LegacyIdentityRuleTitle
			case filingcontract.UnitInformationRuleID:
				continue
			}
		}
		check := checks[rule.ID]
		state := states[rule.ID]
		switch {
		case state == "issue_found":
			check.Status = "fail"
		case check.Status == "" || state == "execution_failed",
			check.Status == "manual" && filingcontract.IsIncompleteRuleMessage(check.Message):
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
func hasOnlyLegacyIdentityRule(checks map[string]filingcontract.Result, states map[string]string) bool {
	_, legacyCheck := checks[filingcontract.LegacyIdentityRuleID]
	_, legacyState := states[filingcontract.LegacyIdentityRuleID]
	if !legacyCheck && !legacyState {
		return false
	}
	for _, id := range []string{filingcontract.SystemInformationRuleID, filingcontract.UnitInformationRuleID} {
		_, hasCheck := checks[id]
		_, hasState := states[id]
		if hasCheck || hasState {
			return false
		}
	}
	return true
}

// recommendationInputs 用途 用终审唯一卡片生成建议，保留历史无卡片批次的兼容入口。
// 参数 job 为预审任务和已发布的覆盖记录。
// 返回值 只读的建议输入，关注项不作为补正依据，冲突转人工复核。
func recommendationInputs(job Job) []filingcontract.Issue {
	if job.Coverage == nil || len(job.Coverage.Conclusions) == 0 {
		return job.Issues
	}
	var issues []filingcontract.Issue
	for _, card := range job.Coverage.Conclusions {
		if card.Conclusion == "pending" && card.ReviewKind == "technical" {
			continue
		}
		status := "pending"
		switch card.Conclusion {
		case "defect":
			status = "confirmed"
		case "pending", "conflict":
		default:
			continue
		}
		var rule string
		if len(card.RuleIDs) > 0 {
			rule = card.RuleIDs[0]
		}
		// 跳转链接以冒号分隔。原问题沿用已有身份，复合卡片按完整标识取摘要。
		id, original := strings.CutPrefix(card.ID, "issue:")
		if !original {
			id = strings.TrimPrefix(card.ID, "comprehensive:")
			if !validIssueID(id) {
				id = fmt.Sprintf("%x", sha256.Sum256([]byte(card.ID)))
			}
		}
		message := strings.Trim(strings.TrimSpace(card.Title)+" · "+strings.TrimSpace(card.Reason), " ·")
		issues = append(issues, filingcontract.Issue{ID: id, RuleID: rule, CheckKey: card.CheckKey,
			Subject: card.Title, Status: status, Kind: status, Source: "summary",
			Message: message, Evidence: card.Evidence, ReviewLocations: card.ReviewLocations})
	}
	return issues
}
