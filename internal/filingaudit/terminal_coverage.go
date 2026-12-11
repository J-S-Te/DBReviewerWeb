package filingaudit

import (
	"slices"
	"strings"
)

const (
	ruleCoverageLocation  = "审核规则"
	incompleteRulesNotice = "部分规则缺少经核验的结论"
	unexecutedRulesPrefix = "AI 未完成规则核验："
)

// settleTerminalCoverage 用途 对账已经完结的规则和有实际原文的语义回执。
// 参数 coverage、checks、docs 为本批覆盖账本、已合并规则和同批材料。
// 返回值 无。保留真实技术失败、必读缺口和证据不足。
func settleTerminalCoverage(coverage *Coverage, checks []Result, docs []Document) {
	if coverage == nil || len(coverage.Gaps) == 0 {
		return
	}
	before := len(coverage.Gaps)
	settleInapplicableRuleGaps(coverage, checks)
	settleSemanticHeadingGaps(coverage, docs)
	if len(coverage.Gaps) < before && len(coverage.Gaps) == 0 &&
		len(coverage.ReadGaps) == 0 && len(coverage.ContractGaps) == 0 &&
		!slices.ContainsFunc(coverage.RuleExecutions, func(entry RuleExecution) bool {
			return entry.Status == "execution_failed"
		}) {
		coverage.Status = "complete"
	}
}

// settleInapplicableRuleGaps 用途 从无原件范围的执行缺口中剔除已判定不适用的规则。
// 参数 coverage、checks 为最终执行状态和业务规则结果。
// 返回值 无。一个汇总中混有真实未执行规则时继续保留其名称和缺口。
func settleInapplicableRuleGaps(coverage *Coverage, checks []Result) {
	titles := make(map[string]bool)
	applicability := make(map[string]bool)
	failed := false
	for _, entry := range coverage.RuleExecutions {
		if entry.Status == "not_applicable" {
			titles[entry.Title] = true
			applicability[entry.RuleID] = true
		}
		failed = failed || entry.Status == "execution_failed"
	}
	if len(applicability) == 0 {
		return
	}
	failed = failed || slices.ContainsFunc(checks, func(check Result) bool {
		return !applicability[check.RuleID] && check.Status == "manual" && IsIncompleteRuleMessage(check.Message)
	})
	for i := range coverage.Gaps {
		gap := &coverage.Gaps[i]
		if gap.Kind != GapKindModelIncomplete || gap.AttachmentID != "" || gap.Location != ruleCoverageLocation {
			continue
		}
		if rest, ok := strings.CutPrefix(gap.Reason, unexecutedRulesPrefix); ok {
			remaining := slices.DeleteFunc(strings.Split(rest, "、"), func(title string) bool {
				return titles[title]
			})
			gap.Reason = ""
			if len(remaining) != 0 {
				gap.Reason = unexecutedRulesPrefix + strings.Join(remaining, "、")
			}
		} else if gap.Reason == incompleteRulesNotice && !failed {
			gap.Reason = ""
		}
	}
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return gap.Kind == GapKindModelIncomplete && gap.Location == ruleCoverageLocation &&
			gap.AttachmentID == "" && gap.Reason == ""
	})
}

// settleSemanticHeadingGaps 用途 核销被已验收语义回执取代的报告章节标题占位。
// 参数 coverage、docs 为本批子项及缺口和原件材料。
// 返回值 无。按完整材料范围隔离对象，正文疑点和具体引文继续保留。
func settleSemanticHeadingGaps(coverage *Coverage, docs []Document) {
	headings := make(map[materialKey]map[string]string)
	for _, doc := range docs {
		if doc.Kind != report {
			continue
		}
		positions := make(map[string]string)
		for _, line := range doc.Lines {
			positions[line.Location] = semanticReportHeading(line.Text)
		}
		headings[doc.materialKey()] = positions
	}
	specs := make(map[semanticPassKey]string)
	for _, spec := range checkpointRegistry {
		if (spec.Mode == aiExtract || spec.Mode == aiSemantic) && spec.ReportCheck != "" {
			section, _, _ := strings.Cut(spec.ReportCheck, "-")
			specs[semanticPassKey{spec.RuleID, spec.CheckpointID}] = section
		}
	}
	passed := make(map[semanticPassKey]map[materialKey]string)
	for _, item := range coverage.Subchecks {
		key := semanticPassKey{item.RuleID, item.Key}
		if item.Status != "checked" || item.partial || specs[key] == "" {
			continue
		}
		for _, ref := range item.Evidence {
			source := ref.materialKey()
			heading, located := headings[source][ref.Location]
			if !located || heading != "" || !hasPhysicalReviewLocation(ref) ||
				strings.TrimSpace(ref.Quote) == "" {
				continue
			}
			if passed[key] == nil {
				passed[key] = make(map[materialKey]string)
			}
			passed[key][source] = item.Title + "待人工核验"
		}
	}
	settledHeading := func(key semanticPassKey, ref Evidence, message string) bool {
		source := ref.materialKey()
		titleNotice, settled := passed[key][source]
		return settled && headings[source][ref.Location] == specs[key] &&
			(message == titleNotice || isFieldReceiptPlaceholder(key.key, message))
	}
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		if item.Status != "insufficient_evidence" || HasDirectQuote(item.Evidence) {
			return false
		}
		key := semanticPassKey{item.RuleID, item.Key}
		return settledHeading(key, item.target, item.Message) &&
			!slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
				return !settledHeading(key, ref, item.Message)
			})
	})
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		if gap.Kind != GapKindFieldUnverified &&
			(gap.Kind != GapKindModelIncomplete || !isFieldReceiptPlaceholder(gap.SubcheckKey, gap.Reason)) {
			return false
		}
		key := semanticPassKey{gap.SubcheckRuleID, gap.SubcheckKey}
		ref := Evidence{AttachmentID: gap.AttachmentID, FileName: gap.FileName, ScopeID: gap.ScopeID,
			Location: gap.Location}
		if !settledHeading(key, ref, gap.Reason) {
			return false
		}
		return !slices.ContainsFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
			return item.RuleID == key.rule && item.Key == key.key && item.ScopeKey == gap.SubcheckScopeKey &&
				item.Status == "insufficient_evidence" && HasDirectQuote(item.Evidence)
		})
	})
}
