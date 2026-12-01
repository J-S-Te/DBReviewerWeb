package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const dataFloorField = "important_data_floor"
const maximumLevelField = "final_level_maximum"

var citedGradeField = regexp.MustCompile(`^(.+?)\s*(?:[:：]|填写为|填报为|定为|为)\s*((?:第\s*)?[一二三四五1-5]\s*级)$`)
var citedDataClass = regexp.MustCompile(`(?:^(?:含有?|包含|涉及|处理)|(?:分类|级别|等级)?(?:为|属于|列为|划为)|(?:数据分类|数据级别|数据等级)[:：]\s*)(核心|重要)数据(?:及以上数据)?$`)
var nonActualLevelText = regexp.MustCompile(`示例|例如|填写说明|模板|占位|下限|至少|应为|应当|若|不(?:含|属于|涉及|为|构成|能|列|划|确定|认定)|未(?:含|涉及|确认)|没有|并非|无法|预计|待定|可能|是否|□|☐`)
var nonActualLevelSentence = regexp.MustCompile(`示例|样例|例如|填写说明|填表说明|条件如下|假设|如果|如有|若`)

type citedLevelFacts struct {
	subject, business, service, final, floor string
	conflict                                 bool
}

type verifiedLevelIssue struct {
	Subject  string `json:"subject,omitempty"`
	Actual   string `json:"actual"`
	Relation string `json:"relation"`
}

type citedLevelEvidence struct {
	refs    []Evidence
	subject string
}

// key 用途 标识同一对象上已经由原件证实的等级缺陷。
// 参数 field 是需要区分下限和最终等级的事项字段。
// 返回值 同类缺陷的归并标识，原件归属需另行一致。
func (facts citedLevelFacts) key(field string) verifiedLevelIssue {
	subject := comparable(facts.subject)
	if field == dataFloorField {
		return verifiedLevelIssue{subject, facts.business, facts.floor}
	}
	relation := "higher"
	if facts.final < max(facts.business, facts.service) {
		relation = "lower"
	}
	return verifiedLevelIssue{subject, facts.final, relation}
}

// verifyLevelFinding 用途 对报告内等级数值缺陷独立核验，统一错误标为跨材料的内部问题。
// 参数 rule、finding、index 为审核项、本条发现和可核查的原件。
// 返回值 无。证据不足时保留发现并交人工核对。
func verifyLevelFinding(rule string, finding *reviewFinding, index map[string]preparedSource) {
	if rule != "protection_level" || (finding.Kind != findingDefect && finding.Kind != findingCrossDefect) {
		return
	}
	field := finding.Field
	if field != dataFloorField && field != maximumLevelField {
		field = legacyLevelDefectField(finding.line())
	}
	if field == "" {
		return
	}
	finding.Field = field
	if facts, proven := citedLevelIssue(field, levelReportQuotes(finding.Evidence, index)); proven {
		finding.Kind = findingDefect
		finding.LevelKey = facts.key(field)
		finding.Text = facts.defectMessage(field)
		return
	}
	finding.Kind = findingPending
	finding.Text = "原件引文未能证实此条等级缺陷。" + finding.Text
}

// defectMessage 用途 使用实际引用中的值生成可补正的等级缺陷说明。
// 参数 field 为已经完成数值核验的专项事项。
// 返回值 核验所见等级关系和补正方向。
func (facts citedLevelFacts) defectMessage(field string) string {
	subject := ""
	if facts.subject != "" {
		subject = "定级对象「" + facts.subject + "」。"
	}
	if field == dataFloorField {
		data := "重要数据"
		if facts.floor == "4" {
			data = "核心数据"
		}
		return subject + "报告载明包含" + data + "，业务信息安全保护等级填为" + gradeLabel(facts.business) +
			"，低于" + gradeLabel(facts.floor) + "下限。请复核表一并补正业务信息安全保护等级。"
	}
	final := subject + "最终安全保护等级填为" + gradeLabel(facts.final)
	if facts.business != "" && facts.service != "" {
		return final + "，与业务信息和系统服务两分项的较高者" + gradeLabel(max(facts.business, facts.service)) +
			"不一致。请复核两分项并补正最终等级。"
	}
	component, level := "系统服务", facts.service
	if facts.business != "" {
		component, level = "业务信息", facts.business
	}
	return final + "，低于已明确的" + component + "安全保护等级" + gradeLabel(level) +
		"。请核对两分项后按较高者补正最终等级。"
}

// gradeLabel 用途 将已核验的数字等级表示为审核说明用语。
// 参数 value 为已经归一化的实际等级。
// 返回值 一级至五级的中文等级名称。
func gradeLabel(value string) string {
	return "第" + string([]rune("一二三四五")[value[0]-'1']) + "级"
}

// citedLevelIssue 用途 仅从同一原件的原文读取结构化等级事实，确认专项缺陷。
// 参数 field 为等级事项字段，evidence 为该发现已经核对出处的引文和对象范围。
// 返回值 用于确认与归并的等级事实及是否存在明确违反规则的值。
func citedLevelIssue(field string, evidence citedLevelEvidence) (citedLevelFacts, bool) {
	facts := citedLevelFacts{subject: evidence.subject}
	if len(evidence.refs) == 0 || findingDocumentCount(evidence.refs) != 1 {
		return facts, false
	}
	for _, ref := range evidence.refs {
		for _, clause := range strings.FieldsFunc(ref.Quote, splitLevelClauses) {
			facts.read(strings.Trim(strings.TrimSpace(clause), "“”\"「」"))
		}
	}
	if facts.conflict {
		return facts, false
	}
	if field == dataFloorField {
		return facts, facts.floor != "" && facts.business != "" && facts.business < facts.floor
	}
	if field == maximumLevelField && facts.final != "" {
		larger := max(facts.business, facts.service)
		return facts, facts.final < larger ||
			(facts.business != "" && facts.service != "" && facts.final > larger)
	}
	return facts, false
}

// splitLevelClauses 用途 识别原文中分隔独立字段或短句的字符。
// 参数 char 为原文字符。
// 返回值 是字段分隔字符时为真。
func splitLevelClauses(char rune) bool {
	return strings.ContainsRune("，,；;。|｜\n", char)
}

// read 用途 记录原文中直接填写的对象、明确等级及数据级别。
// 参数 clause 为单一独立的原文字段或填写语句。
// 返回值 无。重复提供不同的对象或等级时标记冲突。
func (facts *citedLevelFacts) read(clause string) {
	if !filled(clause) || nonActualLevelText.MatchString(clause) {
		return
	}
	clause = headingPrefix.ReplaceAllString(clause, "")
	if match := citedDataClass.FindStringSubmatch(clause); match != nil {
		floor := "3"
		if match[1] == "核心" {
			floor = "4"
		}
		facts.floor = max(facts.floor, floor)
	}
	if cut := strings.IndexAny(clause, "：:"); cut >= 0 {
		label := strings.TrimSpace(clause[:cut])
		if label == "定级对象名称" || label == "系统名称" || label == "网络名称" {
			name := strings.TrimSpace(strings.TrimLeft(clause[cut:], "：:"))
			if filled(name) && comparable(facts.subject) != comparable(name) {
				facts.set(&facts.subject, name)
			}
			return
		}
	}
	match := citedGradeField.FindStringSubmatch(clause)
	if match == nil {
		return
	}
	grade := levelValue(match[2])
	switch match[1] {
	case "业务信息安全保护等级", "业务信息保护等级", "业务保护等级":
		facts.set(&facts.business, grade)
	case "系统服务安全保护等级", "系统服务保护等级", "系统保护等级":
		facts.set(&facts.service, grade)
	case "最终安全保护等级", "最终等级", "定级对象安全保护等级":
		facts.set(&facts.final, grade)
	}
}

// set 用途 检测同一事实引用了相互矛盾的原文值。
// 参数 target 为已读取的值，value 为新识别的值。
// 返回值 无。
func (facts *citedLevelFacts) set(target *string, value string) {
	if value == "" {
		return
	}
	if *target != "" && *target != value {
		facts.conflict = true
	}
	*target = value
}

// levelReportQuotes 用途 只认可报告原件中的相关引文，同时避免从否定或示例中截取关键词。
// 参数 refs 为本条缺陷引用的证据，index 为本轮原件出处。
// 返回值 可用于核验报告等级事实的引用，每条必须来自同一原件。
func levelReportQuotes(refs []Evidence, index map[string]preparedSource) citedLevelEvidence {
	var proof citedLevelEvidence
	scopes := make(map[[2]string][]string)
	for _, ref := range refs {
		for _, source := range index {
			if source.Prompt.Category != report || source.Prompt.Locator || source.Prompt.Image ||
				!sameFilingDocument(ref, source.Ref) || ref.Location != source.Ref.Location ||
				!strings.Contains(source.Prompt.Text, strings.TrimSuffix(ref.Quote, "…")) {
				continue
			}
			key := [2]string{ref.AttachmentID, ref.FileName}
			subjects, known := scopes[key]
			if !known {
				subjects = reportedLevelSubjects(source.OriginalText)
				objectIDs := reportedLevelObjectValues(Document{Lines: source.OriginalText}, "object")
				if len(objectIDs) > 1 {
					subjects = append(slices.Clone(subjects), objectIDs...)
				}
				scopes[key] = subjects
			}
			if len(subjects) > 1 && len(reportedLevelSubjects([]Line{{Text: ref.Quote}})) != 1 {
				continue
			}
			if len(subjects) == 1 {
				proof.subject = subjects[0]
			}
			proof.refs = append(proof.refs, contextualLevelQuotes(ref, source)...)
		}
	}
	return proof
}

// reportedLevelSubjects 用途 读取报告中明确登记的定级对象，限制不同对象之间的等级比对。
// 参数 lines 为可供本地验证的报告原文。
// 返回值 原件中可确认的不同定级对象名称。
func reportedLevelSubjects(lines []Line) []string {
	var subjects []string
	for _, line := range lines {
		if !filled(line.Text) || nonActualLevelSentence.MatchString(line.Text) {
			continue
		}
		for _, raw := range strings.FieldsFunc(cleanFindingText(line.Text), splitLevelClauses) {
			clause := headingPrefix.ReplaceAllString(strings.TrimSpace(raw), "")
			label, name, found := strings.Cut(strings.ReplaceAll(clause, "：", ":"), ":")
			if !found || strings.TrimSpace(label) != "定级对象名称" || !filled(name) {
				continue
			}
			name = strings.TrimSpace(name)
			if comparable(name) != "" && !slices.ContainsFunc(subjects, func(other string) bool {
				return comparable(other) == comparable(name)
			}) {
				subjects = append(subjects, name)
			}
		}
	}
	return subjects
}

// contextualLevelQuotes 用途 保留引文明确覆盖的原文字段，并核对其所在句的含义。
// 参数 ref 为该条引文，source 包含其原件上下文或单件请求的完整摘录。
// 返回值 经上下文检查的同一原件引文。
func contextualLevelQuotes(ref Evidence, source preparedSource) []Evidence {
	lines := source.OriginalText
	if len(lines) == 0 {
		lines = []Line{{ref.Location, source.Prompt.Text}}
	}
	var verified []Evidence
	for _, line := range lines {
		if line.Location != ref.Location || !filled(line.Text) {
			continue
		}
		for _, sentence := range actualLevelSentences(line.Text) {
			for _, clause := range strings.FieldsFunc(cleanFindingText(sentence), splitLevelClauses) {
				portion := strings.TrimSpace(clause)
				if filled(portion) && strings.Contains(ref.Quote, portion) {
					entry := ref
					entry.Quote = portion
					verified = append(verified, entry)
				}
			}
		}
	}
	return verified
}

// actualLevelSentences 用途 取得可包含实际填报事实的原文短句。
// 参数 text 为已定位原文。
// 返回值 排除模板提示、示例及假设语句后的短句。
func actualLevelSentences(text string) []string {
	sentences := strings.FieldsFunc(text, func(char rune) bool {
		return strings.ContainsRune("。；;\n", char)
	})
	return slices.DeleteFunc(sentences, func(sentence string) bool {
		return !filled(sentence) || nonActualLevelSentence.MatchString(sentence)
	})
}

// verifyLegacyLevelDefects 用途 对未使用逐条协议的专项等级和矩阵缺陷应用原件复核。
// 参数 message 为旧式失败说明，proofs 与 index 为本轮可用引文及上下文。
// 返回值 保留明确问题或降为待核实后的说明及状态。
func verifyLegacyLevelDefects(message string, proofs []Evidence, index map[string]preparedSource) (string, string) {
	lines := strings.Split(reviewMessageBreaks.Replace(message), "\n")
	var evidence citedLevelEvidence
	downgraded, hasDefect := false, false
	for i, line := range lines {
		line = strings.TrimSpace(line)
		classification := line
		if !strings.HasPrefix(line, "【") {
			classification = reportDefectPrefix + line
		}
		if (strings.HasPrefix(classification, reportDefectPrefix) ||
			strings.HasPrefix(classification, crossMaterialDefectPrefix)) &&
			(reportCheckID.FindString(classification) == "R13" || isServiceMatrixIssue(classification)) {
			if !hasReadableServiceMatrix(line, proofs, index) {
				lines[i] = reportUnresolvedPrefix + "未取得表二的实际选格或涂黑依据。" +
					strings.TrimPrefix(strings.TrimPrefix(line, reportDefectPrefix), crossMaterialDefectPrefix)
				downgraded = true
				continue
			}
			hasDefect = true
		}
		if field := legacyLevelDefectField(classification); field != "" {
			if evidence.refs == nil {
				evidence = levelReportQuotes(proofs, index)
			}
			if _, proven := citedLevelIssue(field, evidence); !proven {
				text := strings.TrimPrefix(strings.TrimPrefix(line, reportDefectPrefix), crossMaterialDefectPrefix)
				lines[i] = reportUnresolvedPrefix + "原件引文未能证实此条等级缺陷。" + text
				downgraded = true
				continue
			}
			hasDefect = true
		}
		hasDefect = hasDefect || strings.HasPrefix(line, reportDefectPrefix) ||
			strings.HasPrefix(line, crossMaterialDefectPrefix)
	}
	if !downgraded {
		return message, "fail"
	}
	if hasDefect {
		return mergeFindingMessages(lines, nil), "fail"
	}
	return mergeFindingMessages(lines, nil), "manual"
}

// sameFilingDocument 用途 判断依据是否来自同一个附件或归档成员。
// 参数 first、second 为两个原件出处。
// 返回值 附件标识及文件名均一致时为真。
func sameFilingDocument(first, second Evidence) bool {
	return first.AttachmentID == second.AttachmentID && first.FileName == second.FileName
}
