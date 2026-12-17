package benchmarksample

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"strings"

	"grade-business/internal/wordtext"
)

const (
	contentTypes = `<?xml version="1.0" encoding="UTF-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
</Types>`
	relationships = `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`
	documentStart = `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`
)

// render 用途 只从脱敏段落和受限格式属性构造新的 DOCX，绝不复用原包成员。
// 参数 ctx 控制生成期限，doc 为已脱敏的本地结构。
// 返回值 仅含正文和必要声明的 DOCX 字节，或材料结构错误。
func render(ctx context.Context, doc content) ([]byte, error) {
	var body strings.Builder
	body.WriteString(documentStart)
	next := 0
	for _, table := range doc.tables {
		if len(table.Rows) == 0 || len(table.Rows[0]) == 0 {
			return nil, errUnreadable
		}
		first := table.Rows[0][0].FirstParagraph
		if err := doc.paragraphRange(&body, next, first); err != nil {
			return nil, err
		}
		end, err := doc.writeTable(&body, table, first)
		if err != nil {
			return nil, err
		}
		next = end
	}
	if err := doc.paragraphRange(&body, next, len(doc.paragraphs)); err != nil {
		return nil, err
	}
	body.WriteString("</w:body></w:document>")
	if body.Len() > maxTextBytes {
		return nil, errUnreadable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	err := writeFiles(writer, "", []member{
		{"[Content_Types].xml", []byte(contentTypes)},
		{"_rels/.rels", []byte(relationships)},
		{"word/document.xml", []byte(body.String())},
	})
	if err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// paragraphRange 用途 按解析顺序输出一段连续文字和标题等级，保留段落位置。
// 参数 body 为重建正文，start、end 为原段落的左闭右开范围。
// 返回值 结构无效或正文无法写出的错误。
func (doc content) paragraphRange(body *strings.Builder, start, end int) error {
	if start < 0 || end < start || end > len(doc.paragraphs) {
		return errUnreadable
	}
	for i := start; i < end; i++ {
		body.WriteString("<w:p>")
		if level := doc.structure[i].HeadingLevel; level > 0 && level <= 9 {
			fmt.Fprintf(body, `<w:pPr><w:outlineLvl w:val="%d"/></w:pPr>`, level-1)
		}
		body.WriteString(`<w:r><w:t xml:space="preserve">`)
		if err := xml.EscapeText(body, []byte(doc.paragraphs[i])); err != nil {
			return err
		}
		body.WriteString("</w:t></w:r></w:p>")
	}
	return nil
}

// writeTable 用途 按物理行列和段落边界重建表格，保留合并与矩阵底纹。
// 参数 body 为重建正文，table 为顶层表格，next 为其首段下标。
// 返回值 表格之后的段落下标，或段落错位错误。
func (doc content) writeTable(body *strings.Builder, table wordtext.Table, next int) (int, error) {
	body.WriteString("<w:tbl><w:tblPr/><w:tblGrid>")
	body.WriteString(strings.Repeat("<w:gridCol/>", len(table.Grid[0])))
	body.WriteString("</w:tblGrid>")
	for _, row := range table.Rows {
		body.WriteString("<w:tr>")
		for _, cell := range row {
			if cell.FirstParagraph != next || cell.End <= next {
				return 0, errUnreadable
			}
			writeCellStart(body, cell)
			if err := doc.paragraphRange(body, next, cell.End); err != nil {
				return 0, err
			}
			next = cell.End
			body.WriteString("</w:tc>")
		}
		body.WriteString("</w:tr>")
	}
	body.WriteString("</w:tbl>")
	return next, nil
}

// writeCellStart 用途 只写审核所需的合并属性和有限的底纹类别，舍弃任意属性值。
// 参数 body 为重建正文，cell 为原件物理单元格。
// 返回值 无。
func writeCellStart(body *strings.Builder, cell wordtext.TableCell) {
	body.WriteString("<w:tc><w:tcPr>")
	if cell.ColumnSpan > 1 {
		fmt.Fprintf(body, `<w:gridSpan w:val="%d"/>`, cell.ColumnSpan)
	}
	if cell.VerticalMerge == "restart" || cell.VerticalMerge == "continue" {
		fmt.Fprintf(body, `<w:vMerge w:val="%s"/>`, cell.VerticalMerge)
	}
	if fill := cell.DirectFill; fill != "" && fill != "FFFFFF" {
		if fill != "000000" {
			if fill[:2] == fill[2:4] && fill[:2] == fill[4:] {
				fill = "808080"
			} else {
				fill = "FFFF00"
			}
		}
		fmt.Fprintf(body, `<w:shd w:val="clear" w:fill="%s"/>`, fill)
	}
	body.WriteString("</w:tcPr>")
}
