package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var checkedUnitSelectionMark = strings.NewReplacer("☒", "☑", "✓", "☑", "✔", "☑", "√", "☑")

type unitSelectionNotice int

const (
	unitSelectionOtherNotice unitSelectionNotice = iota
	unitSelectionCountNotice
	unitSelectionProofNotice
)

var unitTypeRecapStart = regexp.MustCompile(`^(?:备案表)?表一12(?:单位类型|单位类别)?(?:仅勾选|仅见|可见|实填)$`)
var unitTypeProofRecap = regexp.MustCompile(`^(?:其是否正确)?(?:缺少|缺乏)(?:可信)?法人登记依据$`)
var unitNamedTypeProofRecap = regexp.MustCompile(
	`^(?:与)?单位名称(.+?)(?:是否属(?:于)?([\p{Han}]+?)缺少法人登记依据|的法人登记性质缺少对应依据)$`)
var industryRecapStart = regexp.MustCompile(`^(?:备案表)?表一13(?:行业类别|行业类型)?(?:可见|仅见|勾选|实填)$`)
var industryCountRecap = regexp.MustCompile(
	`^(?:仅据本轮摘录无法确认是否另有勾选|本轮摘录未见其余选项无法确认是否仅勾选一项|其余分段未见勾选标记待核对是否仅此一项)$`)

// reconcileUnitSelectionTerminalSummary 用途 将同一物理栏的模型复述及补正动作归回字段卡。
// 参数 check 为单位信息终态规则，docs 为用于本次预审的完整原件。
// 返回值 无。证明范围不唯一时保留原有待核和问题。
func reconcileUnitSelectionTerminalSummary(check *Result, docs []Document) {
	if check.RuleID != UnitInformationRuleID {
		return
	}
	var doc Document
	for _, candidate := range docs {
		if candidate.Kind == form {
			if doc.Kind == form {
				return
			}
			doc = candidate
		}
	}
	tables := filingSubcheckTables(doc, 1)
	if len(tables) != 1 {
		return
	}
	names := identityFieldReadings(doc, filingUnitNameSpec)
	for _, field := range []unitSelectionField{unitTypeSelection, unitIndustrySelection} {
		row := readUnitSelectionRow(doc, tables[0], field)
		if row.complete && len(row.marks) == 1 {
			reconcileUnitSelectionField(check, row, names)
		}
	}
}

// reconcileUnitSelectionField 用途 消除已证明的勾选数量复述，保留一张对应证据不足卡。
// 参数 check 为单位信息结果，row 为确认过的原件字段，names 为同一物理表的备案单位名称。
// 返回值 无。独立冲突、技术缺项和其他字段不参与归并。
func reconcileUnitSelectionField(check *Result, row unitSelectionRow, names []identityFieldReading) {
	var name identityFieldReading
	if len(names) == 1 {
		name = names[0]
	}
	proofNeeded := false
	lines := protectionMessageLines(check.Message)
	keepLine := func(line string) bool {
		notice := unitSelectionNoticeFor(row, name.text, line)
		proofNeeded = proofNeeded || notice == unitSelectionProofNotice
		return notice == unitSelectionOtherNotice
	}
	var remaining []string
	for _, line := range lines {
		if keepLine(line) {
			remaining = append(remaining, line)
		}
	}
	findings := slices.DeleteFunc(slices.Clone(check.findings), func(finding reviewFinding) bool {
		return unitSelectionFindingInScope(finding, row, name) && !keepLine(finding.Text)
	})
	if len(remaining) == len(lines) && len(findings) == len(check.findings) {
		return
	}
	check.Message, check.findings = strings.Join(remaining, "\n"), findings
	if proofNeeded {
		appendUnitSelectionProof(check, row)
	}
}

// unitSelectionNoticeFor 用途 识别已证实的选项数量复述或同栏独立证据补正。
// 参数 row 为唯一可读栏、name 为同表单位、message 为一条旧说明。
// 返回值 纯数量待核、业务缺证或无需归并的独立说明。
func unitSelectionNoticeFor(row unitSelectionRow, name, message string) unitSelectionNotice {
	text := auditIssueTextKey(message)
	if row.field.ordinal == "12" {
		switch text {
		case "补充单位类型法人登记依据", "按法人登记性质确认单位类型改选或补充说明":
			return unitSelectionProofNotice
		}
	} else {
		switch text {
		case "核对行业类别是否仅勾选一项":
			return unitSelectionCountNotice
		case "按实际所属行业核对行业类别勾选":
			return unitSelectionProofNotice
		}
	}
	option := unitSelectionComparisonText(row.marks[0].Quote)
	before, after, found := strings.Cut(unitSelectionComparisonText(text), option)
	if !found {
		return unitSelectionOtherNotice
	}
	if row.field.ordinal == "12" && unitTypeRecapStart.MatchString(before) {
		if unitTypeProofRecap.MatchString(after) {
			return unitSelectionProofNotice
		}
		match := unitNamedTypeProofRecap.FindStringSubmatch(after)
		if len(match) > 0 && match[1] == comparable(name) &&
			(match[2] == "" || strings.HasSuffix(option, match[2])) {
			return unitSelectionProofNotice
		}
	}
	if row.field.ordinal == "13" && industryRecapStart.MatchString(before) && industryCountRecap.MatchString(after) {
		return unitSelectionCountNotice
	}
	return unitSelectionOtherNotice
}

// unitSelectionComparisonText 用途 统一同义勾选字形和排版，保留编号及选项名称。
// 参数 text 为原件引文或对应的审核复述。
// 返回值 用于同一实际选项对账的文本。
func unitSelectionComparisonText(text string) string {
	return comparable(checkedUnitSelectionMark.Replace(text))
}

// unitSelectionFindingInScope 用途 确认旧结构化卡只引用这一实填栏和同表单位名称。
// 参数 finding 为原结构化问题，row 为原件字段，name 为可核实的本表单位名称。
// 返回值 待归并事项有本字段实填锚点，所有其他引用也落在允许的原件范围内时为真。
func unitSelectionFindingInScope(finding reviewFinding, row unitSelectionRow, name identityFieldReading) bool {
	if finding.ForRule != "" || finding.TerminalIdentity != "" || finding.Source == "human" ||
		!unitSelectionFieldMatches(finding.Field, row.field) {
		return false
	}
	mark := row.marks[0]
	found := false
	for _, ref := range finding.Evidence {
		if ref.materialKey() != mark.materialKey() || ref.Kind == "image" || ref.Kind == "image_location" {
			return false
		}
		if ref.Location == mark.Location &&
			strings.Contains(unitSelectionComparisonText(ref.Quote), unitSelectionComparisonText(mark.Quote)) {
			found = true
			continue
		}
		if slices.ContainsFunc(name.evidence, func(e Evidence) bool {
			return e.Location == ref.Location && comparable(e.Quote) == comparable(ref.Quote)
		}) {
			continue
		}
		return false
	}
	return found
}

// unitSelectionFieldMatches 用途 兼容同一字段在历史结构化回包中的名称。
// 参数 key 为历史字段标识，field 为当前要核对的字段。
// 返回值 两个标识指向同一栏位时为真。
func unitSelectionFieldMatches(key string, field unitSelectionField) bool {
	if key == field.field || key == field.key {
		return true
	}
	if field.ordinal == "12" {
		return key == "filing_unit_type"
	}
	return key == "industry" || key == filingIndustryField
}

// appendUnitSelectionProof 用途 发布一张带真实勾选及业务取证要求的卡。
// 参数 check 为单位信息终态结果，row 为唯一已核对的原件字段。
// 返回值 无。已发布同字段卡时复用，不新增独立补正卡。
func appendUnitSelectionProof(check *Result, row unitSelectionRow) {
	message := row.field.title + "实际勾选“" + row.marks[0].Quote + "”。"
	if row.field.ordinal == "12" {
		message += "缺少能核实该备案法人登记性质的依据，请核对法人登记资料后确认所填单位类型。"
	} else {
		message += "请依据与本次备案法人对应的可信行业资料，核实所填行业是否正确。"
	}
	if slices.ContainsFunc(check.findings, func(finding reviewFinding) bool {
		return finding.Text == message && unitSelectionFindingInScope(finding, row, identityFieldReading{})
	}) {
		return
	}
	check.findings = append(check.findings, reviewFinding{Kind: "pending", Field: row.field.field,
		Place: row.field.title, Source: "local_rules", Text: message, Evidence: row.marks})
	check.Evidence = appendUniqueTopologyEvidence(slices.Clone(check.Evidence), row.marks...)
	appendTerminalReceiptLine(check, message)
}
