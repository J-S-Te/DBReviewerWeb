package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const filingCurrentReportLevelField = "filing_current_report_level"

var reportCountSectionPrefix = regexp.MustCompile(`(?i)^R[0-9]{2}(?:[\s　.．:：、]+|$)`)

// filingCurrentCountLevelSubchecks 用途 核对表一 14 唯一填 1 的级别和同对象报告的 R14 最终等级。
// 参数 docs 为本次预审的原件。
// 返回值 有完整双方证据的回执。定级对象或任一侧实填级别未确认时不生成确定性结论。
func filingCurrentCountLevelSubchecks(docs []Document) []AuditSubcheck {
	formDoc, reportDoc := uniqueFilingReportPair(docs)
	if formDoc == nil || reportDoc == nil || hasAmbiguousObjectNumbers(docs) {
		return nil
	}
	object := dateComparisonObject(*formDoc, *reportDoc)
	if object == "" {
		return nil
	}
	level, refs := filingCurrentCountGrade(*formDoc)
	final, ref := filingCurrentReportGrade(*reportDoc)
	if level == "" || final == "" {
		return nil
	}
	title := "表一 14 分项等级与定级报告 R14 最终安全保护等级"
	statement := fmt.Sprintf("备案表表一 14 中实填 1 的级别为%s，定级报告 R14 最终安全保护等级为%s",
		protectionGradeLabel(level), protectionGradeLabel(final))
	outcome := evaluation{Evidence: append(refs, ref)}
	if level == final {
		outcome.Notes = []string{statement + "，两者一致"}
	} else {
		message := statement + "，两者不一致"
		outcome.Failed = []string{message}
		outcome.findings = []reviewFinding{{
			Kind: "cross_defect", Field: filingCurrentReportLevelField, Code: "R14", Subject: object,
			Place: "表一 14 与报告 R14", Text: message, Source: "local_rules", Evidence: outcome.Evidence,
		}}
	}
	check := plannedFieldSubcheck(*formDoc, "object_number", filingCurrentReportLevelField, title, outcome)
	setFieldOccurrence(&check, *formDoc, refs[1].Location)
	return []AuditSubcheck{check}
}

// filingCurrentCountGrade 用途 从完整的表一 14 数量字段块取得唯一实填 1 所在级别及原件。
// 参数 doc 为带物理单元格信息的备案表。
// 返回值 等级数字和原件中的级别标签与数量值格。栏目重复或分项不完整时为空。
func filingCurrentCountGrade(doc Document) (string, []Evidence) {
	blocks := filingCountBlocks(doc)
	blocks = slices.DeleteFunc(blocks, func(block filingCountBlock) bool { return block.key != filingCurrentCount })
	if len(blocks) != 1 {
		return "", nil
	}
	block := blocks[0]
	total, totalRef, readable := filingPhysicalTotal(doc, block)
	if !readable || total != 1 || !locatedFilingCountEvidence(totalRef) {
		return "", nil
	}
	var outcome evaluation
	counts := filingGradeCounts(doc, &outcome, block)
	if len(counts) != 4 || len(outcome.Manual) != 0 {
		return "", nil
	}
	chosen, sum := 0, 0
	for grade, count := range counts {
		if count > 1 {
			return "", nil
		}
		sum += count
		if count == 1 {
			chosen = grade
		}
	}
	if sum != 1 {
		return "", nil
	}
	return filingCurrentCountGradeEvidence(doc, block.cells, strconv.Itoa(chosen))
}

// filingCurrentCountGradeEvidence 用途 定位已确认级别的标签格和紧随其后的实际数量格。
// 参数 doc、cells、grade 为备案表原件、表一 14 的物理单元格和已核实级别。
// 返回值 有清楚标签和值格的数字级别和两处原文，不能定位时为空。
func filingCurrentCountGradeEvidence(doc Document, cells []filingFormCell, grade string) (string, []Evidence) {
	for i := 2; i < len(cells); i++ {
		label, found := strings.CutSuffix(comparable(cells[i].Text), "定级对象数")
		if !found || levelValue(label) != grade {
			continue
		}
		labelRef := filingCellEvidence(doc, cells[i])
		count, countRef, readable := filingGradeCountCell(doc, cells, i, labelRef)
		if readable && count == 1 && locatedFilingCountEvidence(labelRef) && locatedFilingCountEvidence(countRef) {
			return grade, []Evidence{labelRef, countRef}
		}
	}
	return "", nil
}

// filingCurrentReportGrade 用途 仅从报告 R14 小节读取最终保护等级，优先引用结论表实填格。
// 参数 doc 为带原始段落或表格位置的报告。
// 返回值 唯一最终等级和原件引文，无明确最终值或不同原文冲突时为空。
func filingCurrentReportGrade(doc Document) (string, Evidence) {
	lines := filingCurrentReportConclusionLines(doc)
	fields := append(reportConclusionGrades(doc, lines), readProtectionFields(doc, lines)...)
	var final []value
	for _, field := range fields {
		if field.key != "level" {
			continue
		}
		line := lines[field.line]
		if line.Structure != nil && line.Structure.VerticalMerge == "continue" {
			continue
		}
		if field.line+1 < len(lines) && !strings.Contains(comparable(line.Text), comparable(field.source.Quote)) {
			next := lines[field.line+1]
			if levelValue(next.Text) == field.text && protectionFieldValueFollows(line.Structure, next.Structure) {
				field.source = filingLineEvidence(doc, next, next.Text)
			}
		}
		if locatedFilingCountEvidence(field.source) {
			final = append(final, field.value)
		}
	}
	return uniqueProtectionGrade(final)
}

// filingCurrentReportConclusionLines 用途 从报告正文限定 R14 正式结论小节，排除其它分项。
// 参数 doc 为保留顺序和位置的报告原件。
// 返回值 与原件索引一致的实际 R14 段落，范围外留空。
func filingCurrentReportConclusionLines(doc Document) []Line {
	actual := actualProtectionLines(doc.Lines)
	lines := make([]Line, len(actual))
	var inConclusion bool
	for i, line := range actual {
		if line.Structure == nil || line.Structure.Table == 0 {
			text := strings.TrimSpace(line.Text)
			prefix := headingPrefix.FindString(text)
			code := reportCountSectionPrefix.FindString(text)
			switch {
			case strings.HasPrefix(strings.ToUpper(code), "R14"):
				inConclusion = true
				line.Text = strings.TrimPrefix(text, code)
			case comparable(strings.TrimPrefix(text, prefix)) == reportConclusionTitle:
				inConclusion = true
			case prefix != "" || code != "" || strings.HasPrefix(text, "附录") || strings.HasPrefix(text, "附件"):
				inConclusion = false
			}
		}
		if inConclusion {
			lines[i] = line
		}
	}
	return lines
}

// locatedFilingCountEvidence 用途 确认识别结果同时具有可打开的原件及真实摘录。
// 参数 ref 为表一分项或报告最终等级的候选引用。
// 返回值 附件、位置和摘录均存在时为真。
func locatedFilingCountEvidence(ref Evidence) bool {
	return ref.AttachmentID != "" && ref.Location != "" && ref.Quote != ""
}

const r14SummaryReport = `(?:(?:定级)?报告(?:r14)?(?:结论表)?|r14(?:结论表)?)`
const r14SummaryGrade = `最终(?:安全)?(?:保护)?等级(?:实填值|实填格|实填内容|实填|值)?`
const r14SummaryMissing = `(?:尚)?(?:未见(?:到)?|未读到|未找到|未定位|未填(?:写)?|缺少|缺失|为空|空白)`
const r14SummaryRemedy = `(?:(?:请)?(?:补充或核对|补充并核对|补填|补充|核对)` +
	r14SummaryReport + r14SummaryGrade + `后?|与表一14(?:实填|所填)?(?:第[一二三四五1-5]级|分项等级)?比对)`

var missingR14Summary = regexp.MustCompile(`^` + r14SummaryReport + `(?:的)?(?:` +
	r14SummaryMissing + r14SummaryGrade + `|` + r14SummaryGrade + r14SummaryMissing + `)$`)

var dependentR14Summary = regexp.MustCompile(
	`^(?:无法(?:判断|核对|比对|确认)` + r14SummaryReport + r14SummaryGrade +
		`(?:是否(?:同为|为|一致|相符)(?:第[一二三四五1-5]级)?)?|(?:怎么处理|处理建议|建议)?` +
		r14SummaryRemedy + `)$`)

// reconcileFilingCurrentReportLevel 用途 对账表一 14 已有的本地 R14 回执和模型摘要。
// 参数 checks、plan 为待发布规则和从同一原件快照生成的字段回执。
// 返回值 无，只更新有唯一且可定位的同对象等级回执的编号规则。
func reconcileFilingCurrentReportLevel(checks []Result, plan []AuditSubcheck) {
	var receipt AuditSubcheck
	for _, item := range plan {
		if item.RuleID != "object_number" || item.Key != filingCurrentReportLevelField {
			continue
		}
		if receipt.Key != "" {
			return
		}
		receipt = item
	}
	knownComparison := receipt.Status == "checked" ||
		receipt.Status == "issue_found" && receipt.finding.Kind == "cross_defect"
	if receipt.ScopeKey == "" || !knownComparison || len(receipt.Evidence) != 3 ||
		slices.ContainsFunc(receipt.Evidence, func(ref Evidence) bool { return !locatedFilingCountEvidence(ref) }) ||
		!sameFilingEvidenceDocument(receipt.Evidence[0], receipt.Evidence[1]) ||
		!separateMaterialSources(receipt.Evidence[0], receipt.Evidence[2]) {
		return
	}
	index := slices.IndexFunc(checks, func(check Result) bool { return check.RuleID == "object_number" })
	if index < 0 || !currentReportLevelSummaryInScope(checks[index].Evidence, receipt.Evidence) {
		return
	}
	clearProvenR14MissingSummary(&checks[index], receipt)
}

// currentReportLevelSummaryInScope 用途 防止用同一附件的其他范围或另一份报告证据结清摘要。
// 参数 refs、proof 为原结论的出处与该对对象的已核实双方实填证据。
// 返回值 至少有一处材料引用，且全部引用的材料范围都属于已核对原件时为真。
func currentReportLevelSummaryInScope(refs, proof []Evidence) bool {
	return len(refs) != 0 && !slices.ContainsFunc(refs, func(ref Evidence) bool {
		return ref.AttachmentID == "" || !slices.ContainsFunc(proof, func(actual Evidence) bool {
			return sameFilingEvidenceDocument(ref, actual)
		})
	})
}

// clearProvenR14MissingSummary 用途 删除被同一 R14 实填值证伪的缺失说明及其补填建议。
// 参数 check、receipt 为已确认同范围的编号规则和本地等级回执。
// 返回值 无，独立待核、缺陷和技术占位继续保留。
func clearProvenR14MissingSummary(check *Result, receipt AuditSubcheck) {
	message, changed := removeMissingR14Summary(check.Message)
	findings := make([]reviewFinding, 0, len(check.findings))
	for _, finding := range check.findings {
		if finding.ForRule != "" || (finding.Field != "" && finding.Field != filingCurrentReportLevelField) ||
			(len(finding.Evidence) != 0 && !currentReportLevelSummaryInScope(finding.Evidence, receipt.Evidence)) {
			findings = append(findings, finding)
			continue
		}
		if text, removed := removeMissingR14Summary(finding.Text); removed {
			changed = true
			finding.Text = text
		}
		if finding.Text != "" {
			findings = append(findings, finding)
		}
	}
	if !changed {
		return
	}
	check.Message, check.findings = message, findings
	if receipt.Status == "checked" {
		*check = mergeProvenIssues(*check, Result{Message: "【已核对】" + receipt.Message + "。",
			Evidence: receipt.Evidence})
	}
	updateR14ReconciledStatus(check)
}

// removeMissingR14Summary 用途 仅删除明确声称 R14 最终等级缺失的子句及由它引出的固定待核说明。
// 参数 message 为同一问题卡或规则的说明。
// 返回值 保留其余可独立判断的说明，以及是否移除了旧缺失结论。
func removeMissingR14Summary(message string) (string, bool) {
	clauses := strings.FieldsFunc(message, func(r rune) bool { return strings.ContainsRune("，,。；;\n", r) })
	if !slices.ContainsFunc(clauses, func(clause string) bool {
		return missingR14Summary.MatchString(comparable(issueStatusPrefix.ReplaceAllString(strings.TrimSpace(clause), "")))
	}) {
		return message, false
	}
	var lines []string
	for _, line := range protectionMessageLines(message) {
		parts := strings.FieldsFunc(line, func(r rune) bool { return strings.ContainsRune("，,。", r) })
		kept := slices.DeleteFunc(slices.Clone(parts), func(clause string) bool {
			plain := comparable(issueStatusPrefix.ReplaceAllString(strings.TrimSpace(clause), ""))
			return missingR14Summary.MatchString(plain) || dependentR14Summary.MatchString(plain)
		})
		if len(kept) == len(parts) {
			lines = append(lines, line)
		} else if len(kept) != 0 {
			lines = append(lines, strings.Join(kept, "，")+"。")
		}
	}
	return strings.Join(lines, "\n"), true
}

// updateR14ReconciledStatus 用途 依据尚存独立问题重新判断编号规则原有的待核或缺陷状态。
// 参数 check 为已移除错误缺失说明的编号规则。
// 返回值 无，已核实问题仍保持缺陷，技术执行缺项仍沿用原状态。
func updateR14ReconciledStatus(check *Result) {
	if check.Status != "manual" && check.Status != "fail" {
		return
	}
	if slices.ContainsFunc(protectionMessageLines(check.Message), IsIncompleteRuleMessage) {
		return
	}
	issues := issuesForCheck(*check)
	if slices.ContainsFunc(issues, func(issue Issue) bool { return issue.Status == "confirmed" }) {
		return
	}
	check.Status, check.CrossMaterial = "manual", false
	if len(issues) == 0 {
		check.Status = "pass"
	}
}
