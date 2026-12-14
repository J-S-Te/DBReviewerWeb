package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var filingCompositeTechnologyLayouts = []struct {
	label  string
	format *regexp.Regexp
	keys   []string
}{
	{"云服务商规模", regexp.MustCompile(`^云服务客户数量\s*[：:]?\s*(.*?)\s*个$`),
		[]string{"cloud_provider_customer_count"}},
	{"大数据平台规模", regexp.MustCompile(`^大数据应用数量\s*[：:]?\s*(.*?)\s*个$`),
		[]string{"bigdata_platform_application_count"}},
	{"云服务商选择", regexp.MustCompile(`^云服务商为\s*[：:]?\s*(.*?)\s*平台安全等级\s*[：:]?\s*(.*?)\s*平台名称\s*[：:]?\s*(.*?)\s*平台备案编号\s*[：:]?\s*(.*)$`),
		[]string{"cloud_customer_provider", "cloud_customer_level", "cloud_customer_platform", "cloud_customer_number"}},
	{"大数据平台选择", regexp.MustCompile(`^大数据平台服务商\s*[：:]?\s*(.*?)\s*平台安全等级\s*[：:]?\s*(.*?)\s*平台名称\s*[：:]?\s*(.*?)\s*平台备案编号\s*[：:]?\s*(.*)$`),
		[]string{"bigdata_application_provider", "bigdata_application_level", "bigdata_application_platform", "bigdata_application_number"}},
}

// filingTechnologyFieldInput 用途 从表四的独立值格或原版合并栏读取同一字段。
// 参数 doc、rows、field 为原件、当前技术区的行及字段声明。
// 返回值 已定位的实填值与证据，字段布局不明确时保留未知。
func filingTechnologyFieldInput(doc Document, rows []*filingFormRow, field filingBranchField) filingBranchInput {
	input := branchFieldInput(doc, rows, field.labels)
	if input.target.Location == "" {
		return filingCompositeTechnologyInput(doc, rows, field.key)
	}
	return input
}

// declinedFilingTechnology 用途 核对表四 01 勾否后同区是否仍有实际填写。
// 参数 doc、group、rows、adoption、tech、check 为原件、表四、技术区的行、采用字段、技术类型及采用回执。
// 返回值 空分区保留原勾选回执；有实填时只生成一个带双方依据的矛盾。
func declinedFilingTechnology(doc Document, group filingSubcheckRows, rows []*filingFormRow,
	adoption filingBranchField, tech string, check AuditSubcheck,
) AuditSubcheck {
	common := filingBranchCommonFields[tech]
	fields := slices.Clone(common)
	for _, branch := range filingBranchRoleFields {
		if slices.ContainsFunc(common, func(field filingBranchField) bool { return field.key == branch.control }) {
			fields = append(fields, branch.fields...)
		}
	}
	outcome := evaluation{Evidence: slices.Clone(check.Evidence)}
	var filledFields, unreadable []string
	for _, field := range fields {
		input := filingTechnologyFieldInput(doc, rows, field)
		if !input.known && input.target.Location != "" {
			unreadable = append(unreadable, branchTitle(field.labels))
			outcome.addEvidence(input.target)
			continue
		}
		if len(input.evidence) == 0 ||
			(!branchActualValue(input.text) && len(branchSelectedOptions(input.text, field.options)) == 0) {
			continue
		}
		filledFields = append(filledFields, branchTitle(field.labels))
		outcome.addEvidence(input.evidence...)
	}
	if len(filledFields) == 0 {
		if len(unreadable) == 0 {
			return check
		}
		outcome.Manual = []string{check.Title + "已勾选“否”，但" + strings.Join(unreadable, "、") + "所在格无法可靠读取，请核对是否有补充内容"}
		return filingBranchCheck(doc, group, "assets", adoption.key, check.Title, filingBranchInput{target: check.target}, outcome)
	}
	outcome.Failed = []string{check.Title + "已勾选“否”，但同一应用场景的补充信息仍实填了" +
		strings.Join(filledFields, "、") + "，请核实采用状态及补充信息。"}
	return filingBranchCheck(doc, group, "assets", adoption.key, check.Title,
		filingBranchInput{target: check.target}, outcome)
}

// filingCompositeTechnologyInput 用途 按原版表四固定格内的标签顺序核对独立填写槽位。
// 参数 doc、rows、key 为备案表原件、本技术区物理行与所需字段标识。
// 返回值 所在真实格和独立槽位文本。不能完整定位原版标签时保留待核。
func filingCompositeTechnologyInput(doc Document, rows []*filingFormRow, key string) filingBranchInput {
	for _, layout := range filingCompositeTechnologyLayouts {
		index := slices.Index(layout.keys, key)
		if index < 0 {
			continue
		}
		input := branchFieldInput(doc, rows, layout.label)
		if !input.known || branchBlank(input.text) {
			return input
		}
		values := layout.format.FindStringSubmatch(input.text)
		if len(values) != len(layout.keys)+1 {
			input.known = false
			return input
		}
		input.text = strings.TrimSpace(values[index+1])
		numbers := platformNumbersInText(values[0])
		for i := range input.evidence {
			input.evidence[i].Quote = maskKnownPlatformNumbers(input.evidence[i].Quote, numbers)
		}
		return input
	}
	return filingBranchInput{}
}

// checkTechnologyOtherExplanation 用途 只在本技术栏实选“其他”时核对自己的补充说明。
// 参数 outcome、selected、text、title 为回执、可确认的选项、值格原文与字段名称。
// 返回值 无，记录已填、确定缺项或说明待核的状态。
func checkTechnologyOtherExplanation(outcome *evaluation, selected []string, text, title string) {
	if !slices.Contains(selected, "其他") {
		outcome.Notes = []string{title + "已明确勾选"}
		return
	}
	explanation, found := filingSelectedOtherExplanation(text)
	switch {
	case found && branchBlank(explanation):
		outcome.Failed = []string{title + "勾选其他但未填写说明"}
	case found && branchActualValue(explanation):
		outcome.Notes = []string{title + "已填写其他说明"}
	default:
		outcome.Manual = []string{title + "的其他选项说明待核"}
	}
}

// filingSelectedOtherExplanation 用途 从唯一实选的“其他”选项尾部取得原件补充说明。
// 参数 text 为同一可读物理格里的实际选项。
// 返回值 选项后实填或空白的文本，以及是否实际找到所选项。
func filingSelectedOtherExplanation(text string) (string, bool) {
	marks := filingBranchBox.FindAllStringIndex(text, -1)
	for i, mark := range marks {
		if strings.ContainsAny(text[mark[0]:mark[1]], "□☐") {
			continue
		}
		end := len(text)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		if tail, ok := strings.CutPrefix(strings.TrimSpace(text[mark[1]:end]), "其他"); ok {
			return strings.Trim(tail, " \t　（）():：、，,；;"), true
		}
	}
	return "", false
}

var mobilePrintedOptions = map[string]string{
	"mobile_terminal":         "通用终端|专用终端",
	"mobile_wireless_channel": "公共WIFI|专用WIFI|移动通信网",
}

// printedMarkedOptions 用途 在空框未进入文字层时只接受可完整分词的已知选项。
// 参数 raw 为状态值格，options 是该栏允许的选项名。
// 返回值 勾选项列表，存在额外文字、未知符号或重复选项时为空。
func printedMarkedOptions(raw, options string) []string {
	words := strings.Fields(filingBranchBox.ReplaceAllStringFunc(raw, func(mark string) string { return " " + strings.TrimSpace(mark) }))
	var selected []string
	seen := map[string]bool{}
	for _, word := range words {
		wordsign := word
		mark := filingBranchBox.FindStringIndex(word)
		if mark != nil {
			if mark[0] != 0 {
				return nil
			}
			word = word[mark[1]:]
		}
		option := normalizedBranchChoice(word)
		if option == "" || seen[option] || !strings.Contains("|"+comparable(options)+"|", "|"+option+"|") {
			return nil
		}
		seen[option] = true
		if mark != nil && strings.ContainsAny(wordsign, "☑☒✓✔√") {
			selected = append(selected, option)
		}
	}
	return selected
}
