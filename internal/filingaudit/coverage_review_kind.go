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
	coverage.routePendingCards()
	return incomplete
}

// reviewKind 用途 按登记的执行方式与同范围实证分流，区分本地人工待核和未执行的模型任务。
// 参数 checks 为本次结算后的字段和图像回执。
// 返回值 external 表示名录或台账待查，material 表示材料待核，technical 表示核验未完成。
func (gap CoverageGap) reviewKind(checks []AuditSubcheck) string {
	if gap.SubcheckScopeKey == "" || gap.SubcheckKey == "" || gap.Reason == unlocatedDefectGapReason ||
		strings.Contains(gap.Reason, fieldRelationUnverifiedMessage) || gap.Reason == approvedImageCoverageReason {
		return "technical"
	}
	for _, check := range checks {
		sameFigure := gap.Kind == GapKindVisualUnverified && gap.SubcheckKey == "report_topology_scope" &&
			strings.HasPrefix(check.Key, "topology_visual_")
		if (!sameFigure && check.ScopeKey != gap.SubcheckScopeKey) || check.RuleID != gap.SubcheckRuleID ||
			check.Status != "insufficient_evidence" || len(check.Evidence) == 0 {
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
			if check.Key == topologyAssetIdentityField && !slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
				return topologyImageObservation(ref) && gap.AttachmentID == ref.AttachmentID && gap.ScopeID == ref.ScopeID &&
					gap.FileName == maskPersonalData(ref.FileName) && gap.Location == ref.Location
			}) {
				continue
			}
			if strings.HasPrefix(check.Key, "filing_directory_") ||
				check.Key == filingUnitNameSpec.key && strings.Contains(gap.Reason, "名录") {
				return "external"
			}
			// 本地规则即使已读完全部实填值，仍可因业务条件不明而置 partial。
			// 同一标记在模型回执中可能表示只核验了部分内容，不能视为完成。
			if check.partial && codeCheckpointKeys[check.Key] == "" {
				continue
			}
			return "material"
		case GapKindVisualUnverified:
			if check.partial {
				continue
			}
			// 发布定位后正文可能排在原图之前，必须回查同件同图的实际观察。
			if (check.Key == gap.SubcheckKey || sameFigure) && slices.ContainsFunc(check.Evidence, func(image Evidence) bool {
				return image.Kind == "image" && image.HasDirectQuote() && image.AttachmentID != "" && image.Location != "" &&
					gap.AttachmentID == image.AttachmentID && gap.Location == image.Location &&
					(!sameFigure || image.ScopeID == gap.ScopeID && image.FileName == gap.FileName)
			}) {
				return "material"
			}
		}
	}
	return "technical"
}

// routePendingCards 用途 将核验去向传给终审卡，避免展示端再根据证据条数猜测。
// 参数 无，使用同批次已结清的规则、检查点及对象范围。
// 返回值 无，多个来源以尚未完成的核验优先，原始回执不变。
func (coverage *Coverage) routePendingCards() {
	type scope struct{ rule, check, key string }
	priority := map[string]int{"material": 1, "external": 2, "technical": 3}
	kinds := make(map[scope]string, len(coverage.Gaps))
	for _, gap := range coverage.Gaps {
		if gap.SubcheckKey == "" || gap.SubcheckScopeKey == "" {
			continue
		}
		key := scope{gap.SubcheckRuleID, gap.SubcheckKey, gap.SubcheckScopeKey}
		if priority[gap.ReviewKind] > priority[kinds[key]] {
			kinds[key] = gap.ReviewKind
		}
	}
	for i := range coverage.Conclusions {
		card := &coverage.Conclusions[i]
		card.ReviewKind = ""
		if card.Conclusion != "pending" {
			continue
		}
		for _, rule := range card.RuleIDs {
			kind := kinds[scope{rule, card.CheckKey, card.ScopeKey}]
			if priority[kind] > priority[card.ReviewKind] {
				card.ReviewKind = kind
			}
		}
		if card.ReviewKind == "" {
			card.ReviewKind = "technical"
			if !card.unlocated && slices.ContainsFunc(card.Evidence, func(ref Evidence) bool {
				return ref.AttachmentID != "" && ref.Location != "" &&
					(ref.Kind == "image" || ref.HasDirectQuote() && hasPhysicalReviewLocation(ref))
			}) {
				card.ReviewKind = "material"
			}
		}
	}
}
