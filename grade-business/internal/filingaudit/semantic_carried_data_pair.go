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

// countedDataLists 用途 复用清单张数口径，定位名称与声明数量相符的连续原句。
// 参数 text 为报告正文，可能包含多条分级和存储说明。
// 返回值 可逐字回引的名单语句，排除开放清单及数量不符的陈述。
func countedDataLists(text string) []string {
	var lists []string
	for _, raw := range strings.Split(text, "。") {
		raw = strings.TrimSpace(raw)
		m := filingDataCount.FindStringSubmatch(raw)
		if m == nil || m[1]+m[3] == "" || m[4] == "" || filingDataOpenScope.MatchString(raw) || nonActualProtectionText.MatchString(raw) {
			continue
		}
		count, ok := topologyPrintedCount(comparable(m[2]))
		if ok && count > 0 && len(carriedDataNames(m[4])) == count {
			lists = append(lists, raw)
		}
	}
	return lists
}

// matchingCarriedDataDeclaration 用途 逐张比对同对象表六具名清单与报告中的逐项或集体声明。
// 参数 filing、doc 为经同对象配对的备案表和定级报告。
// 返回值 具名数据、分级、无对外交互及共同存储地点集合均已证实的双侧证据。
func matchingCarriedDataDeclaration(filing, doc Document) []Evidence {
	if !sameDateComparisonObject(filing, doc) || !separateMaterialSources(filing.evidenceAt("", ""), doc.evidenceAt("", "")) {
		return nil
	}
	groups := filingSubcheckTables(filing, 6)
	var names []string
	var refs []Evidence
	var place string
	for _, group := range groups {
		name := carriedDataNameInput(filing, group)
		grade := branchFieldInput(filing, group.rows, "拟定数据级别|数据级别")
		interaction := carriedPairInput(filing, group, 3)
		inputs := []filingBranchInput{name, grade, interaction}
		scope := carriedGradeScope(name.text)
		entries := splitDataList(scope, "、")
		if scope == "" || !generalAndInternal(grade.text, interaction.text) {
			return nil
		}
		names = append(names, entries...)
		actual, storage := carriedStorageValue(filing, group)
		if actual == "" || place != "" && place != actual {
			return nil
		}
		place = actual
		refs = append(refs, storage...)
		for _, input := range inputs {
			anchor, ok := carriedInputAnchor(filing, input)
			if !ok {
				return nil
			}
			refs = append(refs, anchor)
		}
	}
	slices.Sort(names)
	if len(names) == 0 || len(slices.Compact(names)) != len(names) {
		return nil
	}
	reportRefs := carriedDataReportAgreement(doc, names, place, pairedCarriedGrades(filing, doc)...)
	if len(reportRefs) == 0 {
		return nil
	}
	return append(reportRefs, refs...)
}

// generalAndInternal 用途 确认当前值格只选一般数据和无交互。
// 参数 grade、interaction 为同张表六的级别与对外交互原文。
// 返回值 两项均有明确且唯一的选择时为真。
func generalAndInternal(grade, interaction string) bool {
	selected := markedFilingOption.FindAllString(interaction, -1)
	if len(selected) != 1 {
		return false
	}
	choice, _, ok := filingExternalInteractionParty(selected[0])
	return ok && choice == "无交互" && slices.Equal(branchSelectedOptions(grade, "一般数据|重要及以上数据"), []string{"一般数据"})
}

// carriedInputAnchor 用途 只回引实际勾选的值段，不把同格首行未选项当证据。
// 参数 filing 为备案表，input 为同一格的全部可见段落。
// 返回值 实填值的物理来源和定位状态。
func carriedInputAnchor(filing Document, input filingBranchInput) (Evidence, bool) {
	if !input.known {
		return Evidence{}, false
	}
	marked := filingBranchBox.MatchString(input.text)
	for _, candidate := range input.evidence {
		if marked && !strings.ContainsAny(candidate.Quote, "√✓✔☒☑") {
			continue
		}
		if ref, ok := carriedValueAnchor(filing, candidate); ok {
			return ref, true
		}
	}
	return Evidence{}, false
}

// carriedValueAnchor 用途 核验选中段的逐字出处，展示摘录只折叠空格时恢复原文。
// 参数 filing 为备案表，candidate 为同一值格中的一个段落摘录。
// 返回值 含实际坐标的原文证据及是否成功，不能从邻段补值。
func carriedValueAnchor(filing Document, candidate Evidence) (Evidence, bool) {
	if ref, ok := semanticOriginalAnchor(filing, candidate); ok {
		return ref, true
	}
	for _, line := range filing.Lines {
		if line.Location != candidate.Location {
			continue
		}
		raw := maskPersonalData(fieldText(line.Text))
		if strings.Join(strings.Fields(raw), " ") == candidate.Quote {
			candidate.Quote = raw
			return semanticOriginalAnchor(filing, candidate)
		}
	}
	return Evidence{}, false
}

// carriedPairInput 用途 按实际表六值格取证，兼容独立栏号、同格两位栏号及旧版文字层。
// 参数 filing、group 为备案原件和单张表六，index 为核对字段序号。
// 返回值 仅含本栏各段的输入，栏名或取值范围不唯一时不推断邻格内容。
func carriedPairInput(filing Document, group filingSubcheckRows, index int) filingBranchInput {
	if index == 0 {
		return carriedDataNameInput(filing, group)
	}
	labels := carriedPairFields[index].labels
	if cell, ok := findFilingConditionCell(group, labels...); ok && cell.label.Line != cell.value.Line {
		return branchCellInput(filing, cell.value, branchLabelEvidence(filing, cell.label))
	}
	return branchFieldInput(filing, group.rows, strings.Join(labels, "|"))
}

var selectedStorageSite = regexp.MustCompile(
	`^[√✓✔☒☑]\s*[0-9０-９]*\s*(?:非云计算平台[：:\s_＿]*|` +
		carriedCloudMode.String() + `[：:\s_＿]+)([^□☐√✓✔☒☑、，,；;]+)$`)

// carriedStorageValue 用途 从当张表六取出全部已选位置，每个地点保留自己的值格原段。
// 参数 filing 为备案表，group 为当前物理表六。
// 返回值 可与报告比较的位置集合键和选中引文，未选、选中项不完整或无法定位时不推断。
func carriedStorageValue(filing Document, group filingSubcheckRows) (string, []Evidence) {
	input := carriedPairInput(filing, group, 2)
	if !input.known {
		return "", nil
	}
	if !filingBranchBox.MatchString(input.text) {
		ref, ok := carriedInputAnchor(filing, input)
		if !ok || !reportStoragePlace.MatchString(input.text) || !strings.Contains(ref.Quote, input.text) {
			return "", nil
		}
		return carriedReportStoragePlace(input.text), []Evidence{ref}
	}
	var sites []string
	var refs []Evidence
	for _, candidate := range input.evidence {
		if !conditionalSelectedOption.MatchString(candidate.Quote) {
			continue
		}
		ref, ok := carriedValueAnchor(filing, candidate)
		if !ok {
			return "", nil
		}
		for _, raw := range conditionalSelectedOption.FindAllString(ref.Quote, -1) {
			ref.Quote = strings.TrimRight(raw, " 	　、，,；;")
			match := selectedStorageSite.FindStringSubmatch(ref.Quote)
			if match == nil {
				return "", nil
			}
			sites = append(sites, strings.Trim(match[1], " \t　_＿"))
			refs = append(refs, ref)
		}
	}
	if len(sites) != len(conditionalSelectedOption.FindAllString(input.text, -1)) {
		return "", nil
	}
	return carriedReportStoragePlace(sites...), refs
}

// carriedReportStoragePlace 用途 统一备案表与报告的地点比较口径，保留集合边界及括号内的平台限定。
// 参数 sites 为同一数据范围明示的全部存储位置。
// 返回值 排序去重的完整集合键，开放、主备混述或有歧义时为空。
func carriedReportStoragePlace(sites ...string) string {
	var keys []string
	for _, raw := range sites {
		parts := splitDataList(raw, "、")
		if len(parts) == 0 {
			return ""
		}
		for _, site := range parts {
			if !branchActualValue(site) || nonPrimaryStorage.MatchString(site) ||
				containsOne(site, []string{"备份", "或", "以及", "待填", "不明", "待核", "等地", "分别"}) {
				return ""
			}
			name := comparable(strings.TrimSuffix(strings.TrimSuffix(site, "的数据库中"), "的数据库"))
			if name == "" || name == "云平台" || name == "云环境" || carriedCloudMode.FindString(name) == name {
				return ""
			}
			keys = append(keys, name)
		}
	}
	slices.Sort(keys)
	return strings.Join(slices.Compact(keys), "、")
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

var internalDataOnly = regexp.MustCompile(`^(?:全部数据|所有数据|上述数据|本系统数据|数据)?(?:均)?(?:不向外部(?:传输|共享|提供)|无对外(?:交互|交换|流转)|不对外(?:传输|共享|提供))$`)

var groupedStorage = regexp.MustCompile(`^([0-9０-９零〇一二两三四五六七八九十]+)类数据均`)

// collectiveStorage 用途 确认共同地点声明覆盖全部数据，不能用单类存储位置核销其余类。
// 参数 clause 为存储原句，total 为实际数据类别数。
// 返回值 明确指向全量集合或声明件数相同时为真。
func collectiveStorage(clause string, total int) bool {
	if m := groupedStorage.FindStringSubmatch(clause); m != nil {
		count, ok := topologyPrintedCount(comparable(m[1]))
		return ok && count == total
	}
	return strings.HasPrefix(clause, "以上所有数据") || strings.HasPrefix(clause, "全部数据") ||
		strings.HasPrefix(clause, "所有数据") ||
		strings.HasPrefix(clause, "上述数据均") || strings.HasPrefix(clause, "以上数据均")
}

type carriedAgreement struct {
	names, grades            []string
	paired                   []carriedGradeReading
	place                    string
	listed, internal, stored bool
	refs                     []Evidence
}

// carriedDataReportAgreement 用途 核对 R04 实填名单、每项分级、对外交互及共同存储地点。
// 参数 doc 为同对象报告，names 为实填全称，place 为共同地点，paired 为已对齐表六的分级。
// 返回值 全部事实均有原件支持时返回引文，部分覆盖或有反证时为空。
func carriedDataReportAgreement(doc Document, names []string, place string, paired ...carriedGradeReading) []Evidence {
	a := carriedAgreement{names: names, place: place, paired: paired}
	for i, section := range semanticSectionCodes(doc) {
		line := doc.Lines[i]
		if section != "R04" || nonActualProtectionText.MatchString(line.Text) {
			continue
		}
		if contraryCarriedData.MatchString(line.Text) {
			return nil
		}
		for _, raw := range strings.FieldsFunc(line.Text, func(r rune) bool { return strings.ContainsRune("。；;\n", r) }) {
			if !a.readStatement(doc, line, strings.TrimSpace(raw)) {
				return nil
			}
		}
	}
	slices.Sort(a.grades)
	if !a.listed || !a.internal || !a.stored || !slices.Equal(names, slices.Compact(a.grades)) {
		return nil
	}
	return a.refs
}

// readStatement 用途 先核对完整列举句，再按短句核对逐类分级、共同地点及流转。
// 参数 doc、line、text 为报告、物理段和当前句。
// 返回值 发现相反声明、清单不等或所用证据无法定位时为假。
func (a *carriedAgreement) readStatement(doc Document, line Line, text string) bool {
	if text == "" {
		return true
	}
	if m := carriedDataNameList.FindStringSubmatch(text); m != nil {
		if !slices.Equal(a.names, carriedDataNames(m[1])) {
			return false
		}
		a.listed = true
	} else if m := filingDataCount.FindStringSubmatch(text); m != nil && m[1]+m[3] != "" {
		if len(countedDataLists(text)) != 1 || !slices.Equal(a.names, carriedDataNames(m[4])) {
			return false
		}
		a.listed = true
	} else if carriedParentGrade.MatchString(text) {
		// 仅接受与同张表六完整对应的共同分级，不剥掉括号后只比较父类。
		if !slices.ContainsFunc(a.paired, func(grade carriedGradeReading) bool {
			return grade.ref.Location == line.Location && strings.HasSuffix(text, grade.ref.Quote) &&
				grade.class == carriedGeneral && grade.name == strings.Join(a.names, "、")
		}) {
			return false
		}
		a.listed = true
		a.grades = append(a.grades, a.names...)
	} else if m := carriedDataGeneralList.FindStringSubmatch(text); m != nil && m[0] == text {
		if !slices.Equal(a.names, carriedDataNames(strings.TrimPrefix(m[1], "其中"))) {
			return false
		}
		a.grades = append(a.grades, a.names...)
	} else if mergedReportFacts["report_data_exchange"].FindString(text) == text {
		a.internal = true
	} else {
		for _, clause := range auditFactClauses(text) {
			if !a.readClause(doc, line, clause) {
				return false
			}
		}
		return true
	}
	return a.addQuote(doc, line, text)
}

// readClause 用途 识别当前短句所声明的字段，拒绝以部分数据的专属地点代表全量。
// 参数 doc、line、clause 为报告、物理段和连续原句。
// 返回值 声明不冲突且已取证，或该短句与待核事实无关时为真。
func (a *carriedAgreement) readClause(doc Document, line Line, clause string) bool {
	switch {
	case internalDataOnly.MatchString(clause):
		a.internal = true
	case namedBusinessDataGrade.MatchString(clause):
		m := namedBusinessDataGrade.FindStringSubmatch(clause)
		if m[2] != "一般" || nonCurrentBusinessDataGrade.MatchString(clause) {
			return false
		}
		a.grades = append(a.grades, comparable(m[1]))
	case a.place != "" && reportStorageClause(clause) != "":
		if len(a.names) > 1 && !collectiveStorage(clause, len(a.names)) {
			return false
		}
		match := reportActualStorage.FindStringSubmatch(clause)
		if match == nil || carriedReportStoragePlace(match[1]) != a.place {
			return false
		}
		a.stored = true
	case containsOne(clause, []string{"对接", "交换", "交互", "流转", "传输", "共享", "对外提供", "上报", "推送", "重要数据", "核心数据"}):
		return false
	default:
		return true
	}
	return a.addQuote(doc, line, clause)
}

// addQuote 用途 将核对过的声明绑定到同一原件物理段。
// 参数 doc、line、text 分别为报告、段落及用于认定的完整短句。
// 返回值 只有能完整回查的原件声明才允许自动核销。
func (a *carriedAgreement) addQuote(doc Document, line Line, text string) bool {
	ref, ok := carriedPairReportAnchor(doc, line, text)
	if !ok || ref.Quote != maskPersonalData(text) {
		return false
	}
	a.refs = append(a.refs, ref)
	return true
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
		func(text string) bool {
			return carriedDataNameList.MatchString(text) || len(countedDataLists(text)) != 0
		}},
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

const (
	carriedStorageMissing  = "报告 R04 缺少可定位的数据存储位置"
	carriedStorageGeneric  = "报告 R04 仅说明云环境，未能唯一确认具体存储平台"
	carriedStorageGuidance = "，表六已填写存储位置，请核实报告中对应的主存储机房或平台"
)

// carriedPairOnlyStorageGap 用途 判定双边待核是否仅需补充报告的主存储地点。
// 参数 message 为表六与 R04 的原始待核说明。
// 返回值 只含报告地点缺口和可选部署背景时为真，其他字段缺口不可一并核销。
func carriedPairOnlyStorageGap(message string) bool {
	gap, context, found := strings.Cut(strings.TrimSuffix(message, "。"), "；")
	if found && (!strings.HasPrefix(context, "R02 已明确部署模式包含") || strings.Contains(context, "；")) {
		return false
	}
	return gap == carriedStorageMissing || gap == carriedStorageMissing+carriedStorageGuidance ||
		gap == carriedStorageGeneric
}

// reportProcessingEvidence 用途 绑定 R04 处理活动原文作为位置待核的背景。
// 参数 doc 为同对象定级报告。
// 返回值 可回查原文，无有效处理活动时返回空证据。
func reportProcessingEvidence(doc Document) Evidence {
	for i, section := range semanticSectionCodes(doc) {
		if section != reportCarriedData {
			continue
		}
		line := doc.Lines[i]
		if quote := storageProcessingClause(line.Text); quote != "" {
			if ref, ok := carriedPairReportAnchor(doc, line, quote); ok {
				return ref
			}
		}
	}
	return Evidence{}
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
			if i == 2 && !specificStorageClause(body[i].Quote) {
				issues = append(issues, carriedStorageGeneric)
				result.Evidence = appendUniqueEvidence(result.Evidence, formRefs[i]...)
				result.Evidence = appendUniqueEvidence(result.Evidence, body[i])
			}
			related = appendUniqueEvidence(related, body[i])
		} else {
			issue := "报告 R04 缺少可定位的" + field.name
			result.Evidence = appendUniqueEvidence(result.Evidence, formRefs[i]...)
			if i == 2 {
				issue = carriedStorageMissing
				if len(formRefs[i]) > 0 {
					issue += carriedStorageGuidance
				}
				if ref := reportProcessingEvidence(doc); ref.HasDirectQuote() {
					result.Evidence = appendUniqueEvidence(result.Evidence, ref)
				}
			}
			issues = append(issues, issue)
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
		for i := range carriedPairFields {
			if i == 2 {
				if places, selected := carriedStorageValue(filing, group); places != "" {
					refs[i] = appendUniqueEvidence(refs[i], selected...)
				}
				continue
			}
			input := carriedPairInput(filing, group, i)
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
	if !refs[0].HasDirectQuote() {
		for _, grade := range append(reportCarriedGradeReadings(doc), detailedGroupGrades(doc)...) {
			if grade.name != "" {
				refs[0] = grade.ref
				break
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
		if lists := countedDataLists(text); len(lists) > 0 {
			return lists[0]
		}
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
