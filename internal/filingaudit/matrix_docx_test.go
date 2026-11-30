package filingaudit

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestBusinessMatrixSendsCellTextAndShading 用途 验证真实的 DOCX 单元格文字、坐标和底纹进入 AI 证据。
// 参数 t 提供带有修改文字、单元格底纹及段落底纹的合成定级报告。
// 返回值 无。
func TestBusinessMatrixSendsCellTextAndShading(t *testing.T) {
	var document bytes.Buffer
	archive := zip.NewWriter(&document)
	part, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprint(part, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p><w:r><w:t>表 一 业务信息安全保护等级矩阵表</w:t></w:r></w:p><w:tbl>`)
	if err != nil {
		t.Fatal(err)
	}
	rows := [][]string{
		{"业务信息安全被破坏时所侵害的客体", "对相应客体的侵害程度"},
		{"", "一般损害", `严重损害|000000`, "特别严重损害"},
		{"公民、法人和其他组织的合法权益", "第一级", "第二级", "第二级"},
		{`社会秩序、公共利益|000000`, "第二级", `已改文字|FFFF00`, "第四级"},
		{"国家安全或地区安全、国计民生", "第四级", "第五级", "第五级"},
	}
	for _, row := range rows {
		if _, err := fmt.Fprint(part, `<w:tr>`); err != nil {
			t.Fatal(err)
		}
		for _, cell := range row {
			value, fill, _ := strings.Cut(cell, "|")
			properties := ""
			if fill != "" {
				properties = `<w:tcPr><w:shd w:val="clear" w:fill="` + fill + `"/></w:tcPr>`
			}
			if _, err := fmt.Fprintf(part, `<w:tc>%s<w:p><w:pPr><w:shd w:fill="FF0000"/></w:pPr><w:r><w:t>%s</w:t></w:r></w:p></w:tc>`, properties, value); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := fmt.Fprint(part, `</w:tr>`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fmt.Fprint(part, `</w:tbl></w:body></w:document>`); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	lines, err := Parse(t.Context(), "定级报告.docx", bytes.NewReader(document.Bytes()), int64(document.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	sources, _ := prepareAISources(Document{Kind: report, Lines: lines})
	markedAxes := 0
	for _, source := range sources {
		cell := source.Prompt.Matrix
		if cell == nil {
			continue
		}
		if cell.DirectFill == "FF0000" {
			t.Fatal("段落底纹不能作为单元格底纹")
		}
		if cell.DirectFill == "000000" && (cell.X == 0 || cell.Y == 0) {
			markedAxes++
		}
	}
	if markedAxes != 2 {
		t.Fatalf("应同时保留行轴和列轴上的两个底纹标记，得到 %d 个", markedAxes)
	}
	for _, source := range sources {
		if source.Prompt.Text != "已改文字" {
			continue
		}
		encoded, err := json.Marshal(source.Prompt)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(encoded), `"matrixCell":{"table":1,"x":2,"y":2,"actualText":"已改文字","directFill":"FFFF00"}`) ||
			!strings.HasSuffix(source.Ref.Location, " 段") {
			t.Fatalf("矩阵证据应保留单元格文字、行列坐标、直接底纹及原文定位：%s", encoded)
		}
		return
	}
	t.Fatal("未找到表一改动过的单元格文字")
}
