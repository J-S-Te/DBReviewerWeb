package filingaudit

import (
	"slices"
	"strings"
)

// coalesceSemanticDateCoverage 用途 由同对象矩阵承载日期结论，移除同工序的重复回执和缺口。
// 参数 coverage、docs 为本轮带原件依据的结果和已分隔定级对象的材料。
// 返回值 无。其余日期职责、对象以及独立技术失败单独保留。
func coalesceSemanticDateCoverage(coverage *Coverage, docs []Document) {
	if !slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
		return check.Key == "core_classification_date" || check.Key == "core_commission_date"
	}) {
		return
	}
	for _, object := range semanticObjects(docs) {
		if object.unresolved || len(object.documents) != 2 {
			continue
		}
		filing, reportDoc := object.documents[0], object.documents[1]
		for _, field := range comparedDateFields {
			scope := fieldSubcheckScope(filing, "")
			if !slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
				return check.Key == "core_"+field.id && (check.ScopeKey == scope ||
					field.id == "classification_date" && (check.Message == missingReportDatesMessage || strings.HasPrefix(check.Message, missingClassificationDatePrefix)) &&
						check.target.materialKey() == reportDoc.materialKey())
			}) {
				continue
			}
			coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
				return check.RuleID == "classification_date" && check.Key == crossDateFieldPrefix+field.id &&
					(check.ScopeKey == scope || slices.ContainsFunc(check.Evidence, func(ref Evidence) bool {
						return ref.materialKey() == filing.materialKey()
					}))
			})
			coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
				if gap.SubcheckRuleID != "classification_date" || gap.SubcheckKey != "report_"+field.id {
					return false
				}
				// 未识别报告位置或其他对象留下的待核证据不能用当前矩阵收掉。
				return gap.SubcheckScopeKey == fieldSubcheckScope(reportDoc, "")
			})
		}
	}
}

// representedDateIssue 用途 识别老链路的日期事项是否已由同一原件矩阵子项完整承接。
// 参数 issue、coverage 为候选机器问题及当前批次覆盖回执。
// 返回值 仅匹配同一备案表、同一职责的待核问题，保留已认定的真实冲突。
func representedDateIssue(issue Issue, coverage *Coverage) bool {
	if issue.RuleID != "classification_date" || issue.Status != "pending" || coverage == nil {
		return false
	}
	for _, field := range comparedDateFields {
		if issue.Field != crossDateFieldPrefix+field.id && issue.CheckKey != crossDateFieldPrefix+field.id {
			continue
		}
		for _, check := range coverage.Subchecks {
			if check.Key != "core_"+field.id || check.target.AttachmentID == "" {
				continue
			}
			if slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool {
				return ref.materialKey() == check.target.materialKey()
			}) {
				return true
			}
		}
	}
	return false
}
