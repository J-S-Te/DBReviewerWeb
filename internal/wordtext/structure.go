package wordtext

import (
	"encoding/xml"
	"strconv"
	"strings"
)

// Paragraph 保留正文段落及其中明确声明的 Word 结构信息。
type Paragraph struct {
	Text         string
	HeadingLevel int
	Cell         Cell
	Symbols      []Symbol
}

// Cell 保存当前段落所属的表格单元格位置及原始属性。
type Cell struct {
	Table, Row, Column, ColumnSpan int
	VerticalMerge, Fill, Pattern   string
}

// Symbol 表示 Word 私有字形，字符编码按对应字体解释。
type Symbol struct{ Font, Code string }

type tablePosition struct{ cell Cell }

// captureStructure 用途 读取段落、单元格及符号的直接结构和属性。
// 参数 node 为当前进入的 Word XML 元素。
// 返回值 无。
func (p *paragraphReader) captureStructure(node xml.StartElement) {
	parent := ""
	if len(p.stack) > 1 && isWordName(p.stack[len(p.stack)-2]) {
		parent = p.stack[len(p.stack)-2].Local
	}
	switch node.Name.Local {
	case "tbl":
		p.tableCount++
		p.tables = append(p.tables, tablePosition{cell: Cell{Table: p.tableCount}})
	case "tr", "tc", "gridSpan", "vMerge", "shd", "p":
		p.captureCell(node, parent)
	case "pStyle", "outlineLvl":
		if p.paragraph != 0 && parent == "pPr" {
			p.current.HeadingLevel = headingLevel(node)
		}
	case "sym":
		if p.paragraph != 0 {
			symbol := Symbol{wordAttr(node, "font"), wordAttr(node, "char")}
			p.current.Symbols = append(p.current.Symbols, symbol)
			if code, err := strconv.ParseUint(symbol.Code, 16, 16); err == nil {
				if char := checkboxGlyph(symbol.Font, uint16(code)); char != 0 {
					p.buffer.WriteRune(char)
				}
			}
		}
	}
}

// captureCell 用途 跟踪嵌套表格的行列及单元格格式。
// 参数 node、parent 为当前元素及其父级名称。
// 返回值 无。
func (p *paragraphReader) captureCell(node xml.StartElement, parent string) {
	if len(p.tables) == 0 {
		return
	}
	table := &p.tables[len(p.tables)-1]
	cell := &table.cell
	switch node.Name.Local {
	case "tr":
		*cell = Cell{Table: cell.Table, Row: cell.Row + 1}
	case "tc":
		*cell = Cell{Table: cell.Table, Row: cell.Row, Column: cell.Column + max(1, cell.ColumnSpan), ColumnSpan: 1}
	case "p":
		if p.paragraph == len(p.stack) {
			p.current.Cell = *cell
		}
	case "gridSpan", "vMerge", "shd":
		if parent == "tcPr" {
			applyCellAttribute(cell, node)
		}
	}
}

// applyCellAttribute 用途 保存明确声明的合并及底纹值。
// 参数 cell、node 为对应单元格和当前 Word 属性元素。
// 返回值 无。
func applyCellAttribute(cell *Cell, node xml.StartElement) {
	value := wordAttr(node, "val")
	switch node.Name.Local {
	case "gridSpan":
		if span, err := strconv.Atoi(value); err == nil && span > 0 && span <= 10000 {
			cell.ColumnSpan = span
		}
	case "vMerge":
		if value == "" {
			value = "continue"
		}
		cell.VerticalMerge = value
	case "shd":
		cell.Fill, cell.Pattern = wordAttr(node, "fill"), value
	}
}

// headingLevel 用途 识别直接大纲级别及常见 Word 标题样式。
// 参数 node 为当前段落样式或大纲级别属性。
// 返回值 一级到九级标题或零。
func headingLevel(node xml.StartElement) int {
	value := wordAttr(node, "val")
	if node.Name.Local == "outlineLvl" {
		if depth, err := strconv.Atoi(value); err == nil && depth >= 0 && depth < 9 {
			return depth + 1
		}
		return 0
	}
	value = strings.ReplaceAll(strings.ToLower(value), " ", "")
	for _, prefix := range []string{"heading", "标题"} {
		if suffix, ok := strings.CutPrefix(value, prefix); ok {
			if depth, err := strconv.Atoi(suffix); err == nil && depth > 0 && depth <= 9 {
				return depth
			}
		}
	}
	return 0
}

// wordAttr 用途 只读取属于 Word 命名空间的目标属性。
// 参数 node、name 为 XML 元素和属性本地名称。
// 返回值 属性值或空字符串。
func wordAttr(node xml.StartElement, name string) string {
	for _, attribute := range node.Attr {
		if attribute.Name.Local == name && isWordName(attribute.Name) {
			return attribute.Value
		}
	}
	return ""
}
