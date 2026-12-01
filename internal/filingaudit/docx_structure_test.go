package filingaudit

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

// TestDOCXAuditRetainsCellEvidence 用途 验证仅有符号的单元格和背景仍可审核定位。
// 参数 t 为独立构建的 Word 文档测试上下文。
// 返回值 无。
func TestDOCXAuditRetainsCellEvidence(t *testing.T) {
	const xml = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>保护等级</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/><w:shd w:val="clear" w:fill="000000"/>
</w:tcPr><w:p><w:r><w:sym w:font="Wingdings" w:char="F0FE"/></w:r></w:p></w:tc>
<w:tc><w:p><w:r><w:t>第三列</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	part, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write([]byte(xml)); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	lines, err := Parse(t.Context(), "定级报告.docx", bytes.NewReader(data.Bytes()), int64(data.Len()), nil)
	if err != nil || len(lines) != 3 {
		t.Fatalf("意外的解析结果：%+v, %v", lines, err)
	}
	if !strings.Contains(lines[1].Text, "F0FE") || !strings.Contains(lines[1].Text, "000000") ||
		!strings.Contains(lines[1].Location, "保护等级") || !strings.Contains(lines[1].Location, "表 1 · 行 1 · 列 1") ||
		!strings.Contains(lines[2].Location, "列 3") {
		t.Fatalf("段落来源未保留表格格式及位置：%+v", lines)
	}
}
