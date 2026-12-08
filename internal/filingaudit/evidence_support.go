package filingaudit

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type filingEvidenceField struct {
	table int
	names []string
}

// 每个模型参与的表内比较只承认对应题签的实填值。表三、表五等
// 确定性字段由本地结构化读取，未进入语义请求。
var filingEvidenceFields = map[string][]filingEvidenceField{
	"filing_industry_identity": {{1, []string{"所属行业", "行业类别"}}},
	"filing_business_description": {{2, []string{"业务描述", "业务情况", "业务功能", "业务类型",
		"地理服务范围", "服务范围", "服务对象"}}},
	"filing_interconnection_consistency": {{2, []string{"网络互联情况"}}},
	"form_report_technology_usage": {
		{2, []string{"采用新技术新应用情况", "新技术新应用", "采用技术情况"}},
		{4, []string{"云计算", "移动互联", "物联网", "工业控制", "大数据"}},
	},
	"filing_report_data_pair": {{6, []string{
		"数据名称", "数据类别", "拟定数据级别", "数据级别", "数据存储位置", "存储位置",
		"单位间数据流转情况", "与其他数据处理者的交互情况", "与其他数据处理者交互情况",
	}}},
}

// semanticEvidenceSupports 用途 校验已通过逐字定位的原文是否属于目标栏位。
// 参数 spec、src、quote 为检查点、服务端原件位置和已匹配的原文。
// 返回值 章节及可识别的栏位归属相符时为真。
func semanticEvidenceSupports(spec checkpointRegistration, src preparedSource, quote string) bool {
	meta := src.Prompt.Metadata
	if meta.DocType == report {
		switch spec.CheckpointID {
		case "report_actual_final_grade", "business_report_grade", "service_report_grade":
			return semanticFactRole(spec.CheckpointID, quote, src.Ref, src, true)
		default:
			return true
		}
	}
	if meta.DocType != form || !semanticFormDependency(spec, meta.SectionCode) {
		return false
	}
	if src.proof == nil {
		return len(filingEvidenceFields[spec.CheckpointID]) == 0 && spec.CheckpointID != unitLeadResponsibilityField
	}
	doc := src.proof.doc
	if spec.CheckpointID == unitLeadResponsibilityField {
		return semanticUnitLeadLocations(doc)[src.Ref.Location]
	}
	fields := filingEvidenceFields[spec.CheckpointID]
	return len(fields) == 0 || slices.ContainsFunc(fields, func(field filingEvidenceField) bool {
		return filingEvidenceValueCell(doc, field, src.Ref)
	})
}

// filingEvidenceValueCell 用途 仅接受已知题签之后同一实体行的实填单元格。
// 参数 doc、field、ref 为完整备案表、目标表号和同义题签、待核原件引用。
// 返回值 引文命中任一目标值格时为真。
func filingEvidenceValueCell(doc Document, field filingEvidenceField, ref Evidence) bool {
	for _, table := range filingSubcheckTables(doc, field.table) {
		for _, row := range table.rows {
			for i, cell := range row.Cells[:len(row.Cells)-1] {
				label := strings.TrimLeft(filingSelectionHeading(cell.Text), "0123456789")
				if !slices.Contains(field.names, label) {
					continue
				}
				next := row.Cells[i+1]
				for j := max(0, next.Line); j < min(next.End, len(doc.Lines)); j++ {
					if doc.Lines[j].Location == ref.Location {
						return true
					}
				}
			}
		}
	}
	return false
}

const contradictoryEvidenceFinding = "conflicting_original_values"
const contradictoryEvidenceMessage = "同一原件中本项实填内容不一致，请核对所列原文。"

// conflictingSemanticFacts 用途 保留单值字段中无法同时成立的原件实填值。
// 参数 checkpoint、facts 为当前检查点和值、角色、原文均已通过校验的候选。
// 返回值 同一材料内实际互相冲突的原件引用。合法的多值职责不走单值检查。
func conflictingSemanticFacts(checkpoint string, facts []value) []Evidence {
	if len(facts) < 2 {
		return nil
	}
	var norm func(string) string
	switch checkpoint {
	case "report_classification_date", "report_commission_date":
		norm = crossComparableDate
	case "report_actual_final_grade", "business_report_grade", "service_report_grade":
		norm = levelValue
	case "report_direct_supervisor":
		norm = responsibilityNameKey
	case "report_unit_name":
		norm = unitComparisonNameKey
	case "report_object_number":
		norm = objectNumberValue
	case "report_system_name":
		norm = dateObjectName
	default:
		return nil
	}
	keys := make(map[materialKey]string)
	conflict := make(map[materialKey]bool)
	for _, fact := range facts {
		key, text := fact.source.materialKey(), norm(fact.text)
		if text == "" {
			continue
		}
		if first, ok := keys[key]; ok && first != text {
			conflict[key] = true
		}
		keys[key] = text
	}
	var refs []Evidence
	for _, fact := range facts {
		if conflict[fact.source.materialKey()] && !slices.Contains(refs, fact.source) {
			refs = append(refs, fact.source)
		}
	}
	return refs
}

// reconcileTypedReportGrades 用途 将公式中已核实的原件等级回填到同一报告的具体字段。
// 参数 coverage、docs 为终态覆盖台账和同批原件。
// 返回值 无。只补结同文档、同角色的模型缺口，独立的矩阵、公式缺陷及冲突继续保留。
func reconcileTypedReportGrades(coverage *Coverage, docs []Document) {
	for _, doc := range docs {
		if doc.Kind != report || doc.AttachmentID == "" {
			continue
		}
		scope := fieldSubcheckScope(doc, "")
		formula := slices.IndexFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
			return item.Key == "core_grade_formula" && item.ScopeKey == scope &&
				(item.Status == "checked" || item.Status == "issue_found") && len(item.Evidence) == 3
		})
		if formula < 0 {
			continue
		}
		refs := coverage.Subchecks[formula].Evidence
		sections := semanticSectionCodes(doc)
		for i, field := range [...]string{"business_report_grade", "service_report_grade", "report_actual_final_grade"} {
			ref, section := refs[i], [...]string{"R09", "R13", "R14"}[i]
			// 复算引文必须同时位于该字段要求的章节，结论表不能代填缺失的分项章节。
			if ref.materialKey() != doc.materialKey() {
				continue
			}
			for j, line := range doc.Lines {
				if line.Location == ref.Location && sections[j] == section {
					settleTypedReportGrade(coverage, doc, field, section, ref)
					break
				}
			}
		}
	}
}

// settleTypedReportGrade 用途 由一个已经使用的等级原件引用覆盖同字段的模型缺口。
// 参数 coverage、doc、field、section、ref 为台账、报告、检查点、章节和确证的原件引用。
// 返回值 无。有冲突或没有同范围缺口时保留原状态。
func settleTypedReportGrade(coverage *Coverage, doc Document, field, section string, ref Evidence) {
	scope := fieldSubcheckScope(doc, "")
	matches := func(gap CoverageGap) bool {
		return gap.SubcheckRuleID == "protection_level" && gap.SubcheckKey == field &&
			gap.SubcheckScopeKey == scope && (gap.Kind == GapKindFieldUnverified || gap.Kind == GapKindModelIncomplete)
	}
	if !slices.ContainsFunc(coverage.Gaps, matches) || slices.ContainsFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return matches(gap) && gap.Reason == contradictoryEvidenceMessage
	}) {
		return
	}
	entry := AuditSubcheck{RuleID: "protection_level", Key: field, ScopeKey: scope,
		Title: section, Status: "checked", Evidence: []Evidence{ref}}
	found := slices.IndexFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.RuleID == entry.RuleID && item.Key == field && item.ScopeKey == scope
	})
	if found >= 0 {
		if coverage.Subchecks[found].Status == "issue_found" {
			return
		}
		coverage.Subchecks[found] = entry
	} else {
		coverage.Subchecks = append(coverage.Subchecks, entry)
	}
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, matches)
}

var matrixDateMention = regexp.MustCompile(`[0-9]{4}\s*[年./-]\s*[0-9]{1,2}\s*[月./-]\s*[0-9]{1,2}\s*日?`)
var matrixLevelMention = regexp.MustCompile(`第?[一二三四五1-5](?:级|等)`)
var matrixCountMention = regexp.MustCompile(`([0-9]+)\s*(?:台|个|组|套|条|张)`)

// typedEvidenceValue 用途 从值或短引文中提取唯一、有效的数值或日期。
// 参数 kind、text 为审核矩阵声明的类型及原件摘录。
// 返回值 可比较的值，多候选、日期非法或纯模板时为空。
func typedEvidenceValue(kind, text string) string {
	text = strings.TrimSpace(text)
	var candidates []string
	switch kind {
	case "date":
		candidates = matrixDateMention.FindAllString(text, 2)
		if len(candidates) == 1 {
			return dateValue(candidates[0])
		}
	case "level":
		if direct := levelValue(text); direct != "" {
			return direct
		}
		candidates = matrixLevelMention.FindAllString(text, 2)
		if len(candidates) == 1 {
			return levelValue(candidates[0])
		}
	case "count":
		if count, err := strconv.ParseUint(text, 10, 32); err == nil {
			return strconv.FormatUint(count, 10)
		}
		matches := matrixCountMention.FindAllStringSubmatch(text, 2)
		if len(matches) == 1 {
			return typedEvidenceValue(kind, matches[0][1])
		}
	}
	return ""
}

// typedComparisonEvidence 用途 核实模型填报的预期和实填分别得到实际原件的值支持。
// 参数 kind、expected、actual、refs 为类型、双边值及已核验引文。
// 返回值 两个可比值不同且能在不同物理引用中复核时为真。
func typedComparisonEvidence(kind, expected, actual string, refs []Evidence) bool {
	left, right := typedEvidenceValue(kind, expected), typedEvidenceValue(kind, actual)
	if left == "" || right == "" || left == right {
		return false
	}
	for _, a := range refs {
		if typedEvidenceValue(kind, a.Quote) != left || !hasPhysicalReviewLocation(a) {
			continue
		}
		for _, b := range refs {
			separate := a.materialKey() != b.materialKey() || a.Location != b.Location
			if separate && hasPhysicalReviewLocation(b) && typedEvidenceValue(kind, b.Quote) == right {
				return true
			}
		}
	}
	return false
}

var causalSubjectText = regexp.MustCompile(`国家安全|社会秩序|公共利益|合法权益|公民|法人|其他组织`)
var causalDegreeText = regexp.MustCompile(`(?:(?:特别)?严重|一般|轻微|重大)(?:的)?(?:损害|影响|后果)`)
var causalConsequenceText = regexp.MustCompile(`导致|造成|引发|中断|停摆|泄露|无法|不能|停止|妨碍|瘫痪`)

type causalEvidenceSlots struct {
	Subject     aiCitation `json:"subject"`
	Degree      aiCitation `json:"degree"`
	Consequence aiCitation `json:"consequence"`
}

// causalEvidenceFor 用途 核验同一报告三个独立原文槽位，允许客体与后果两端对调。
// 参数 spec、job、item、index 为声明、材料范围、回执及其已发来源。
// 返回值 按客体、程度、后果排列的原文和三个槽位是否均可复核。
func causalEvidenceFor(spec checkpointRegistration, job semanticJob, item aiItem,
	index map[string]preparedSource,
) ([]aiCitation, bool) {
	if item.Causal == nil {
		return nil, false
	}
	subject, degree, effect := item.Causal.Subject, item.Causal.Degree, item.Causal.Consequence
	if subject.SourceID == degree.SourceID || subject.SourceID == effect.SourceID || degree.SourceID == effect.SourceID {
		return nil, false
	}
	roles := []aiCitation{subject, degree, effect}
	parent, allowed := causalReportSections(spec)
	var sources []Evidence
	for i, citation := range roles {
		src, quote, ok := semanticJobCitation(job, spec.RuleID, citation, index)
		meta := src.Prompt.Metadata
		if !ok || meta == nil || meta.DocType != report || !slices.Contains(allowed, meta.SectionCode) ||
			src.Ref.Kind != "" || src.Ref.AttachmentID == "" || !hasPhysicalReviewLocation(src.Ref) ||
			causalExampleText.MatchString(src.Prompt.Text) ||
			i == 1 && (meta.SectionCode != parent || !causalDegreeText.MatchString(quote)) {
			return nil, false
		}
		ref := src.Ref
		ref.Quote = src.Prompt.Text
		if slices.ContainsFunc(sources, func(prior Evidence) bool {
			return prior.materialKey() != ref.materialKey() || sameCausalLocation(prior, ref)
		}) {
			return nil, false
		}
		sources = append(sources, ref)
		roles[i].Quote = quote
	}
	if !causalSubjectText.MatchString(roles[0].Quote) || !causalConsequenceText.MatchString(roles[2].Quote) {
		roles[0], roles[2] = roles[2], roles[0]
	}
	return roles, causalSubjectText.MatchString(roles[0].Quote) && causalConsequenceText.MatchString(roles[2].Quote)
}

// sameCausalLocation 用途 检查不同引用是否实际上指向同一份原文。
// 参数 left、right 为同一报告的两个待核原文出处。
// 返回值 Word 原件段落相同，或同一 PDF 位置的证据区域、原文重复时为真。
func sameCausalLocation(left, right Evidence) bool {
	if left.WordAnchor.Paragraph > 0 && right.WordAnchor.Paragraph > 0 {
		return left.WordAnchor == right.WordAnchor
	}
	if left.Location != right.Location {
		return false
	}
	if left.PDFAnchor.Page > 0 || right.PDFAnchor.Page > 0 ||
		left.WordAnchor.Paragraph == 0 && right.WordAnchor.Paragraph == 0 && issuePageLocation.MatchString(left.Location) {
		return left.Quote == right.Quote || left.PDFAnchor.Page > 0 && left.PDFAnchor == right.PDFAnchor
	}
	return true
}

// causalReportSections 用途 确定受损论证前后的客体与程度所在报告章。
// 参数 spec 为已登记因果类型的检查点。
// 返回值 程度所在章节和可为同一论证提供证据的章节集合。
func causalReportSections(spec checkpointRegistration) (string, []string) {
	parent, _, _ := strings.Cut(spec.ReportCheck, "-")
	switch parent {
	case "R08":
		return parent, []string{"R07", "R08"}
	case "R12":
		return parent, []string{"R11", "R12"}
	default:
		return parent, []string{parent}
	}
}

var causalReportedSubject = regexp.MustCompile(`(?:所侵害的客体是|侵害客体为|侵害客体是|所侵害的客体为|侵害的客体是)[^。；]+[。；]?`)
var causalExampleText = regexp.MustCompile(`填表说明|填写说明|例文|例如以下|示例|模板示范`)
var causalConcreteEffect = regexp.MustCompile(`(?:无法|不能|中断|停摆|泄露|停止|妨碍|瘫痪)[^。；！？]{5,}`)

// localCausalEvidence 用途 以实际原文核对报告是否分别写明客体、程度与可识别后果。
// 参数 doc、spec 为同一份定级报告及其当前因果义务。
// 返回值 三处可定位的真实依据。有矛盾、只有空泛后果或角色不明时返回空。
func localCausalEvidence(doc Document, spec checkpointRegistration) []Evidence {
	parent, allowed := causalReportSections(spec)
	sections := semanticSectionCodes(doc)
	var refs [3]Evidence
	var degree string
	for i, line := range doc.Lines {
		if !slices.Contains(allowed, sections[i]) ||
			line.Structure != nil && line.Structure.Table != 0 || causalExampleText.MatchString(line.Text) {
			continue
		}
		if levels := causalDegreeText.FindAllString(line.Text, -1); sections[i] == parent && len(levels) != 0 {
			for _, next := range levels {
				if degree != "" && comparable(degree) != comparable(next) {
					return nil
				}
				degree, refs[1] = next, anchoredFilingLine(doc, line)
			}
		}
		if subject := causalReportedSubject.FindString(line.Text); refs[0].Location == "" &&
			causalSubjectText.MatchString(subject) {
			refs[0] = anchoredFilingLine(doc, line)
		}
		if refs[2].Location == "" && causalConcreteEffect.MatchString(line.Text) {
			refs[2] = anchoredFilingLine(doc, line)
		}
	}
	for i, ref := range refs {
		if !hasPhysicalReviewLocation(ref) || ref.Quote == "" || slices.ContainsFunc(refs[:i], func(prior Evidence) bool {
			return sameCausalLocation(prior, ref)
		}) {
			return nil
		}
	}
	return refs[:]
}
