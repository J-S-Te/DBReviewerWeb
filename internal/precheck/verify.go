package precheck

import (
	"log/slog"
	"slices"
	"strings"

	"grade-business/internal/filingaudit"
)

// PrecheckVerification 描述离线自洽校验发现的一处不一致。
// 用途 让已发布结果可以脱离生成过程被独立核对，避免多层投影静默漂移。
type PrecheckVerification struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	RuleID  string `json:"ruleId,omitempty"`
	IssueID string `json:"issueId,omitempty"`
}

// VerifyPrecheck 用途 对已发布批次做只读自洽校验，不重跑规则、不访问数据库。
// 参数 job 为从批次表读取或发布前组装的审核快照。
// 返回值 发现的不一致清单；未完成或已过期的批次不做校验，返回空。
// 约束 只做结构核对，不判断业务结论对错；历史批次允许缺少新增字段。
func VerifyPrecheck(job Job) []PrecheckVerification {
	if job.Status != "succeeded" || job.Stale {
		return nil
	}
	// 没有覆盖记录时，其余结构化校验都会因为缺少基准而失真，只报这一条。
	if job.Coverage == nil || job.Coverage.Status == "unknown" {
		return []PrecheckVerification{{Code: "coverage_missing", Message: "批次没有记录可核对的覆盖范围"}}
	}
	rules := filingaudit.Rules()
	catalog := make(map[string]bool, len(rules)+1)
	for _, rule := range rules {
		catalog[rule.ID] = true
	}
	// 合并规则是历史目录中的合法标识，仍可能出现在归档批次里。
	catalog[filingaudit.LegacyIdentityRuleID] = true
	legacy := legacyCatalog(job)
	problems := verifyRuleExecutions(job, rules, catalog, legacy)
	problems = append(problems, verifyChecks(job, catalog)...)
	problems = append(problems, verifyIssues(job, catalog)...)
	problems = append(problems, verifyCoverage(job)...)
	problems = append(problems, verifyAdvice(job, rules, legacy)...)
	return problems
}

// gapCodes 用途 汇总缺口类别，保持出现顺序便于前端展示与断言。
// 参数 gaps 为已发布的覆盖缺口。
// 返回值 去重后的缺口类别，未分类缺口跳过。
func gapCodes(gaps []filingaudit.CoverageGap) []string {
	codes := make([]string, 0, len(gaps))
	for _, gap := range gaps {
		if gap.Kind != "" && !slices.Contains(codes, gap.Kind) {
			codes = append(codes, gap.Kind)
		}
	}
	return codes
}

// verifyBeforePublish 用途 在发布终态前做一次只读自洽校验，把问题写进结构化告警。
// 参数 run、status、findings、result 为领取记录、终态、材料发现和审核产物。
// 返回值 无；校验只记录，不阻断发布，避免把历史合法状态误判为故障。
func (s *Service) verifyBeforePublish(run *aiExecution, status string, findings []Finding, result contentResult) {
	if run == nil {
		return
	}
	snapshot := Job{Status: status, Findings: findings, Checks: result.checks, Source: result.source,
		Fallback: result.fallback, Coverage: result.coverage, Issues: result.issues}
	snapshot.Advice = recommendReview(snapshot)
	for _, problem := range VerifyPrecheck(snapshot) {
		slog.Warn("备案预审自洽校验未通过", "filingId", run.filing, "jobId", run.job,
			"code", problem.Code, "ruleId", problem.RuleID, "issueId", problem.IssueID)
	}
}

// verifyRuleExecutions 用途 核对每条规则有且仅有一条执行记录。
// 参数 job、rules、catalog 为审核快照、规则目录和合法规则标识集。
// 返回值 规则执行记录缺失、重复、未知或数量不符的问题。
func verifyRuleExecutions(job Job, rules []filingaudit.Rule, catalog map[string]bool, legacy bool) []PrecheckVerification {
	var problems []PrecheckVerification
	executions := job.Coverage.RuleExecutions
	seen := make(map[string]bool, len(executions))
	for _, execution := range executions {
		switch {
		case !catalog[execution.RuleID]:
			problems = append(problems, PrecheckVerification{Code: "rule_execution_unknown",
				Message: "规则执行记录不在当前规则目录中", RuleID: execution.RuleID})
		case seen[execution.RuleID]:
			problems = append(problems, PrecheckVerification{Code: "rule_execution_duplicate",
				Message: "同一条规则出现多条执行记录", RuleID: execution.RuleID})
		default:
			seen[execution.RuleID] = true
		}
	}
	// 合并规则目录下拆出的两条规则共用一条历史执行记录，数量差异不算漂移。
	if !legacy && len(executions) != len(rules) {
		problems = append(problems, PrecheckVerification{Code: "rule_execution_count",
			Message: "规则执行记录数与规则目录不一致"})
	}
	return problems
}

// verifyChecks 用途 核对规则结论的标识、重复性和证据完整性。
// 参数 job、catalog 为审核快照和合法规则标识集。
// 返回值 结论重复、规则未知或缺少可直接核对引文的问题。
func verifyChecks(job Job, catalog map[string]bool) []PrecheckVerification {
	var problems []PrecheckVerification
	seen := make(map[string]bool, len(job.Checks))
	for _, check := range job.Checks {
		switch {
		case !catalog[check.RuleID]:
			problems = append(problems, PrecheckVerification{Code: "check_unknown",
				Message: "规则结论不在当前规则目录中", RuleID: check.RuleID})
			continue
		case seen[check.RuleID]:
			problems = append(problems, PrecheckVerification{Code: "check_duplicate",
				Message: "同一条规则出现多条结论", RuleID: check.RuleID})
			continue
		}
		seen[check.RuleID] = true
		switch check.Status {
		case "pass", "fail", "not_applicable":
		default:
			continue
		}
		if !hasQuotedEvidence(check.Evidence) {
			problems = append(problems, PrecheckVerification{Code: "conclusion_without_quote",
				Message: "确定性结论缺少可直接核对的原件引文", RuleID: check.RuleID})
		}
	}
	return problems
}

// verifyIssues 用途 核对问题标识、规则归属和已确认缺陷的依据。
// 参数 job、catalog 为审核快照和合法规则标识集。
// 返回值 标识非法、重复、规则未知或已确认缺陷缺少依据的问题。
func verifyIssues(job Job, catalog map[string]bool) []PrecheckVerification {
	var problems []PrecheckVerification
	seen := make(map[string]bool, len(job.Issues))
	for _, issue := range job.Issues {
		if !validIssueID(issue.ID) {
			problems = append(problems, PrecheckVerification{Code: "issue_id_invalid",
				Message: "问题标识不是 64 位小写十六进制摘要", IssueID: issue.ID})
		}
		if issue.ID != "" && seen[issue.ID] {
			problems = append(problems, PrecheckVerification{Code: "issue_id_duplicate",
				Message: "同一问题标识在多条记录中重复", IssueID: issue.ID})
		}
		seen[issue.ID] = true
		if issue.RuleID != "" && !catalog[issue.RuleID] {
			problems = append(problems, PrecheckVerification{Code: "issue_rule_unknown",
				Message: "问题指向的规则不在当前规则目录中", RuleID: issue.RuleID, IssueID: issue.ID})
		}
		if issue.Status == "confirmed" && issue.Kind == "defect" && !hasQuotedEvidence(issue.Evidence) {
			problems = append(problems, PrecheckVerification{Code: "confirmed_issue_without_quote",
				Message: "已确认的缺陷缺少可直接核对的原件引文", RuleID: issue.RuleID, IssueID: issue.ID})
		}
	}
	return problems
}

// verifyCoverage 用途 核对覆盖状态、缺口和覆盖类问题是否互相一致。
// 参数 job 为审核快照。
// 返回值 覆盖状态与缺口矛盾，或覆盖问题没有对应缺口的问题。
func verifyCoverage(job Job) []PrecheckVerification {
	if job.Coverage == nil {
		return nil
	}
	var problems []PrecheckVerification
	if job.Coverage.Status == "complete" && len(job.Coverage.Gaps) != 0 {
		problems = append(problems, PrecheckVerification{Code: "coverage_complete_with_gaps",
			Message: "覆盖状态为完整但存在未完成核验的缺口"})
	}
	for _, issue := range job.Issues {
		if issue.Kind != "coverage" {
			continue
		}
		if !slices.ContainsFunc(job.Coverage.Gaps, func(gap filingaudit.CoverageGap) bool {
			// 问题合并可能给缺口说明追加后缀，按包含关系容忍措辞变化。
			return gap.Reason == issue.Message || strings.Contains(issue.Message, gap.Reason) ||
				strings.Contains(gap.Reason, issue.Message)
		}) {
			problems = append(problems, PrecheckVerification{Code: "coverage_issue_without_gap",
				Message: "待复核问题没有对应的覆盖缺口", IssueID: issue.ID})
		}
	}
	return problems
}

// verifyAdvice 用途 核对建议计数与明细长度是否一致。
// 参数 job、rules 为审核快照和规则目录。
// 返回值 规则计数、已确认或待复核数量与明细不符的问题。
func verifyAdvice(job Job, rules []filingaudit.Rule, legacy bool) []PrecheckVerification {
	advice := job.Advice
	if advice == nil {
		return nil
	}
	var problems []PrecheckVerification
	counts := advice.RuleCounts
	// 合并规则目录只计一次，计数总和会少一条，这是历史口径而非漂移。
	if !legacy && counts.Verified+counts.Pending+counts.NotApplicable+counts.WithoutResult != len(rules) {
		problems = append(problems, PrecheckVerification{Code: "rule_counts_mismatch",
			Message: "规则计数之和与规则目录长度不一致"})
	}
	if advice.ConfirmedIssueCount != len(advice.ConfirmedIssues) {
		problems = append(problems, PrecheckVerification{Code: "confirmed_count_mismatch",
			Message: "已确认问题数与明细长度不一致"})
	}
	if advice.PendingIssueCount != len(advice.PendingIssues) {
		problems = append(problems, PrecheckVerification{Code: "pending_count_mismatch",
			Message: "待复核问题数与明细长度不一致"})
	}
	return problems
}

// legacyCatalog 用途 识别仍使用合并规则目录的历史批次。
// 参数 job 为审核快照。
// 返回值 结论或执行记录中出现合并规则标识时为真。
func legacyCatalog(job Job) bool {
	if job.Coverage != nil {
		for _, execution := range job.Coverage.RuleExecutions {
			if execution.RuleID == filingaudit.LegacyIdentityRuleID {
				return true
			}
		}
	}
	for _, check := range job.Checks {
		if check.RuleID == filingaudit.LegacyIdentityRuleID {
			return true
		}
	}
	return false
}

// hasQuotedEvidence 用途 判断结论是否带有可直接核对的原件引文。
// 参数 evidence 为该结论或问题的来源清单。
// 返回值 至少一条非空引文且不是纯图像定位时为真。
func hasQuotedEvidence(evidence []filingaudit.Evidence) bool {
	return slices.ContainsFunc(evidence, func(ref filingaudit.Evidence) bool {
		return strings.TrimSpace(ref.Quote) != "" && ref.Kind != "image_location"
	})
}

// validIssueID 用途 判断问题标识是否为已发布的 64 位小写十六进制摘要。
// 参数 id 为待检查的问题标识。
// 返回值 长度和小写十六进制字符均符合时为真。
func validIssueID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, ch := range id {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}
