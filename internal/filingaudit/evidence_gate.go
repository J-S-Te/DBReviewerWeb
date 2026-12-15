package filingaudit

import (
	"slices"
	"strings"
)

// unsupportedConclusionMessage 说明通过类结论因缺少可直接核对的原件依据而降为待核实。
const unsupportedConclusionMessage = "缺少可直接核对的原件依据，请人工核实。"

// unlocatedDefectMessage 说明模型明确给出的缺陷缺少可精确定位的引文，仍须暴露给审核员。
const unlocatedDefectMessage = "引文位置待人工核对。"

// fieldRelationUnverifiedMessage 表示模型没有给出可核验的字段对应关系。
const fieldRelationUnverifiedMessage = "未返回可核验的字段对应关系"

const unlocatedFieldGapReason = "模型未返回可核验的字段对应关系，需人工核对原件字段。"
const unlocatedDefectGapReason = "模型明确给出缺陷，但引文未能在原件范围内精确定位，需人工核对。"

// AttachUnlocatedDefectGaps 用途 为保留的模型缺陷补可见的人工定位缺口。
// 参数 checks 为规则结果，coverage 为本次覆盖账本，docs 为本轮可定位的原件。
// 返回值 无；只在 coverage 上追加带规则归属的 field_unverified 缺口。
func AttachUnlocatedDefectGaps(checks []Result, coverage *Coverage, docs ...Document) {
	if coverage == nil {
		return
	}
	var locator *evidenceLocator
	verified := func(refs []Evidence) bool {
		if !HasDirectQuote(refs) {
			return false
		}
		// 终审早于统一定位，按需复用同一套原件回查规则，不能把有摘录直接当成已验证。
		if len(docs) > 0 {
			if locator == nil {
				locator = newEvidenceLocator(docs)
			}
			refs = locator.locate(refs)
		}
		return !slices.ContainsFunc(refs, func(ref Evidence) bool {
			return ref.HasDirectQuote() && ref.VerificationStatus != evidenceVerified
		})
	}
	for index := range checks {
		check := &checks[index]
		if check.Status == "manual" && strings.Contains(check.Message, fieldRelationUnverifiedMessage) {
			key := ""
			if len(check.CheckKeys) == 1 {
				key = check.CheckKeys[0]
			}
			coverage.recordGap(CoverageGap{Kind: GapKindFieldUnverified,
				Reason:         unlocatedFieldGapReason,
				SubcheckRuleID: check.RuleID, SubcheckKey: key})
			continue
		}
		if check.Status != "fail" {
			continue
		}
		// 按具体发现归属缺口。规则级证据可能同时含本地缺陷、图像和多个模型字段。
		structured := false
		for _, finding := range check.findings {
			if finding.Kind != "defect" && finding.Kind != "cross_defect" {
				continue
			}
			structured = true
			if finding.Source == "local_rules" || finding.Kind == "cross_defect" ||
				verified(finding.Evidence) {
				continue
			}
			coverage.recordGap(CoverageGap{Kind: GapKindFieldUnverified, Reason: unlocatedDefectGapReason,
				SubcheckRuleID: check.RuleID, SubcheckKey: firstNonEmpty(finding.CheckKey, finding.Field),
				SubcheckScopeKey: finding.AuditScope})
		}
		if structured || !strings.Contains(check.Message, unlocatedDefectMessage) && verified(check.Evidence) {
			continue
		}
		if !strings.Contains(check.Message, unlocatedDefectMessage) {
			if strings.TrimSpace(check.Message) == "" {
				check.Message = unlocatedDefectMessage
			} else {
				check.Message = strings.TrimSpace(strings.TrimRight(check.Message, "。")) + "；" + unlocatedDefectMessage
			}
		}
		key := ""
		if len(check.CheckKeys) == 1 {
			key = check.CheckKeys[0]
		}
		coverage.recordGap(CoverageGap{Kind: GapKindFieldUnverified, Reason: unlocatedDefectGapReason,
			SubcheckRuleID: check.RuleID, SubcheckKey: key})
	}
}

// HasDirectQuote 用途 判断单条依据是否带有可直接核对的原件引文。
// 参数 无。
// 返回值 有非空引文且不是纯图像定位时为真。
func (ref Evidence) HasDirectQuote() bool {
	return ref.Kind != "image_location" && strings.TrimSpace(ref.Quote) != ""
}

// HasDirectQuote 用途 判断一组依据里是否至少有一条可直接核对的原件引文。
// 参数 evidence 为结论或问题的来源清单。
// 返回值 至少一条满足单条判定时为真。
func HasDirectQuote(evidence []Evidence) bool {
	return slices.ContainsFunc(evidence, Evidence.HasDirectQuote)
}

// EnforceCoverageGapState 用途 在结论发布前把命中执行缺口的 fail 锁回 manual。
// 参数 checks、coverage 为已合并规则结果和本批覆盖账本。
// 返回值 同一批结果；任何命中 field/model/visual 缺口的同源缺陷均不得保持 fail。
func EnforceCoverageGapState(checks []Result, coverage *Coverage) []Result {
	if coverage == nil {
		return checks
	}
	for index := range checks {
		check := &checks[index]
		if check.Status != "fail" && !strings.Contains(check.Message, fieldRelationUnverifiedMessage) &&
			!strings.Contains(check.Message, unlocatedDefectMessage) {
			continue
		}
		if mustRemainManual(*check, coverage) {
			check.Status = "manual"
		}
	}
	return checks
}

func mustRemainManual(check Result, coverage *Coverage) bool {
	if strings.Contains(check.Message, fieldRelationUnverifiedMessage) ||
		strings.Contains(check.Message, unlocatedDefectMessage) {
		return true
	}
	for _, gap := range coverage.Gaps {
		switch gap.Kind {
		case GapKindFieldUnverified, GapKindModelIncomplete, GapKindVisualUnverified:
		default:
			continue
		}
		if gap.SubcheckRuleID != "" && gap.SubcheckRuleID != check.RuleID {
			continue
		}
		if gap.SubcheckKey != "" {
			if len(check.CheckKeys) == 0 || !slices.Contains(check.CheckKeys, gap.SubcheckKey) {
				continue
			}
		}
		if gap.Location == "" {
			if len(check.CheckKeys) != 0 && gap.SubcheckKey != "" {
				return true
			}
			continue
		}
		if len(check.Evidence) == 0 {
			continue
		}
		if slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
			return ref.Location == gap.Location || visualLocationIncludes(gap.Location, ref.Location)
		}) {
			return true
		}
	}
	return false
}

// EnforceEvidenceBoundResults 用途 对通过类结论执行证据门槛；模型明确缺陷不得被静默降为通过。
// 参数 results 为已合并本地与模型结论的规则结果。
// 返回值 同一批结果；无引文的通过/不适用改为 manual，无引文的 fail 保留并注明位置待核。
// 约束：仅图像位置或批准说明不算可直接核对的文字依据。
func EnforceEvidenceBoundResults(results []Result) []Result {
	for index := range results {
		check := &results[index]
		switch check.Status {
		case "pass", "not_applicable", "fail":
		default:
			continue
		}
		if strings.Contains(check.Message, fieldRelationUnverifiedMessage) {
			check.Status = "manual"
			continue
		}
		if hasAuditProof(*check) || HasSealFormatProof(*check) {
			continue
		}
		if check.Status == "fail" {
			message := strings.TrimSpace(strings.TrimRight(check.Message, "。"))
			if !strings.Contains(message, unlocatedDefectMessage) {
				if message == "" {
					message = unlocatedDefectMessage
				} else {
					message += "；" + unlocatedDefectMessage
				}
			}
			check.Message = message
			continue
		}
		check.Status = "manual"
		message := strings.TrimSpace(strings.TrimRight(check.Message, "。"))
		if message == "" {
			check.Message = unsupportedConclusionMessage
			continue
		}
		if strings.Contains(message, unsupportedConclusionMessage) {
			check.Message = message + "。"
			continue
		}
		check.Message = message + "；" + unsupportedConclusionMessage
	}
	return results
}
