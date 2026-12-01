package precheck

import (
	"slices"
	"strings"

	"grade-business/internal/filingaudit"
)

// Recommendation 汇总当前预审的审核建议及可核对的待办项。
type Recommendation struct {
	Action           string   `json:"action"`
	Summary          string   `json:"summary"`
	MissingMaterials []string `json:"missingMaterials,omitempty"`
	FailedChecks     []string `json:"failedChecks,omitempty"`
	ManualChecks     []string `json:"manualChecks,omitempty"`
	Incomplete       bool     `json:"incomplete,omitempty"`
}

// recommendReview 从当前已完成任务的缺件与内容检查得出建议。
// 参数 job 为携带结果和过期状态的预审任务。
// 返回值 当前任务的审核建议及简明结论，未完成或已过期时为空。
func recommendReview(job Job) *Recommendation {
	if job.Status != "succeeded" || job.Stale {
		return nil
	}
	recommendation := &Recommendation{Action: "pass"}
	coverageUncertain := job.Coverage == nil ||
		job.Coverage.Status != "complete" || len(job.Coverage.Gaps) != 0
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
	catalog := filingaudit.Rules()
	checks := make(map[string]filingaudit.Result, len(job.Checks))
	for _, check := range job.Checks {
		if previous, exists := checks[check.RuleID]; exists {
			recommendation.Incomplete = true
			if previous.Status == "fail" {
				continue
			}
		}
		checks[check.RuleID] = check
	}
	var defects, pending []string
	for _, rule := range catalog {
		check := checks[rule.ID]
		switch check.Status {
		case "pass", "not_applicable":
		case "fail":
			recommendation.FailedChecks = append(recommendation.FailedChecks, rule.Title)
			defects = append(defects, conclusionDetail(check, rule.Title+"存在不符合项"))
		case "manual":
			recommendation.ManualChecks = append(recommendation.ManualChecks, rule.Title)
			pending = append(pending, conclusionDetail(check, rule.Title))
		default:
			recommendation.Incomplete = true
		}
	}
	switch {
	case len(recommendation.MissingMaterials) > 0 || len(recommendation.FailedChecks) > 0:
		recommendation.Action = "correct"
	case recommendation.Incomplete || len(recommendation.ManualChecks) > 0 ||
		coverageUncertain ||
		job.MaterialReviewTotal > 0 && job.Source != "deepseek":
		recommendation.Action = "manual_review"
	}
	recommendation.Summary = recommendationSummary(recommendation, job, coverageUncertain, defects, pending)
	return recommendation
}
