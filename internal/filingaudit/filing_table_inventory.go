package filingaudit

import (
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
)

var formalFilingInventoryTitle = regexp.MustCompile(
	`^(?:附件[二2])?(?:网络安全等级保护)?备案表(?:[（(]?20[0-9]{2}版[）)]?)?$`)
var partialFilingInventoryTitle = regexp.MustCompile(
	`^(?:(?:本次|本文件|本材料|本件|本附件|本册|本文档|本卷)?(?:仅|只)(?:上传|提交|提供|收到|包含|包括|收录|附)(?:了)?(?:部分|节选|摘录|表[一二三四五六1-6])|(?:备案表)?(?:节选|摘录|表格片段)(?:[:：]|$))` +
		`|(?:表[一二三四五六1-6](?:(?:至|到|[-—~～])表?[一二三四五六1-6])?|其余(?:备案)?表(?:格)?)(?:部分)?(?:另附|另册|另(?:行)?(?:提交|提供|上传))`)

type filingTableSheet struct {
	doc    *Document
	group  filingSubcheckRows
	ref    Evidence
	object filingBranchObject
}

type filingTableInventory struct {
	primary       *Document
	cover         Evidence
	sheets        [7][]filingTableSheet
	unrecognized  [7]bool
	complete      bool
	unitKnown     bool
	multipleUnits bool
}

type filingDeclaredPopulation struct {
	total      int
	known      bool
	byGrade    [6]int
	gradesRead bool
	refs       []Evidence
}

type filingInventoryObject struct {
	id       filingBranchObject
	label    string
	level    string
	levelRef []Evidence
	tech     string
	techRef  []Evidence
	data     []Document
}

// readFilingTableInventory 用途 收集同一备案批次的物理表和可核原件范围。
// 参数 docs、unit 为当前原件快照及备案绑定的单位。
// 返回值 汇总的实际物理表、封面和影响缺表判定的范围。
func readFilingTableInventory(docs []Document, unit Unit) filingTableInventory {
	inventory := filingTableInventory{unitKnown: strings.TrimSpace(unit.Name) != ""}
	units := make(map[string]bool)
	blocked := false
	for i := range docs {
		doc := &docs[i]
		if doc.Kind != form {
			if doc.Kind != report && !IsSupplementalMaterial(doc.Kind) && doc.UnreadableReason != "" {
				blocked = true
			}
			continue
		}
		if inventory.primary == nil {
			inventory.primary = doc
		}
		groups := filingSubcheckTables(*doc, 1, 2, 3, 4, 5, 6)
		cover, captions, uncertain := filingInventoryBounds(*doc, groups)
		blocked = blocked || uncertain
		if inventory.cover.Location == "" && cover.Location != "" {
			inventory.cover, inventory.primary = cover, doc
			inventory.complete = distinctFilingTableTypes(groups) >= 2
		}
		recordInventorySheets(&inventory, doc, groups, captions, units)
	}
	inventory.multipleUnits = len(units) > 1
	inventory.unitKnown = inventory.unitKnown || len(units) == 1
	inventory.complete = inventory.complete && !blocked && !inventory.multipleUnits
	return inventory
}

// filingInventoryBounds 用途 核实清点使用的是可读的正式备案范围和已辨认的物理表。
// 参数 doc、groups 为同一原件及已识别的物理表。
// 返回值 正式封面、标题出现次数和可能遗漏的原件范围标记。
func filingInventoryBounds(doc Document, groups []filingSubcheckRows) (Evidence, [7]int, bool) {
	var cover Evidence
	var captions [7]int
	docx := strings.EqualFold(path.Ext(doc.FileName), ".docx")
	uncertain := !docx || doc.UnreadableReason != "" || len(groups) == 0 ||
		containsOne(path.Base(doc.FileName), []string{"节选", "摘录", "片段", "部分表"})
	knownTables := make(map[int]bool, len(groups))
	firstTable := math.MaxInt
	for _, group := range groups {
		physical := group.table.page + 1
		knownTables[physical] = true
		firstTable = min(firstTable, physical)
	}
	for _, line := range doc.Lines {
		text := fieldText(line.Text)
		if line.Structure == nil || line.Structure.Table == 0 {
			if formalFilingInventoryTitle.MatchString(comparable(text)) && cover.Location == "" {
				cover = filingLineEvidence(doc, line, text)
			}
			if number := filingTableNumber(comparable(text)); number != 0 {
				captions[number]++
			}
			uncertain = uncertain || partialFilingInventoryTitle.MatchString(text)
			continue
		}
		if line.Structure.Table >= firstTable && !knownTables[line.Structure.Table] {
			uncertain = true
		}
	}
	return cover, captions, uncertain
}

// distinctFilingTableTypes 用途 区分完整封面下的可读正文与单张物理表片段。
// 参数 groups 为同一备案原件的已识别物理表。
// 返回值 实际观察到的不同表号数量。
func distinctFilingTableTypes(groups []filingSubcheckRows) int {
	var seen [7]bool
	count := 0
	for _, group := range groups {
		if !seen[group.table.number] {
			seen[group.table.number] = true
			count++
		}
	}
	return count
}

// recordInventorySheets 用途 登记物理表和正文单位依据，保护有标题但无可读表格的范围。
// 参数 inventory、doc、groups、captions、units 为清点结果、原件、物理表、标题计数和实际单位集合。
// 返回值 无。
func recordInventorySheets(inventory *filingTableInventory, doc *Document, groups []filingSubcheckRows,
	captions [7]int, units map[string]bool,
) {
	var counts [7]int
	for _, group := range groups {
		number := group.table.number
		sheet := filingTableSheet{doc: doc, group: group, ref: inventorySheetEvidence(*doc, group)}
		if number >= 2 && number <= 5 {
			sheet.object = filingBranchObjectAt(*doc, group)
			if number == 2 && sheet.object.name == "" {
				field := branchFieldInput(*doc, group.rows, "定级对象")
				if field.known && branchActualValue(field.text) {
					sheet.object.name = comparable(field.text)
					sheet.object.evidence = append(sheet.object.evidence, field.evidence...)
				}
			}
		}
		if number == 1 {
			field := branchFieldInput(*doc, group.rows, "单位名称|备案单位名称")
			if field.known && branchActualValue(field.text) {
				units[comparable(field.text)] = true
			}
		}
		counts[number]++
		inventory.sheets[number] = append(inventory.sheets[number], sheet)
	}
	for i := 1; i <= 6; i++ {
		inventory.unrecognized[i] = inventory.unrecognized[i] || captions[i] > counts[i]
	}
	for _, line := range doc.Lines {
		if line.Structure != nil && line.Structure.Table != 0 {
			break
		}
		text := strings.ReplaceAll(fieldText(line.Text), "：", ":")
		label, value, found := strings.Cut(text, ":")
		if found && comparable(label) == "备案单位" && branchActualValue(value) {
			units[comparable(value)] = true
		}
	}
}

// inventorySheetEvidence 用途 获取实际表首行或可打开的其他原件单元格位置。
// 参数 doc、group 为支持结构的原件和当前物理表。
// 返回值 具有对应原件摘录的表格位置。
func inventorySheetEvidence(doc Document, group filingSubcheckRows) Evidence {
	for _, row := range group.rows {
		for _, cell := range row.Cells {
			if ref := filingCellEvidence(doc, cell); locatedFilingCountEvidence(ref) {
				return ref
			}
		}
	}
	return doc.evidenceAt(group.first, "")
}

// readFilingDeclaredPopulation 用途 从同一物理表一的第14栏读取本次对象总数及可确认的各级分布。
// 参数 sheets 为本批同单位候选的物理表一。
// 返回值 唯一声明总数、可复算的等级分布和实际原件依据。
func readFilingDeclaredPopulation(sheets []filingTableSheet) filingDeclaredPopulation {
	if len(sheets) != 1 {
		return filingDeclaredPopulation{}
	}
	sheet := sheets[0]
	blocks := countBlocksOnPage(filingCountBlocks(*sheet.doc), sheet.group.table.page)
	blocks = slices.DeleteFunc(blocks, func(block filingCountBlock) bool { return block.key != filingCurrentCount })
	if len(blocks) != 1 {
		return filingDeclaredPopulation{}
	}
	block := blocks[0]
	total, ref, hasTotal := filingPhysicalTotal(*sheet.doc, block)
	if !hasTotal || total <= 0 || !locatedFilingCountEvidence(ref) {
		return filingDeclaredPopulation{}
	}
	population := filingDeclaredPopulation{total: total, known: true, refs: []Evidence{ref}}
	var reading evaluation
	counts := filingGradeCounts(*sheet.doc, &reading, block)
	sum := 0
	for grade, count := range counts {
		if total-sum < count {
			population.known = false
			population.refs = append(population.refs, reading.Evidence...)
			return population
		}
		sum += count
		population.byGrade[grade] = count
	}
	if len(counts) == 4 && len(reading.Manual) == 0 {
		population.known = sum == total
		population.gradesRead = population.known
		population.refs = append(population.refs, reading.Evidence...)
	}
	return population
}
