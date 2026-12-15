package filingaudit

import (
	"regexp"
	"strings"
)

var unnamedStorageOption = regexp.MustCompile(`^[√✓✔☒☑]\s*[0-9０-９]*\s*((?:公有|私有|混合|政务|社区|行业)云|本单位机房|外单位机房|国内第三方托管机房|非云计算平台)[：: _＿　\t]*$`)

// unnamedStorageSites 用途 在存储位置标题的纵向合并范围内查找已选但未具名的地点。
// 参数 filing 为已解析的原件，table 为当前一张表六。
// 返回值 每个勾选项的原文定位，不把后续栏目或地理选项当成具体地点。
func unnamedStorageSites(filing Document, table filingSubcheckRows) []Evidence {
	cell, ok := findFilingConditionCell(table, carriedPairFields[2].labels...)
	if !ok || cell.label.Line == cell.value.Line {
		return nil
	}
	refs := branchCellInput(filing, cell.value, Evidence{}).evidence
	first := branchCellPosition(filing, cell.label)
	if first != nil && first.VerticalMerge == "restart" {
		next := first.Row + 1
		for _, row := range table.rows {
			if len(row.Cells) < 2 {
				continue
			}
			current := branchCellPosition(filing, row.Cells[0])
			if current == nil || current.Table != first.Table || current.Row != next ||
				current.Column != first.Column || current.VerticalMerge != "continue" {
				continue
			}
			refs = append(refs, branchCellInput(filing, row.Cells[1], Evidence{}).evidence...)
			next++
		}
	}
	var out []Evidence
	for _, candidate := range refs {
		ref, ok := carriedValueAnchor(filing, candidate)
		if !ok {
			continue
		}
		for _, choice := range conditionalSelectedOption.FindAllString(ref.Quote, -1) {
			if unnamedStorageOption.MatchString(choice) {
				selected := ref
				selected.Quote = choice
				out = appendUniqueEvidence(out, selected)
			}
		}
	}
	return out
}

// storageNameReview 用途 将地点名称缺失与分级差异分开，避免混入同一缺陷。
// 参数 subject 为表六数据类别，refs 为已勾选的地点类型原文。
// 返回值 只要求核实所缺名称的待核项。
func storageNameReview(subject string, refs []Evidence) ComprehensiveItem {
	var selected []string
	for _, ref := range refs {
		selected = append(selected, unnamedStorageOption.FindStringSubmatch(ref.Quote)[1])
	}
	return ComprehensiveItem{Domain: "data", Key: filingReportDataPair, Subject: subject + "存储位置",
		Status: "pending", Message: "表六未能明确具体地点名称，请补充已勾选的“" + strings.Join(selected, "、") + "”对应的名称。", Evidence: refs}
}
