package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const (
	findingDefect      = "defect"
	findingCrossDefect = "cross_defect"
	findingPending     = "pending"
	findingCompare     = "compare"
	findingAdvice      = "advice"
	findingChecked     = "checked"
	findingScope       = "scope"
	finalLevelField    = "form_report_final_level"
	contactNameField   = "responsibility_contact_name"
)

const structuredReviewPrompt = `

【逐条发现协议】
存在具体缺陷、待核实、待比对、建议或已核对事实时，为该项返回 findings 数组，每条只记录一个事实或待处理事项。
每条使用 kind（defect、cross_defect、pending、compare、advice、checked 或 scope）、field（事项的稳定英文标识）、place（材料与位置）、
code（定级专项填写 R01 到 R14）、text（具体问题与动作）和 evidence（该条自身的 [{sourceId,quote}]）。text 不重复添加分类标签。
同一事项改写时沿用同一个 field；不同字段、来源范围或处理动作分别记录。汇总若复述既有事项，要保留同一 field 与原件位置。
行政区划代码使用 district_code，隶属关系勾选数使用 filing_affiliation，分别归 system_and_unit。
备案表内定级时间与填表日期的比对使用 filing_form_dates，归 classification_date。两栏不同用 defect，并引用同一表三的两条日期原文。
上述三项均为表内核查，使用 checked、defect 或 pending。真正的跨材料同类日期差异另列。
备案表网络安全责任部门联系人与定级报告直接负责的主管人员的姓名一致性用 responsibility_contact_name，归 responsible_person，code 为 R05。
逐件用 compare 保存本件姓名。汇总用 checked 记录同名或 cross_defect 记录不同名，并逐条引用两份原件的姓名及在表内或报告中的角色。
以上四项都用对应 field 写入 findings，顶层 message 只汇总，避免把其他栏或无关材料的问题算到这四项。
备案表「服务对象」的实际勾选用 filing_service_audience。报告 R03、R10 与备案表的服务人群一致性用 service_audience_consistency。两项均归 business_description。
引用 3「两者均包括」时保留原文勾选标记。服务人群明确冲突时引用双方原文及实际排他表述。地理服务范围单列 service_geographic_scope。
备案证明用 cloud_adoption、bigdata_adoption 记录各自的实际勾选，用 cloud_certificate_presence、bigdata_certificate_presence 核对是否已附证明。
证明图像的清晰度和平台归属用 cloud_certificate_content、bigdata_certificate_content 单独记录。内嵌图片已确认存在时，附件名称留空属于正常填写。
R09 重要数据等级下限使用 important_data_floor，R13 表二不可核验使用 service_matrix_visibility，R14 最终等级取较高者使用 final_level_maximum。
R13 选格缺陷引用含实际选择的表二原文，或引用对应图像并说明可见的客体与损害程度。表题、示例和未选择的矩阵只用于定位。
同一字段如分别比较了不同的材料，用不同发现记录，并为每项分别绑定本次比对双方的引文。
备案表与定级报告所填最终等级的比对单列 form_report_final_level。业务信息等级、系统服务等级、专家意见分别用各自的 field，不写在这一条。
数据流转呈现用 data_flow_presentation，数据统计截面及单位用 data_scale_snapshot，两者是独立建议。没有实际建议时无需增加。
每条明确缺陷须有本条独立的原文引文；跨材料明确差异须引用至少两份材料。本轮 sources 标记 locationOnly=true 的出处只用于人工定位。
判断数据等级下限时引用报告实际填写的数据分级声明及业务信息等级。判断最终等级时引用报告填写的最终等级及能证明差异的分项等级。引文保留完整字段名和值。
例如 {"kind":"defect","field":"final_level_maximum","code":"R14","place":"第3段（结论表）","text":"最终等级未取两个分项的较高者。","evidence":[{"sourceId":"S3","quote":"系统服务安全保护等级：第三级，最终安全保护等级：第二级"}]}。
公开的 items 仍按 11 个 ruleId 返回；详尽发现在 findings 各条中保留。message 保持简短，勿复制 findings。仅其余已核对结论的原件可留在顶层 evidence。`

type aiFinding struct {
	Kind     string       `json:"kind"`
	Field    string       `json:"field"`
	Code     string       `json:"code,omitempty"`
	Place    string       `json:"place,omitempty"`
	Text     string       `json:"text"`
	Evidence []aiCitation `json:"evidence,omitempty"`
}

// reviewFinding 保存一条经过独立证据校验的发现，供汇总及检查点使用。
type reviewFinding struct {
	Kind     string             `json:"kind"`
	Field    string             `json:"field,omitempty"`
	Code     string             `json:"code,omitempty"`
	Place    string             `json:"place,omitempty"`
	Text     string             `json:"text"`
	Source   string             `json:"source,omitempty"`
	Evidence []Evidence         `json:"evidence,omitempty"`
	Locators []Evidence         `json:"locators,omitempty"`
	LevelKey verifiedLevelIssue `json:"verifiedLevelIssue,omitzero"`
}

var reviewFieldKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
var specializedFindingCodes = map[string]string{
	dataFloorField: "R09", "service_matrix_visibility": "R13",
	maximumLevelField: "R14", contactNameField: "R05",
}
var primaryFindingRules = map[string]string{
	"R01": "responsible_entity", "R02": "assets", "R03": "business_description",
	"R04": "carried_data", "R05": "responsible_entity", "R06": "carried_data",
	"R07": "protection_level", "R08": "protection_level", "R09": "protection_level",
	"R10": "business_description", "R11": "protection_level", "R12": "protection_level",
	"R13": "protection_level", "R14": "protection_level",
}

// verifiedStructuredItem 用途 独立校验每条发现并生成现有格式的公开摘要。
// 参数 item 为模型的顶层规则结果，index 为本轮允许引用的原件。
// 返回值 带逐条内部记录的核验结果。
func verifiedStructuredItem(item aiItem, index map[string]preparedSource) Result {
	base := verifiedAIItem(aiItem{RuleID: item.RuleID, Status: item.Status,
		Message: item.Message, Evidence: item.Evidence}, index)
	if item.Status == "fail" || base.Message == invalidEvidenceMessage {
		// 有逐条发现时，只有单条已证实的缺陷可以决定失败状态。
		base.Status, base.Message = "manual", invalidEvidenceMessage
	}
	var findings []reviewFinding
	for _, raw := range item.Findings {
		if finding, ok := verifyReviewFinding(item.RuleID, raw, index); ok {
			findings = append(findings, finding)
			if base.Status == "manual" && finding.Kind == findingChecked &&
				(item.Status == "pass" || item.Status == "not_applicable") {
				checked := verifiedAIItem(aiItem{RuleID: item.RuleID, Status: item.Status,
					Message: "已核对逐条发现。", Evidence: raw.Evidence}, index)
				if checked.Status == item.Status {
					base.Status = checked.Status
				}
			}
		}
	}
	if len(findings) != 0 {
		renderReviewFindings(&base, mergeReviewFindings(nil, findings))
	}
	return base
}

// verifyReviewFinding 用途 按发现类型校验编号和绑定在本条的原件依据。
// 参数 rule 是顶层归属，raw 是模型发现，index 是本轮原件表。
// 返回值 规范化的发现及其可用性，证据不足的缺陷改为待核实。
func verifyReviewFinding(rule string, raw aiFinding, index map[string]preparedSource) (reviewFinding, bool) {
	if !slices.Contains([]string{findingDefect, findingCrossDefect, findingPending,
		findingCompare, findingAdvice, findingChecked, findingScope}, raw.Kind) {
		return reviewFinding{}, false
	}
	f := reviewFinding{Kind: raw.Kind, Field: strings.ToLower(strings.TrimSpace(raw.Field)),
		Code: strings.ToUpper(strings.TrimSpace(raw.Code)), Place: cleanFindingText(raw.Place), Text: cleanFindingText(raw.Text)}
	if f.Text == "" {
		return f, false
	}
	validField := reviewFieldKey.MatchString(f.Field)
	if !validField {
		f.Field = ""
	}
	if canonical := specializedFindingCodes[f.Field]; canonical != "" {
		f.Code = canonical
	} else if f.Code == "" {
		f.Code = reportCheckID.FindString(f.Text)
	}
	if f.Field == "service_matrix_visibility" &&
		(f.Kind == findingDefect || f.Kind == findingCrossDefect) {
		f.Kind = findingPending
	}
	if !findingCodeBelongsTo(rule, f.Code) {
		f.Kind, f.Code = findingPending, ""
		f.Text = "专项编号与审核项不匹配，需核实。" + f.Text
	} else if f.Kind == findingDefect && f.Code == "" && requiresSpecializedFindingCode(rule, index) {
		f.Kind = findingPending
		f.Text = "报告专项编号缺失，需核实。" + f.Text
	}
	status := "manual"
	if f.Kind == findingDefect || f.Kind == findingCrossDefect {
		status = "fail"
	}
	f.Evidence, f.Locators, _ = resolveReviewCitations(
		aiItem{RuleID: rule, Status: status, Evidence: raw.Evidence}, f.line(), index)
	if f.Field == contactNameField &&
		(f.Kind == findingCrossDefect || f.Kind == findingDefect ||
			f.Kind == findingChecked || f.Kind == findingPending) {
		return verifyContactFinding(f, raw.Evidence, index), true
	}
	if filingFormFieldChecks[f.Field].rule == rule &&
		(f.Kind == findingCrossDefect || f.Kind == findingDefect ||
			f.Kind == findingChecked || f.Kind == findingPending || f.Kind == findingCompare) {
		return verifyFilingFormFinding(f, raw.Evidence, index), true
	}
	if rule == "business_description" && (f.Field == filingServiceAudienceField || f.Field == serviceAudienceComparisonField) {
		if verified, ok := verifyServiceAudienceFinding(f, raw.Evidence, index); ok {
			return verified, true
		}
	}
	if rule == "filing_certificate" {
		if verified, ok := verifyCertificateFinding(f, index); ok {
			return verified, true
		}
	}
	verifyLevelFinding(rule, &f, index)
	if f.Code == "R13" && (f.Kind == findingDefect || f.Kind == findingCrossDefect || f.Kind == findingChecked) &&
		!hasReadableServiceMatrix(f.Text, f.Evidence, index) {
		f.Kind = findingPending
		f.Text = "未取得表二的实际选格或涂黑依据。" + f.Text
	}
	if f.Kind == findingPending || f.Kind == findingAdvice || f.Kind == findingScope {
		f.Locators, f.Evidence = distinctFindingEvidence(f.Evidence, f.Locators), nil
	}
	if (f.Kind == findingDefect && len(f.Evidence) == 0) ||
		(f.Kind == findingCrossDefect && !crossFindingHasDifferentValues(rule, f.Evidence)) ||
		(f.Kind == findingChecked && len(f.Evidence) == 0) {
		f.Kind = findingPending
		f.Text = "缺少本条结论的有效原件依据，需核实。" + f.Text
		f.Locators, f.Evidence = distinctFindingEvidence(f.Evidence, f.Locators), nil
	}
	return f, true
}

// verifyContactFinding 用途 对照原件修正模型对两个指定姓名的比对结论。
// 参数 finding 为模型所报事项，citations 和 index 为本条引文与本轮出处。
// 返回值 证据充分的同名或异名结果，角色或对象无法确认时为待核实。
func verifyContactFinding(finding reviewFinding, citations []aiCitation,
	index map[string]preparedSource,
) reviewFinding {
	docs := citedReviewDocuments(citations, index, func(doc Document, location string) bool {
		return citationSupportsContact(doc, location, finding.Evidence)
	})
	var verified evaluation
	evaluateResponsibilityContact(&verified, docs)
	switch {
	case len(verified.Failed) != 0:
		finding.Kind, finding.Text = findingCrossDefect, verified.Failed[0]+"。"
		finding.Evidence = verified.Evidence
	case len(verified.Manual) != 0:
		finding.Kind, finding.Text = findingPending, verified.Manual[0]+"。"
		finding.Locators, finding.Evidence = distinctFindingEvidence(finding.Evidence, finding.Locators), nil
	default:
		finding.Kind = findingChecked
		finding.Text = "备案表网络安全责任部门联系人与定级报告安全责任中的主管人员姓名一致。"
		finding.Evidence = verified.Evidence
	}
	return finding
}

// citationSupportsContact 用途 确认引文定位到指定角色的实填姓名。
// 参数 doc、location、evidence 分别为原件、引文位置和已通过逐字校验的证据。
// 返回值 本条在正确位置引到姓名时为真。
func citationSupportsContact(doc Document, location string, evidence []Evidence) bool {
	for _, contact := range responsibilityContacts(doc) {
		if contact.source.Location != location {
			continue
		}
		name := responsibilityNameKey(contact.text)
		for _, ref := range evidence {
			if sameFilingDocument(ref, contact.source) && ref.Location == location &&
				strings.Contains(strings.ToLower(strings.Join(strings.Fields(ref.Quote), "")), name) {
				return true
			}
		}
	}
	return false
}

// crossFindingHasDifferentValues 用途 排除以相同字段值冒充跨材料差异的结论。
// 参数 rule、refs 分别为审核规则及经原件校验的引文。
// 返回值 至少两份材料提供不同的可用值时为真。
func crossFindingHasDifferentValues(rule string, refs []Evidence) bool {
	if findingDocumentCount(refs) < 2 {
		return false
	}
	type comparison struct{ label, value string }
	values := make([]comparison, len(refs))
	for i, ref := range refs {
		label, value := comparableReviewField(rule, ref.Quote)
		if value == "" {
			continue
		}
		for j, other := range values[:i] {
			if other.label == label && other.value != "" && other.value != value && !sameFilingDocument(ref, refs[j]) {
				return true
			}
		}
		values[i] = comparison{label, value}
	}
	return false
}

// comparableReviewField 用途 将跨材料引文中的实填字段和值归一到可比口径。
// 参数 rule 为审核规则，quote 为模型引用并校验的原文。
// 返回值 字段及归一值，无法建立可比口径时为空。
func comparableReviewField(rule, quote string) (string, string) {
	label, raw, ok := strings.Cut(strings.ReplaceAll(quote, "：", ":"), ":")
	if !ok {
		return "", ""
	}
	label, raw = strings.TrimSpace(label), strings.TrimSpace(raw)
	switch rule {
	case "classification_date":
		for _, field := range []string{"classification_date", "commission_date"} {
			if slices.Contains(labels[field], label) {
				return field, dateValue(raw)
			}
		}
	case "protection_level":
		if label == "最终安全保护等级" || label == "最终等级" {
			return "level", levelValue(raw)
		}
		for _, field := range []string{"level", "business_level", "system_level"} {
			if slices.Contains(labels[field], label) {
				return field, levelValue(raw)
			}
		}
	default:
		return comparable(label), comparable(raw)
	}
	return "", ""
}

// requiresSpecializedFindingCode 用途 判断报告内部缺陷是否属于明确的专项规则。
// 参数 rule 是审核项，index 是本轮材料的来源表。
// 返回值 单独审核定级报告且审核项包含专项要求时为真。
func requiresSpecializedFindingCode(rule string, index map[string]preparedSource) bool {
	if len(index) == 0 || !slices.Contains([]string{"responsible_entity", "responsible_person",
		"assets", "business_description", "carried_data", "protection_level"}, rule) {
		return false
	}
	for _, source := range index {
		if source.Prompt.Category != report {
			return false
		}
	}
	return true
}

// cleanFindingText 用途 将发现描述整理为一行并脱敏。
// 参数 text 为模型返回的说明或位置。
// 返回值 可用于内部记录的文字。公开长度限制在渲染时处理。
func cleanFindingText(text string) string {
	return strings.Join(strings.Fields(maskPersonalData(text)), " ")
}

// findingCodeBelongsTo 用途 校验专项编号和顶层归属的关系。
// 参数 rule 为顶层规则标识，code 为专项编号，非专项允许为空。
// 返回值 归属有效时为真。
func findingCodeBelongsTo(rule, code string) bool {
	return code == "" || primaryFindingRules[code] == rule ||
		(code == "R05" && rule == "responsible_person") ||
		(code == "R14" && (rule == "system_and_unit" || rule == "classification_date" ||
			rule == "responsible_entity"))
}

// findingDocumentCount 用途 统计跨材料证据实际覆盖的原件数量。
// 参数 refs 为单条发现的有效原文。
// 返回值 不重复的附件或备案包成员数。
func findingDocumentCount(refs []Evidence) int {
	seen := make(map[[2]string]bool)
	for _, ref := range refs {
		seen[[2]string{ref.AttachmentID, ref.FileName}] = true
	}
	return len(seen)
}

// line 用途 将单条内部发现渲染为公开审核说明。
// 参数 无。
// 返回值 带现有分类标记、专项编号和位置的文字。
func (f reviewFinding) line() string {
	var prefix string
	switch f.Kind {
	case findingDefect:
		prefix = reportDefectPrefix
	case findingCrossDefect:
		prefix = crossMaterialDefectPrefix
	case findingPending:
		prefix = reportUnresolvedPrefix
	case findingCompare:
		prefix = "【待比对】"
	case findingAdvice:
		prefix = reportAdvicePrefix
	case findingChecked:
		prefix = comparedFactPrefix
	case findingScope:
		prefix = noSourceContentPrefix
	}
	text := f.Text
	if f.Place != "" {
		text = f.Place + "｜" + text
	}
	if f.Code != "" && !strings.Contains(text, f.Code) {
		text = f.Code + " " + text
	}
	return prefix + text
}

// renderReviewFindings 用途 压缩公开摘要并保留完整内部发现。
// 参数 result 是已有顶层结论，findings 是经过核对的发现。
// 返回值 无。
func renderReviewFindings(result *Result, findings []reviewFinding) {
	result.findings = findings
	var required, optional []string
	var primary, proofs, locators []Evidence
	for _, f := range findings {
		switch f.Kind {
		case findingDefect, findingCrossDefect:
			result.Status = "fail"
			required = append(required, f.line())
		case findingPending, findingCompare:
			if result.Status != "fail" {
				result.Status = "manual"
			}
			required = append(required, f.line())
		default:
			optional = append(optional, f.line())
		}
		primary = append(primary, firstCitationsByDocument(f.Evidence)...)
		proofs = append(proofs, f.Evidence...)
		locators = append(locators, f.Locators...)
	}
	if len(required) == 0 && len(optional) == 0 {
		return
	}
	result.Message = mergeFindingMessages(required, optional)
	if len(required) == 0 && result.Message == "" && len(optional) != 0 {
		result.Message = limitRequiredFindings(optional)
	}
	result.locators = distinctFindingEvidence(result.locators, locators)
	result.locators = slices.DeleteFunc(result.locators, func(ref Evidence) bool {
		return slices.Contains(proofs, ref)
	})
	result.Evidence = mergeFindingEvidence(primary, proofs, result.Evidence, locators)
}

// firstCitationsByDocument 用途 优先为摘要选取每个相关原件的首条证据。
// 参数 refs 为一条发现的有效引文。
// 返回值 来自不同原件且顺序稳定的证据。
func firstCitationsByDocument(refs []Evidence) []Evidence {
	var first []Evidence
	seen := make(map[[2]string]bool)
	for _, ref := range refs {
		key := [2]string{ref.AttachmentID, ref.FileName}
		if !seen[key] {
			seen[key] = true
			first = append(first, ref)
		}
	}
	return first
}

// mergeReviewFindings 用途 以事项字段、位置和证据归并重复发现，并保留独立发现。
// 参数 existing、incoming 为逐件及本轮新增的已核验发现。
// 返回值 每条事项的完整记录。
func mergeReviewFindings(existing, incoming []reviewFinding) []reviewFinding {
	merged := slices.Clone(existing)
	for _, finding := range incoming {
		i := slices.IndexFunc(merged, func(other reviewFinding) bool { return sameReviewFinding(other, finding) })
		if i < 0 {
			merged = append(merged, finding)
			continue
		}
		merged[i].Evidence = distinctFindingEvidence(merged[i].Evidence, finding.Evidence)
		merged[i].Locators = distinctFindingEvidence(merged[i].Locators, finding.Locators)
	}
	return merged
}

// sameReviewFinding 用途 判断两个条目的来源和语义字段是否指向同一事项。
// 参数 first、second 为待比较发现。
// 返回值 类型、归属和实际范围一致时为真。
func sameReviewFinding(first, second reviewFinding) bool {
	if first.Kind != second.Kind || first.Code != second.Code || first.Field != second.Field {
		return false
	}
	if first.Kind == findingCrossDefect {
		return sameCrossMaterialEvidence(first.Evidence, second.Evidence)
	}
	firstRefs := append(slices.Clone(first.Evidence), first.Locators...)
	secondRefs := append(slices.Clone(second.Evidence), second.Locators...)
	if len(firstRefs) != 0 && len(secondRefs) != 0 {
		sameDocument := false
		for _, a := range firstRefs {
			for _, b := range secondRefs {
				if sameFilingDocument(a, b) {
					sameDocument = true
					if first.LevelKey.Actual != "" && second.LevelKey.Actual != "" {
						return first.LevelKey == second.LevelKey
					}
					if first.Field != "" && a.Location != "" && a.Location == b.Location &&
						a.Quote != "" && b.Quote != "" &&
						(strings.Contains(a.Quote, b.Quote) || strings.Contains(b.Quote, a.Quote)) {
						return true
					}
				}
			}
		}
		if !sameDocument {
			return false
		}
	}
	return reviewMessageLineKey(first.line()) == reviewMessageLineKey(second.line()) ||
		(first.Field != "" && comparable(first.Place) != "" &&
			comparable(first.Place) == comparable(second.Place))
}

// sameCrossMaterialEvidence 用途 防止仅有一边引文相同就合并两项跨材料差异。
// 参数 first、second 为两项发现各自有证明作用的原件引文。
// 返回值 比对材料和各份材料的证据位置、内容均相符时为真。
func sameCrossMaterialEvidence(first, second []Evidence) bool {
	count := findingDocumentCount(first)
	if count < 2 || findingDocumentCount(second) != count {
		return false
	}
	matched := make(map[[2]string]bool, count)
	for _, a := range first {
		for _, b := range second {
			if sameFilingDocument(a, b) && a.Location != "" && a.Location == b.Location &&
				a.Quote != "" && b.Quote != "" &&
				(strings.Contains(a.Quote, b.Quote) || strings.Contains(b.Quote, a.Quote)) {
				matched[[2]string{a.AttachmentID, a.FileName}] = true
			}
		}
	}
	return len(matched) == count
}

// distinctFindingEvidence 用途 去掉相同原件引文并保留其余内部依据。
// 参数 first、second 为同一发现的两组依据。
// 返回值 不受公开证据数量限制的合并结果。
func distinctFindingEvidence(first, second []Evidence) []Evidence {
	refs := slices.Clone(first)
	for _, ref := range second {
		if !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}

// mergeStructuredReportResults 用途 有逐条记录时先按事项合并报告与汇总的结论。
// 参数 result 为汇总规则结果，files 是已核验的逐件材料。
// 返回值 已按逐条记录合并时为真。
func mergeStructuredReportResults(result *Result, files []reviewedDocument) bool {
	var single []reviewFinding
	hasStructured := len(result.findings) != 0
	for _, file := range files {
		if file.doc.Kind != report {
			continue
		}
		for _, check := range file.checks {
			if check.RuleID == result.RuleID && check.Message != invalidEvidenceMessage {
				hasStructured = hasStructured || len(check.findings) != 0
				single = mergeReviewFindings(single, recordedReviewFindings(check, true))
			}
		}
	}
	if !hasStructured {
		return false
	}
	combined := mergeReviewFindings(single, recordedReviewFindings(*result, false))
	if result.Status == "fail" {
		result.Status = "manual"
	}
	renderReviewFindings(result, combined)
	return true
}

// preserveNonReportFindings 用途 逐条保留其他材料的独立问题、建议及出处。
// 参数 result 为汇总结论，files 为已核验的逐份原件结论。
// 返回值 无。保留有结构化字段和核验原文的单件明确缺陷。
func preserveNonReportFindings(result *Result, files []reviewedDocument) {
	var single []reviewFinding
	for _, file := range files {
		if file.doc.Kind == report {
			continue
		}
		for _, check := range file.checks {
			if check.RuleID == result.RuleID && check.Message != invalidEvidenceMessage {
				single = mergeReviewFindings(single, nonReportFindings(check))
			}
		}
	}
	if len(single) == 0 {
		return
	}
	merged := slices.Clone(recordedReviewFindings(*result, false))
	for _, f := range single {
		if f.Kind == findingDefect || f.Kind == findingCrossDefect {
			if f.Kind == findingDefect && hasExplicitNonReportDefect(f) {
				merged = mergeReviewFindings(merged, []reviewFinding{f})
				continue
			}
			if slices.ContainsFunc(merged, func(other reviewFinding) bool { return sameReviewFinding(other, f) }) {
				merged = mergeReviewFindings(merged, []reviewFinding{f})
				continue
			}
			f.Kind = findingPending
			f.Text = "单件审核发现明确问题，请结合原件复核。" + f.Text
			f.Locators = distinctFindingEvidence(f.Locators, f.Evidence)
			f.Evidence = nil
		}
		merged = mergeReviewFindings(merged, []reviewFinding{f})
	}
	renderReviewFindings(result, merged)
}

// hasExplicitNonReportDefect 用途 核验无需其他材料即可成立的原件缺陷。
// 参数 finding 为某份非报告材料已验证出处的单件发现。
// 返回值 原文明确记载对应字段未填写、未签字或未盖章时为真。
func hasExplicitNonReportDefect(finding reviewFinding) bool {
	if finding.Source == "local_rules" && filingFormFieldChecks[finding.Field].rule != "" {
		return true
	}
	for _, ref := range finding.Evidence {
		field, raw, ok := strings.Cut(strings.ReplaceAll(ref.Quote, "：", ":"), ":")
		if !ok {
			continue
		}
		value := comparable(raw)
		switch finding.Field {
		case "credit", "credit_code", "unified_social_credit_code":
			if slices.Contains(labels["credit"], strings.TrimSpace(field)) && value == "未填写" {
				return true
			}
		case "signature":
			if slices.Contains(labels["signature"], strings.TrimSpace(field)) && (value == "未签字" || value == "未签名") {
				return true
			}
		case "seal":
			if slices.Contains(labels["seal"], strings.TrimSpace(field)) && value == "未盖章" {
				return true
			}
		}
	}
	return false
}

// nonReportFindings 用途 读取非报告原件自身需要传入汇总的事项。
// 参数 check 为单件已核验结论。
// 返回值 缺陷、能定位到本件的待核事项和建议。跨件信息缺口由汇总结合其他原件判断。
func nonReportFindings(check Result) []reviewFinding {
	findings := check.findings
	if len(findings) == 0 {
		if check.Status == "fail" && len(check.Evidence) != 0 {
			return []reviewFinding{{Kind: findingDefect, Text: check.Message,
				Evidence: check.Evidence, Locators: check.locators}}
		}
		for _, line := range strings.Split(reviewMessageBreaks.Replace(check.Message), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, reportUnresolvedPrefix) || strings.HasPrefix(line, reportAdvicePrefix) {
				finding, _ := legacyReviewFinding(line, check)
				findings = append(findings, finding)
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(findings), func(f reviewFinding) bool {
		return f.Kind == findingScope || f.Kind == findingChecked || f.Kind == findingCompare ||
			(f.Kind == findingPending && len(f.Evidence) == 0 && len(f.Locators) == 0)
	})
}

// recordedReviewFindings 用途 读取逐条记录或将旧版逐行说明保守地转换为内部发现。
// 参数 result 为规则结论，isReport 表示只沿用单件报告自身问题。
// 返回值 接入新旧汇总路径的发现。
func recordedReviewFindings(result Result, isReport bool) []reviewFinding {
	if len(result.findings) != 0 {
		if isReport {
			return slices.DeleteFunc(slices.Clone(result.findings), func(f reviewFinding) bool {
				return f.Kind == findingScope || f.Kind == findingCompare || f.Kind == findingChecked
			})
		}
		return result.findings
	}
	if result.Message == invalidEvidenceMessage {
		return nil
	}
	var lines []string
	if isReport {
		required, optional, _ := reportFindingLines(result)
		lines = append(required, optional...)
	} else {
		lines = strings.Split(reviewMessageBreaks.Replace(result.Message), "\n")
	}
	var findings []reviewFinding
	for _, raw := range lines {
		if found, ok := legacyReviewFinding(strings.TrimSpace(raw), result); ok {
			findings = append(findings, found)
		}
	}
	return findings
}

// legacyReviewFinding 用途 将旧版说明行合入逐条协议，保留可定位的原件。
// 参数 line 为旧版说明行，result 为其所属规则结论。
// 返回值 兼容记录及是否应保留。
func legacyReviewFinding(line string, result Result) (reviewFinding, bool) {
	f := reviewFinding{Text: line, Code: reportCheckID.FindString(line)}
	if line == "" || strings.HasPrefix(line, carriedReportFindingPrefix) {
		return f, false
	}
	for _, pair := range [][2]string{{reportDefectPrefix, findingDefect}, {crossMaterialDefectPrefix, findingCrossDefect},
		{reportUnresolvedPrefix, findingPending}, {newUnresolvedPrefix, findingPending},
		{"【待比对】", findingCompare}, {reportAdvicePrefix, findingAdvice},
		{comparedFactPrefix, findingChecked}, {noSourceContentPrefix, findingScope}} {
		if text, ok := strings.CutPrefix(line, pair[0]); ok {
			f.Kind, f.Text = pair[1], strings.TrimSpace(text)
			break
		}
	}
	if f.Kind == "" {
		f.Kind = findingScope
		if result.Status == "manual" {
			f.Kind = findingPending
		}
	}
	for _, ref := range result.Evidence {
		position := exactReviewPosition.FindString(ref.Location)
		if (ref.Quote != "" && strings.Contains(line, ref.Quote)) ||
			(position != "" && strings.Contains(comparable(line), comparable(position))) {
			if slices.Contains(result.locators, ref) {
				f.Locators = append(f.Locators, ref)
			} else {
				f.Evidence = append(f.Evidence, ref)
			}
		}
	}
	if result.RuleID == "protection_level" && result.Status == "fail" &&
		(!strings.HasPrefix(line, "【") || f.Kind == findingDefect) {
		if field := legacyLevelDefectField(reportDefectPrefix + f.Text); field != "" {
			proof := slices.DeleteFunc(slices.Clone(result.Evidence), func(ref Evidence) bool {
				return slices.Contains(result.locators, ref)
			})
			if facts, verified := citedLevelIssue(field, citedLevelEvidence{refs: proof}); verified {
				f.Kind, f.Field, f.Evidence, f.LevelKey = findingDefect, field, proof, facts.key(field)
			}
		}
	}
	if (f.Kind == findingDefect || f.Kind == findingCrossDefect) &&
		(result.Status != "fail" || len(f.Evidence) == 0) {
		f.Kind = findingPending
	}
	if f.Kind == findingCrossDefect && findingDocumentCount(f.Evidence) < 2 {
		f.Kind = findingPending
	}
	return f, true
}

// closeStructuredLevelComparison 用途 只结清已确认的备案表与定级报告最终等级比对。
// 参数 result 为保护等级结论，files 为本次原件，用于独立读取双方填报的值。
// 返回值 无。分项等级、专家意见及其他发现继续保留。
func closeStructuredLevelComparison(result *Result, files []reviewedDocument) {
	if len(result.findings) == 0 {
		return
	}
	level, _, _ := reportedLevelComparison(files)
	if level == "" {
		return
	}
	var remaining []reviewFinding
	closed := false
	for _, f := range result.findings {
		if f.Field != finalLevelField || (f.Kind != findingCompare && f.Kind != findingPending) {
			remaining = append(remaining, f)
			continue
		}
		closed = true
		if pending, keep := otherReportedLevelWork(f); keep {
			remaining = append(remaining, pending)
		}
	}
	if closed {
		result.Message = ""
		renderReviewFindings(result, remaining)
	}
}

var additionalLevelScope = regexp.MustCompile(`专家|评审|签字|签名|盖章|业务信息|业务保护|系统服务|系统保护|分项|矩阵|涂黑|客体|侵害|其他|多份|等级形成|定级依据|并|以及|同时|另需`)

// otherReportedLevelWork 用途 从被误标为最终等级比对的复合事项保留独立核查内容。
// 参数 f 为正要结清双方等级比对的内部发现。
// 返回值 仍需人工核查的部分及是否需要保留。无法拆分时保留原说明供复核。
func otherReportedLevelWork(f reviewFinding) (reviewFinding, bool) {
	var open []string
	removed := false
	for _, raw := range strings.FieldsFunc(f.Text, splitLevelClauses) {
		clause := strings.TrimSpace(raw)
		if bilateralFinalLevelClause(clause) {
			removed = true
			continue
		}
		open = append(open, strings.TrimPrefix(clause, "并"))
	}
	if removed && len(open) == 0 && !additionalLevelScope.MatchString(f.Place) {
		return f, false
	}
	f.Field, f.Kind = "", findingPending
	if removed && len(open) != 0 {
		f.Text = strings.Join(open, "；") + "。"
	} else {
		f.Text = "双方所填最终等级已核对，此处仍涉及其他事项，请按原件复核。" + f.Text
	}
	return f, true
}

// bilateralFinalLevelClause 用途 判断一段话是否只涉及备案表与报告的最终填报值。
// 参数 clause 为去除末尾标点的单句审核说明。
// 返回值 可确认只涉及已结清的双方最终等级时为真。
func bilateralFinalLevelClause(clause string) bool {
	if pendingReportedLevelOnly.MatchString(clause) {
		return true
	}
	mentionsBoth := strings.Contains(clause, "双方") ||
		(strings.Contains(clause, "备案表") && strings.Contains(clause, "报告"))
	return mentionsBoth && strings.Contains(clause, "最终") && !additionalLevelScope.MatchString(clause) &&
		(strings.Contains(clause, "核对") || strings.Contains(clause, "比对") ||
			strings.Contains(clause, "核查") || strings.Contains(clause, "对照"))
}
