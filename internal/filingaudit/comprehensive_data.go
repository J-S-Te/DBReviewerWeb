package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const detailedGradeMatch = "数据级别相符"

type detailedDataReading struct {
	name, grade, storage Evidence
	otherSites           []Evidence
	unnamedSites         []Evidence
	class                carriedDataClass
	place                string
}

// comprehensiveData 用途 对已配对材料逐张核对表六，并反查报告独有的数据类别。
// 参数 filing 为备案表，doc 为同对象报告。
// 返回值 按表序及报告顺序排列的级别、主存储和类别对应关系，区分重名与存储缺证。
func comprehensiveData(filing, doc Document) []ComprehensiveItem {
	if filing.Kind != form || doc.Kind != report || !sameDateComparisonObject(filing, doc) ||
		!separateMaterialSources(filing.evidenceAt("", ""), doc.evidenceAt("", "")) {
		return nil
	}
	confirmed := confirmedCrossObject(filing, doc)
	order, index := detailedReportData(filing, doc)
	var result []ComprehensiveItem
	var rows []detailedDataReading
	var labels []string
	var sheets []int
	count := map[string]int{}
	for sheet, table := range filingSubcheckTables(filing, 6) {
		label, row := detailedFormData(filing, table)
		names := splitDataList(label, "、")
		if len(names) > 1 && !slices.ContainsFunc(names, func(key string) bool { return index[key].name.HasDirectQuote() }) {
			category := branchFieldInput(filing, table.rows, "数据类别")
			key := carriedGradeScope(category.text)
			if ref, ok := carriedInputAnchor(filing, category); ok && index[key].name.HasDirectQuote() {
				// 名单按上位类别整体核对，不将类别确认结果倒推到单个字段。
				names = []string{key}
				row.name = ref
			}
		}
		if len(row.unnamedSites) > 0 {
			result = append(result, storageNameReview(label, row.unnamedSites))
		}
		for _, name := range names {
			rows = append(rows, row)
			labels = append(labels, name)
			sheets = append(sheets, sheet+1)
			count[name]++
		}
	}
	for i, left := range rows {
		name := labels[i]
		item := compareDetailedData(name, left, index[name])
		if name != "" && count[name] == 1 && !index[name].name.HasDirectQuote() {
			if parent, ref := includedDataParent(name, index); parent != "" {
				item.Message = "表六单列“" + name + "”，报告 R04 将其列入“" + parent + "”，未单独说明级别，请核实分级口径。"
				item.Evidence = appendUniqueEvidence(item.Evidence, ref)
			}
		}
		// 分级相符时，地点缺少名称已经按表单独提示。
		if len(left.unnamedSites) != 0 && count[name] == 1 && left.class&index[name].class != 0 {
			continue
		}
		if !confirmed && item.Status != "pending" {
			item.Status = "pending"
			item.Message = strings.TrimRight(item.Message, "。") + "，" + crossIdentityPending + "。"
		}
		if name == "" || count[name] > 1 {
			item.Subject = strings.TrimSpace(fmt.Sprintf("表六第%d张 %s", sheets[i], name))
			item.Status = "pending"
			item.Message = "表六数据名称无法唯一对应报告 R04，请核实分类范围。"
			item.storageGapOnly = false
			item.Evidence = nil
			for _, ref := range []Evidence{left.name, left.grade, left.storage} {
				if ref.HasDirectQuote() {
					item.Evidence = appendUniqueEvidence(item.Evidence, ref)
				}
			}
		}
		if len(item.Evidence) > 0 {
			result = append(result, item)
		}
	}
	for _, name := range order {
		if count[name] == 0 {
			result = append(result, compareDetailedData(name, detailedDataReading{}, index[name]))
		}
	}
	return result
}

var includedDataName = regexp.MustCompile(`[（(](?:含|包含|包括)(?:相关)?([^（）()、，,；;]+)[）)]`)

// includedDataParent 用途 在已定位的分级原句中查找明确包含该子项的唯一父类，不转用父类级别。
// 参数 name 为表六单列的数据名，index 为 R04 具名类别的核对索引。
// 返回值 唯一父类和分级引文，缺失、否定、示例或多义时返回空。
func includedDataParent(name string, index map[string]detailedDataReading) (string, Evidence) {
	var parent string
	var ref Evidence
	for label, row := range index {
		match := includedDataName.FindStringSubmatch(row.grade.Quote)
		if match == nil || strings.TrimSpace(match[1]) != name || !strings.Contains(row.grade.Quote, label+match[0]) {
			continue
		}
		if parent != "" {
			return "", Evidence{}
		}
		parent, ref = label, row.grade
	}
	return parent, ref
}

// detailedFormData 用途 将一张物理表六上的名称、拟定级别和存储值分别绑定至实填位置。
// 参数 filing 为备案表，table 为单张表六的行集合。
// 返回值 可核对的名称、级别与同格存储选项集合，缺项时不推断位置。
func detailedFormData(filing Document, table filingSubcheckRows) (string, detailedDataReading) {
	var row detailedDataReading
	var label string
	if name, ok := filingTableSixData(filing, table); ok {
		if ref, valid := semanticOriginalAnchor(filing, name.source); valid {
			label = carriedGradeScope(maskPersonalData(name.text))
			row.name = ref
		}
	} else {
		input := carriedDataNameInput(filing, table)
		if ref, ok := carriedInputAnchor(filing, input); ok && strings.Contains(ref.Quote, input.text) {
			row.name = ref
			label = carriedGradeScope(maskPersonalData(input.text))
		}
	}
	grade := branchFieldInput(filing, table.rows, strings.Join(carriedPairFields[1].labels, "|"))
	if ref, ok := carriedInputAnchor(filing, grade); ok {
		row.grade = ref
		row.class = dataClass(grade.text)
		// 同格多段的未选项可能仅带序号，按唯一勾选段取值，不能把后续模板文字拼入等级。
		if selected := branchSelectedOptions(ref.Quote, carriedGradeOptions); len(selected) == 1 &&
			len(conditionalSelectedOption.FindAllString(grade.text, 2)) == 1 {
			row.class = dataClass(selected[0])
		}
	}
	place, selected := carriedStorageValue(filing, table)
	row.unnamedSites = unnamedStorageSites(filing, table)
	if place != "" && len(row.unnamedSites) == 0 {
		row.place, row.storage, row.otherSites = place, selected[0], selected[1:]
	}
	return label, row
}

// detailedReportData 用途 根据 R04 实际清单及正向分级建立按名称索引的原件事实。
// 参数 filing 为备案表，doc 为同对象定级报告。
// 返回值 稳定的类别顺序与逐类证据，不向具名子集套用未限定范围的等级或地址。
func detailedReportData(filing, doc Document) ([]string, map[string]detailedDataReading) {
	index := map[string]detailedDataReading{}
	var order []string
	add := func(name string, ref Evidence) {
		if name == "" || name == "均" || maskPersonalData(name) != name || index[name].name.HasDirectQuote() || !ref.HasDirectQuote() {
			return
		}
		index[name] = detailedDataReading{name: ref}
		order = append(order, name)
	}
	for _, item := range batchReportCategories(doc) {
		name := carriedGradeScope(item.text)
		if strings.HasSuffix(name, "均") {
			continue
		}
		if ref, ok := semanticOriginalAnchor(doc, item.source); ok {
			add(name, ref)
		}
	}
	parts := batchReportClauses(doc)
	// 物理章节名带“情况”等后缀时，也可按 R04 的明确数量名单逐项核对。
	for _, part := range parts {
		if part.section != "R04" || len(countedDataLists(part.text)) == 0 {
			continue
		}
		if ref, ok := semanticOriginalAnchor(doc, part.ref); ok {
			names := carriedGradeScope(filingDataCount.FindStringSubmatch(part.text)[4])
			for _, name := range splitDataList(names, "、") {
				add(name, ref)
			}
		}
	}
	var grades []carriedGradeReading
	for _, grade := range pairedCarriedGrades(filing, doc) {
		if strings.HasPrefix(grade.ref.Quote, "全部数据均") || strings.HasPrefix(grade.ref.Quote, "所有数据均") {
			for _, name := range order {
				grades = append(grades, carriedGradeReading{name, grade.class, grade.ref})
			}
			continue
		}
		names := splitDataList(grade.name, "、")
		if grade.name == "" || len(names) > 1 && !strings.Contains(grade.ref.Quote, "均") {
			continue
		}
		for _, name := range names {
			add(name, grade.ref)
			grades = append(grades, carriedGradeReading{name, grade.class, grade.ref})
		}
	}
	for name, grade := range uniqueCarriedGradeScopes(grades) {
		row, exists := index[name]
		if !exists {
			continue
		}
		row.class, row.grade = grade.class, grade.ref
		index[name] = row
	}
	readDetailedStorage(doc, index)
	return order, index
}

// readDetailedStorage 用途 按分句核对实际地点，避免同句后续的否定流转声明吞掉存储证据。
// 参数 doc 为配对报告，index 为已确定的数据类别。
// 返回值 无。存储声明前存在计划、备份、否定等限定时停止采信本句。
func readDetailedStorage(doc Document, index map[string]detailedDataReading) {
	lines := actualProtectionLines(doc.Lines)
	for i, section := range semanticSectionCodes(doc) {
		line := lines[i]
		if section != reportCarriedData || line.Text == "" {
			continue
		}
		for _, sentence := range strings.Split(line.Text, "；") {
			for _, clause := range auditFactClauses(sentence) {
				if batchSpeculation.MatchString(clause) || nonPrimaryStorage.MatchString(clause) ||
					strings.Contains(clause, "备份") {
					break
				}
				bindDetailedStorage(doc, doc.evidenceAt(line.Location, ""), clause, index)
			}
		}
	}
	// 只补充未定位地点的上下文，不能把处理环节绑定为已核实地点。
	if processing := reportProcessingEvidence(doc); processing.HasDirectQuote() {
		for key, row := range index {
			if !row.storage.HasDirectQuote() {
				row.storage = processing
				index[key] = row
			}
		}
	}
}

var detailedStorageSubject = regexp.MustCompile(`^(.{1,80}?)(?:实际|均|主要)?(?:存储|存放|保存)`)

// bindDetailedStorage 用途 仅给当前具名数据或明确全量声明绑定主存储证据。
// 参数 doc 为报告，origin 为所在段落，clause 为当前短句，index 为 R04 类别索引。
// 返回值 无。保留多处不同的声明及其引文，不把不一致的地点并入单侧缺证。
func bindDetailedStorage(doc Document, origin Evidence, clause string, index map[string]detailedDataReading) {
	var name, place string
	all := false
	if reading := actualStorageReading(clause); reading.role == storagePrimary {
		name, place = reading.data, reading.site
	} else if subject := detailedStorageSubject.FindStringSubmatch(clause); subject != nil {
		name = carriedGradeScope(subject[1])
		all = subject[1] == "所有数据" || subject[1] == "全部数据" || subject[1] == "以上所有数据" ||
			groupedStorage.FindString(clause) == subject[1]+"均" && collectiveStorage(clause, len(index))
		// 复用主存储校验语法，名称为“记录”“信息”等时仅统一解析用的主语，证据仍引用原句。
		canonical := "数据" + strings.TrimPrefix(clause, subject[1])
		if reportStorageClause(canonical) == "" {
			return
		}
		site := reportActualStorage.FindStringSubmatch(canonical)[1]
		place = carriedReportStoragePlace(site)
	}
	if !all && index[name].name.Location == "" {
		return
	}
	origin.Quote = maskPersonalData(clause)
	ref, ok := semanticOriginalAnchor(doc, origin)
	if !ok {
		return
	}
	bind := func(key string) {
		row := index[key]
		if row.storage.Location != "" && (row.place != place || len(row.otherSites) != 0) {
			row.place = ""
			if len(row.otherSites) == 0 {
				row.otherSites = []Evidence{ref}
			}
		} else {
			row.place, row.storage = place, ref
		}
		index[key] = row
	}
	if !all {
		bind(name)
		return
	}
	for key := range index {
		bind(key)
	}
}

// compareDetailedData 用途 分别判定同类数据的分级及存储地点集合，只有互斥级别才能形成明确缺陷。
// 参数 subject 为数据名称，left、right 分别为表六和报告中的可核实事实。
// 返回值 一条类别对照结果，优先保留有分歧的字段位置。
func compareDetailedData(subject string, left, right detailedDataReading) ComprehensiveItem {
	row := ComprehensiveItem{Domain: "data", Key: filingReportDataPair, Subject: subject, Status: "pending"}
	if left.name.Location == "" || right.name.Location == "" {
		row.Message = "报告 R04 未定位到与表六对应的数据名称，请核实分类口径。"
		row.Evidence = []Evidence{left.name}
		if left.name.Location == "" {
			row.Message = "表六未定位到与报告 R04 对应的数据名称，请核实分类口径。"
			row.Evidence = []Evidence{right.name}
		}
		return row
	}
	grade := detailedGradeMatch
	storage := "主存储位置相符"
	row.Status = "checked"
	if left.place == "" || right.place == "" || left.place != right.place {
		row.Status = "pending"
		storage = "主存储位置不同，请核实是否为同一地点"
		if left.place == "" || right.place == "" {
			storage = detailedDataGap("主存储位置", left.place == "", right.place == "")
			switch {
			case len(right.otherSites) > 0:
				storage += "，请核实报告不同存储声明的适用范围"
			case left.place != "" && storageProcessingClause(right.storage.Quote) != "":
				storage += "。表六已填写存储位置，报告中的处理活动无法说明地点，请核实数据实际存放的机房或平台是否与表六一致"
			case left.place != "" && strings.Contains(right.storage.Quote, "云"):
				storage += "，请核实具体平台是否与表六实填一致"
			case left.place != "" && len(left.otherSites) > 0:
				storage += "。表六已填写多处存储位置，请核对表六与报告中各类数据的对应范围和主存储地点"
			case left.place != "":
				storage += "。表六已填写存储位置，请核实报告中对应的实际存放地点并区分备份位置"
			default:
				storage += "，请核实实际存放地点并区分备份位置"
			}
		}
	}
	if left.class == 0 || right.class == 0 {
		row.Status = "pending"
		grade = detailedDataGap("数据级别", left.class == 0, right.class == 0) + "，请核实分级声明是否涵盖该类数据"
	} else if left.class&right.class == 0 {
		row.Status = "defect"
		grade = "表六为" + left.class.label() + "，R04 为" + right.class.label() + "，级别不一致"
	}
	row.Message = grade + "，" + storage + "。"
	if len(left.unnamedSites) > 0 {
		row.Message = grade + "。"
	}
	refs := []Evidence{left.grade, right.grade, left.storage, right.storage, left.name, right.name}
	if row.Status == "pending" && left.class&right.class != 0 {
		// 仅报告侧缺少具体地点时可并入共同待核，两地相异、同侧多种矛盾声明需独立处理。
		row.storageGapOnly = left.place != "" && right.place == "" && len(right.otherSites) == 0

		// 共同地点待核时，两侧清单和地点优先，报告分级原句包含名单时可同时举证。
		reportName := right.name
		if strings.Contains(right.grade.Quote, subject) {
			reportName = right.grade
		}
		refs = []Evidence{left.name, reportName, left.storage, right.storage, left.grade, right.grade}
		if row.storageGapOnly || len(left.otherSites)+len(right.otherSites) > 0 {
			// 同一位置集中的各个实填选项和报告位置优先于已核对的等级。
			reportSite := right.storage
			if !reportSite.HasDirectQuote() {
				reportSite = reportName
			}
			refs = slices.Concat([]Evidence{left.storage, reportSite}, right.otherSites, left.otherSites,
				[]Evidence{left.name, reportName})
		}
	}
	for _, ref := range refs {
		if ref.HasDirectQuote() && len(row.Evidence) < 4 {
			row.Evidence = appendUniqueEvidence(row.Evidence, ref)
		}
	}
	return row
}

// detailedDataGap 用途 仅提示该类别中证据不完整的一侧及具体字段。
// 参数 field 为核对字段，formMissing 和 reportMissing 分别表示表六和报告缺少可定位的唯一值。
// 返回值 对应缺口的人工核实说明。
func detailedDataGap(field string, formMissing, reportMissing bool) string {
	side := "表六与报告 R04"
	if !formMissing {
		side = "报告 R04"
	} else if !reportMissing {
		side = "表六"
	}
	return side + "未能唯一确认该类数据的" + field
}

// detailedGroupGrades 用途 读取带有明确名单的共同分级声明，保留包含主语和分级的完整原句。
// 参数 doc 为已配对的定级报告。
// 返回值 仅本对象 R04 中可定位的分级，不借用相邻句子的名单。
func detailedGroupGrades(doc Document) []carriedGradeReading {
	var result []carriedGradeReading
	lines := actualProtectionLines(doc.Lines)
	for i, section := range semanticSectionCodes(doc) {
		if section != reportCarriedData || doc.Lines[i].Matrix != nil {
			continue
		}
		for _, sentence := range strings.FieldsFunc(lines[i].Text, func(r rune) bool {
			return strings.ContainsRune("。；;！？\n", r)
		}) {
			if nonActualProtectionText.MatchString(sentence) || nonCurrentCarriedGrade.MatchString(sentence) ||
				batchSpeculation.MatchString(sentence) {
				continue
			}
			statement := carriedGradeBasis.ReplaceAllString(strings.TrimSpace(sentence), "")
			match := namedGroupGrade.FindStringSubmatch(strings.TrimLeft(statement, "，, "))
			if match == nil || len(splitDataList(match[1], "，,")) != 1 {
				continue
			}
			scope := carriedGradeScope(match[1])
			if scope == "" {
				continue
			}
			origin := doc.evidenceAt(doc.Lines[i].Location, maskPersonalData(match[1]+match[2]))
			ref, ok := semanticOriginalAnchor(doc, origin)
			if !ok {
				continue
			}
			for _, name := range splitDataList(scope, "、") {
				result = append(result, carriedGradeReading{name, dataClass(match[3]), ref})
			}
		}
	}
	return result
}

var namedGroupGrade = regexp.MustCompile(
	`^([^：:。]{1,130})([，,]\s*均(?:为|属于|划分为|划为)\s*(一般数据|重要及以上数据|重要数据|核心数据))(?:[，,]|$)`)
