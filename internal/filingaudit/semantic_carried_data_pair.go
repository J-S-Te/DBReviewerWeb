package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var carriedDataNameList = regexp.MustCompile(
	`(?:承载的数据|处理的数据|业务数据)(?:主要)?(?:包括|包含)[：:]?([^。；;\n]+)`)
var carriedDataGeneralList = regexp.MustCompile(
	`(?:其中)?([^。；;，,\n]+?)(?:均为|均属于|均划分为)一般数据`)
var contraryCarriedData = regexp.MustCompile(
	`(?:与|同)(?:其他|其它)系统(?:存在|开展|发生|进行)数据(?:流转|交换)|(?:均为|均属于|均划分为)(?:重要数据|核心数据)`)
var carriedDataQualifier = regexp.MustCompile(`[（(][^（）()]*[）)]`)

// matchingCarriedDataDeclaration 用途 比对可明确对应的表六与 R04 的实填数据。
// 参数 filing、doc 为经同对象配对的备案表和定级报告。
// 返回值 数据名称、级别及无对外交互声明均可核验时的双侧证据，其他独立职责继续核验。
func matchingCarriedDataDeclaration(filing, doc Document) []Evidence {
	groups := filingSubcheckTables(filing, 6)
	if len(groups) != 1 {
		return nil
	}
	name := carriedDataNameInput(filing, groups[0])
	grade := branchFieldInput(filing, groups[0].rows, "拟定数据级别|数据级别")
	interaction := branchFieldInput(filing, groups[0].rows, "与其他数据处理者的交互情况|与其他数据处理者交互情况")
	selectedGrade := branchSelectedOptions(grade.text, "一般数据|重要及以上数据")
	selectedInteraction := markedFilingOption.FindAllString(interaction.text, -1)
	if !name.known || !grade.known || !interaction.known || !slices.Equal(selectedGrade, []string{"一般数据"}) ||
		len(selectedInteraction) != 1 {
		return nil
	}
	choice, _, recognized := filingExternalInteractionParty(selectedInteraction[0])
	if !recognized || choice != "无交互" {
		return nil
	}
	names := carriedDataNames(name.text)
	if len(names) == 0 {
		return nil
	}
	refs := carriedDataReportAgreement(doc, names)
	if len(refs) == 0 {
		return nil
	}
	for _, input := range []filingBranchInput{name, grade, interaction} {
		var found bool
		for _, candidate := range input.evidence {
			if ref, ok := semanticOriginalAnchor(filing, candidate); ok {
				refs, found = append(refs, ref), true
				break
			}
		}
		if !found {
			return nil
		}
	}
	return refs
}

// carriedDataNameInput 用途 读取同一物理行中数据名称之后、数据级别之前的实际格。
// 参数 filing、group 为原件与当前物理表六。
// 返回值 唯一的名称值格，多行冲突时不归并。
func carriedDataNameInput(filing Document, group filingSubcheckRows) filingBranchInput {
	var answer filingBranchInput
	for _, row := range group.rows {
		cells := filingLabeledCells(row.Cells, "01", []string{"数据名称"})
		if len(cells) < 2 {
			continue
		}
		if answer.known {
			return filingBranchInput{}
		}
		answer = branchCellInput(filing, cells[1], branchLabelEvidence(filing, cells[0]))
	}
	return answer
}

// carriedDataReportAgreement 用途 从 R04 的实填段落确认对应名单、集体分级及明确无对外流转。
// 参数 doc、names 为定级报告和备案表实填名单。
// 返回值 三个事实的原文出处，找不到唯一整组名单及级别时返回空。
func carriedDataReportAgreement(doc Document, names []string) []Evidence {
	var refs [3]Evidence
	for i, section := range semanticSectionCodes(doc) {
		line := doc.Lines[i]
		if section != "R04" || nonActualProtectionText.MatchString(line.Text) {
			continue
		}
		if contraryCarriedData.MatchString(line.Text) {
			return nil
		}
		for slot, expression := range []*regexp.Regexp{carriedDataNameList, carriedDataGeneralList, mergedReportFacts["report_data_exchange"]} {
			for _, match := range expression.FindAllStringSubmatch(line.Text, -1) {
				if slot < 2 {
					scope := match[1]
					if _, after, found := strings.Cut(scope, "其中"); found {
						scope = after
					}
					if !slices.Equal(names, carriedDataNames(scope)) {
						return nil
					}
				}
				quote := evidenceQuote(maskPersonalData(match[0]))
				if ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, quote)); ok {
					refs[slot] = ref
				}
			}
		}
	}
	if slices.ContainsFunc(refs[:], func(ref Evidence) bool { return ref.Quote == "" }) {
		return nil
	}
	return refs[:]
}

// carriedDataNames 用途 比较明确列举的数据全称，忽略括号内示例和排版差异。
// 参数 text 为实填单元格或集体数据级别陈述中的名单部分。
// 返回值 规范化排序后的名单，存在未闭合括号或笼统范围时不用于确定比对。
func carriedDataNames(text string) []string {
	text = carriedDataQualifier.ReplaceAllString(text, "")
	if strings.ContainsAny(text, "（）()") {
		return nil
	}
	names := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("、，,；;\n", r) })
	for i, name := range names {
		names[i] = comparable(name)
		if !filled(names[i]) || strings.HasSuffix(names[i], "等") {
			return nil
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

const filingReportDataPair = "filing_report_data_pair"

type carriedPairField struct {
	name       string
	labels     []string
	reportText func(string) bool
}

var carriedPairFields = []carriedPairField{
	{"数据名称", []string{"数据名称", "数据类别"},
		carriedDataNameList.MatchString},
	{"拟定数据级别", []string{"拟定数据级别", "数据级别"},
		func(text string) bool {
			return containsOne(text, []string{"一般数据", "重要数据", "核心数据"})
		}},
	{"数据存储位置", []string{"数据存储位置", "数据存储位置名称", "数据存储", "存储位置"},
		func(text string) bool { return reportStorageClause(text) != "" }},
	{"对外流转对象及方式", []string{"与其他数据处理者的交互情况", "与其他数据处理者交互情况"},
		func(text string) bool {
			return mergedReportFacts["report_data_exchange"].MatchString(text) ||
				containsOne(text, []string{"与", "向", "从", "对接"}) &&
					containsOne(text, []string{"流转", "交换", "共享", "交互", "传输", "调用", "接口"})
		}},
}

var carriedCloudMode = regexp.MustCompile(`(?:公有|私有|混合|政务|社区|行业)云`)

// carriedPairCloudDeployment 用途 提取 R02 当前对象的多云部署声明。
// 参数 text 为报告的实际段落。
// 返回值 明确列有至少两种云的部署声明。它只说明部署背景。
func carriedPairCloudDeployment(text string) []string {
	for _, statement := range reportCloudDeploymentStatements(text) {
		modes := carriedCloudMode.FindAllString(statement[2], -1)
		slices.Sort(modes)
		if modes = slices.Compact(modes); len(modes) >= 2 {
			return modes
		}
	}
	return nil
}

// carriedDataPairPending 用途 为证据不足的双边核对逐字段登记实填出处及缺口。
// 参数 job 为已完成对象配对的语义包，result 为该检查点的待核回执。
// 返回值 补齐说明和原文的待核回执。
func carriedDataPairPending(job semanticJob, result Result) Result {
	if len(job.docs) != 2 || job.docs[0].Kind != form || job.docs[1].Kind != report {
		return result
	}
	filing, doc := job.docs[0], job.docs[1]
	formRefs := carriedPairFormEvidence(filing)
	body, deployment, modes := carriedPairReportEvidence(doc)
	var issues []string
	if len(filingSubcheckTables(filing, 6)) == 0 {
		issues = append(issues, "未定位到备案表表六的实填表格")
	}
	result.Evidence = nil
	var related []Evidence
	for i, field := range carriedPairFields {
		if body[i].HasDirectQuote() {
			related = appendUniqueEvidence(related, body[i])
		} else {
			issues = append(issues, "报告 R04 缺少可定位的"+field.name)
			result.Evidence = appendUniqueEvidence(result.Evidence, formRefs[i]...)
		}
		if len(formRefs[i]) == 0 {
			issues = append(issues, "表六缺少可定位的"+field.name+"实填值")
			if body[i].HasDirectQuote() {
				result.Evidence = appendUniqueEvidence(result.Evidence, body[i])
			}
		}
		related = appendUniqueEvidence(related, formRefs[i]...)
	}
	if len(issues) == 0 {
		issues = append(issues, "两侧已定位实填数据，请核对各数据类别对应的分级、存储位置和对外流转对象及方式")
	}
	result.Evidence = appendUniqueEvidence(result.Evidence, related...)
	if deployment.HasDirectQuote() {
		// 部署类型可作交叉参照，存储位置仍须由承载数据正文举证。
		result.Evidence = appendUniqueEvidence(result.Evidence, deployment)
		issues = append(issues, fmt.Sprintf("R02 已明确部署模式包含%s", strings.Join(modes, "、")))
	}
	result.Message = strings.Join(issues, "；") + "。"
	return result
}

// carriedPairFormEvidence 用途 逐张表六从真实值格取得可核对原文。
// 参数 filing 为已配对备案表。
// 返回值 按字段分组的出处。勾选类字段优先保留实际选中段落。
func carriedPairFormEvidence(filing Document) [4][]Evidence {
	var refs [4][]Evidence
	for _, group := range filingSubcheckTables(filing, 6) {
		for i, field := range carriedPairFields {
			input := branchFieldInput(filing, group.rows, strings.Join(field.labels, "|"))
			if i == 0 {
				input = carriedDataNameInput(filing, group)
			}
			if !input.known || !filled(input.text) {
				continue
			}
			for _, candidate := range input.evidence {
				if i != 0 && containsOne(candidate.Quote, []string{"□", "☐"}) &&
					!containsOne(candidate.Quote, []string{"☑", "☒", "✓", "✔", "√"}) {
					continue
				}
				if ref, ok := semanticOriginalAnchor(filing, candidate); ok {
					refs[i] = appendUniqueEvidence(refs[i], ref)
				}
			}
		}
	}
	return refs
}

// carriedPairReportEvidence 用途 从 R04 正文与 R02 部署段提取实填依据。
// 参数 doc 为已配对定级报告。
// 返回值 按字段排列的 R04 正文引文，以及可核实的多云部署背景和类型。
func carriedPairReportEvidence(doc Document) ([4]Evidence, Evidence, []string) {
	var refs [4]Evidence
	var deployment Evidence
	var modes []string
	for i, section := range semanticSectionCodes(doc) {
		line := doc.Lines[i]
		if semanticReportHeading(line.Text) != "" || nonActualProtectionText.MatchString(line.Text) {
			continue
		}
		if section == "R02" && !deployment.HasDirectQuote() {
			if found := carriedPairCloudDeployment(line.Text); len(found) != 0 {
				deployment, _ = carriedPairReportAnchor(doc, line, reportCloudDeploymentStatements(line.Text)[0][1])
				modes = found
			}
		}
		if section != "R04" {
			continue
		}
		for n, field := range carriedPairFields {
			if refs[n].HasDirectQuote() || !field.reportText(line.Text) {
				continue
			}
			phrase := carriedPairReportPhrase(n, field, line.Text)
			if phrase != "" {
				refs[n], _ = carriedPairReportAnchor(doc, line, phrase)
			}
		}
	}
	return refs, deployment, modes
}

// carriedPairReportPhrase 用途 截取字段所在的实际内容，避免把同段其他事实当作原文依据。
// 参数 index、field、text 为字段序号、识别方式及原件段落。
// 返回值 包含本字段的连续原文短句，未识别时为空。
func carriedPairReportPhrase(index int, field carriedPairField, text string) string {
	switch index {
	case 0:
		return carriedDataNameList.FindString(text)
	case 2:
		return reportStorageClause(text)
	}
	for _, part := range strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune("。；;\n", r)
	}) {
		if field.reportText(part) {
			return strings.TrimSpace(part)
		}
	}
	return ""
}

// carriedPairReportAnchor 用途 为报告实填段落生成可高亮的原件引文。
// 参数 doc、line、phrase 为定级报告、实际段及本字段对应短语。
// 返回值 原文锚点及是否能够逐字回查。
func carriedPairReportAnchor(doc Document, line Line, phrase string) (Evidence, bool) {
	if phrase == "" {
		phrase = line.Text
	}
	// 截取真实的连续字符，不向用于核验的引文添加省略符。
	runes := []rune(maskPersonalData(strings.TrimSpace(phrase)))
	quote := string(runes[:min(180, len(runes))])
	ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, quote))
	if !ok {
		return Evidence{}, false
	}
	return ref, true
}
