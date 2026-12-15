package filingaudit

import (
	"slices"
	"strings"
)

var commissionDateSignals = []string{
	"投入运行", "投运", "上线", "投入使用", "启用", "正式运行", "试运行", "投入运营",
	"运营日期", "开始运营", "投产", "运行日期", "运行时间", "投用", "运行于", "开始运行",
	"投入生产", "开始对外", "正式对外", "开始提供服务", "正式提供服务", "投入试用", "开通日期",
}

// reportOmitsCommissionDate 用途 仅对结构可读、未声明投运时间的报告免做可选的双边比较。
// 参数 doc 为与备案表配对的定级报告，含原始章节和定位信息。
// 返回值 正文和结论均可定位且全文没有投运线索时为真，残缺材料和含糊表述仍需核对。
func reportOmitsCommissionDate(doc Document) bool {
	if doc.Kind != report || !readableDateMaterial(doc) {
		return false
	}
	var chapter string
	var subject, composition, conclusion bool
	for _, line := range doc.Lines {
		text := strings.TrimSpace(line.Text)
		if containsOne(fieldText(text), commissionDateSignals) {
			return false
		}
		if heading := semanticReportHeading(text); heading != "" {
			chapter = heading
			continue
		}
		if text == "" || line.Location == "" {
			continue
		}
		switch chapter {
		case "R01":
			subject = true
		case "R02":
			composition = true
		case "R14":
			conclusion = true
		}
	}
	return subject && composition && conclusion && len(coreCommissionDates(doc)) == 0
}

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

// reconcileSettledDateSummary 用途 纠正日期已核而旧规则摘要仍显示待核的结论。
// 参数 check、coverage、docs 为当前规则、权威原子回执和同版原件。
// 返回值 无。仅以同对象、有双边原据的回执替换旧待核结论。
func reconcileSettledDateSummary(check *Result, coverage *Coverage, docs []Document) {
	if check.RuleID != "classification_date" || check.Status != "manual" || coverage == nil {
		return
	}
	objects := semanticObjects(docs)
	if len(objects) == 0 {
		return
	}
	isLegacy := func(line string) bool {
		for _, field := range comparedDateFields {
			if auditIssueTextKey(line) == auditIssueTextKey(
				"已定位备案表实填"+field.label+"，报告的同对象、同口径日期仍待核对。") {
				return true
			}
		}
		return false
	}
	lines := protectionMessageLines(check.Message)
	if !slices.ContainsFunc(lines, isLegacy) || slices.ContainsFunc(coverage.RuleExecutions, func(row RuleExecution) bool {
		return row.RuleID == check.RuleID && (row.Status == "execution_failed" || row.Status == "issue_found")
	}) {
		return
	}
	for _, object := range objects {
		if !settledDateObject(object, coverage.Subchecks) {
			return
		}
	}
	check.Message = strings.Join(slices.DeleteFunc(lines, isLegacy), "\n")
	if check.Message != "" || slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Kind != "checked"
	}) || slices.ContainsFunc(coverage.Subchecks, func(receipt AuditSubcheck) bool {
		return receipt.RuleID == check.RuleID && receipt.Status != "checked" && receipt.Status != "not_applicable"
	}) || slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return gap.SubcheckRuleID == check.RuleID
	}) {
		return
	}
	for i, row := range coverage.RuleExecutions {
		if row.RuleID == check.RuleID && row.Status == "insufficient_evidence" {
			coverage.RuleExecutions[i].Status = "checked"
		}
	}
	check.Status, check.Message = "pass", "备案表与定级报告的定级时间和投入运行时间已核对。"
	for _, receipt := range coverage.Subchecks {
		if receipt.Key == "core_commission_date" && receipt.Status == "not_applicable" {
			check.Message = "定级日期已核对，报告未声明投运日期，投运日期比对不适用。"
		}
		if receipt.RuleID == check.RuleID && strings.HasPrefix(receipt.Key, "core_") {
			check.Evidence = appendUniqueTopologyEvidence(check.Evidence, receipt.Evidence...)
		}
	}
}

// settledDateObject 用途 检查同一对象的日期依据和报告未声明投运日期时的适用性。
// 参数 object、receipts 为成对材料和本批日期回执。
// 返回值 两项均已核对或可选投运日期确实不适用时为真。
func settledDateObject(object semanticObject, receipts []AuditSubcheck) bool {
	if object.unresolved || len(object.documents) != 2 {
		return false
	}
	filing, design := object.documents[0], object.documents[1]
	for _, field := range comparedDateFields {
		verified := slices.ContainsFunc(receipts, func(receipt AuditSubcheck) bool {
			if receipt.Key != "core_"+field.id || receipt.partial {
				return false
			}
			if receipt.Key == "core_commission_date" && receipt.Status == "not_applicable" {
				return len(receipt.Evidence) == 1 && receipt.Evidence[0].materialKey() == filing.materialKey() &&
					receipt.Evidence[0].Location != "" && receipt.Evidence[0].HasDirectQuote() && reportOmitsCommissionDate(design)
			}
			if receipt.Status != "checked" {
				return false
			}
			var left, right bool
			for _, ref := range receipt.Evidence {
				if strings.TrimSpace(ref.Quote) != "" && ref.Location != "" {
					left = left || ref.materialKey() == filing.materialKey()
					right = right || ref.materialKey() == design.materialKey()
				}
			}
			return left && right
		})
		if !verified {
			return false
		}
	}
	return true
}
