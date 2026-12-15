package filingaudit

import (
	"slices"
	"strings"
)

// classifyReviewGaps 用途 独立标记可人工处理的业务待核与缺少有效执行回执的技术缺口。
// 参数 无。
// 返回值 仍有未执行或无法验收的核验时为真，保留每条原始缺口及覆盖状态。
func (coverage *Coverage) classifyReviewGaps() bool {
	incomplete := coverage.Status == "unknown" || coverage.Status != "complete" && len(coverage.Gaps) == 0
	for _, rule := range coverage.RuleExecutions {
		if rule.Status == "execution_failed" {
			incomplete = true
		}
	}
	for i := range coverage.Gaps {
		gap := &coverage.Gaps[i]
		gap.ReviewKind = gap.reviewKind(coverage.Subchecks)
		incomplete = incomplete || gap.ReviewKind == "technical"
	}
	return incomplete
}

// reviewKind 用途 仅将同规则、同范围、已有实际取证的业务疑点分流，未知失败保守保留。
// 参数 checks 为本次结算后的字段和图像回执。
// 返回值 external 表示名录或台账待查，material 表示材料待核，technical 表示核验未完成。
func (gap CoverageGap) reviewKind(checks []AuditSubcheck) string {
	if gap.SubcheckScopeKey == "" || gap.SubcheckKey == "" || gap.Reason == unlocatedDefectGapReason ||
		strings.Contains(gap.Reason, fieldRelationUnverifiedMessage) || gap.Reason == approvedImageCoverageReason {
		return "technical"
	}
	for _, check := range checks {
		if check.ScopeKey != gap.SubcheckScopeKey || check.RuleID != gap.SubcheckRuleID ||
			check.Status != "insufficient_evidence" || check.partial || len(check.Evidence) == 0 {
			continue
		}
		switch gap.Kind {
		case GapKindFieldUnverified:
			if check.Key != gap.SubcheckKey || !slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
				return ref.AttachmentID != "" && (gap.AttachmentID == "" || ref.AttachmentID == gap.AttachmentID) &&
					ref.HasDirectQuote() && hasPhysicalReviewLocation(ref)
			}) {
				continue
			}
			if strings.HasPrefix(check.Key, "filing_directory_") ||
				check.Key == filingUnitNameSpec.key && strings.Contains(gap.Reason, "名录") {
				return "external"
			}
			return "material"
		case GapKindVisualUnverified:
			image := check.Evidence[0]
			if (check.Key == gap.SubcheckKey || gap.SubcheckKey == "report_topology_scope" && check.Key == topologyDimensionKey("links")) &&
				image.Kind == "image" && image.HasDirectQuote() && image.AttachmentID != "" && image.Location != "" &&
				gap.AttachmentID == image.AttachmentID && gap.Location == image.Location {
				return "material"
			}
		}
	}
	return "technical"
}
