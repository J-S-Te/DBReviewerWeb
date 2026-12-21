package wordtext

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"
)

// TestUnwrapWordPreviewRejectsNamespaceAmplification 用途 验证超大命名空间不再被复制到每个子元素。
// 参数 t 为测试上下文。
// 返回值 无，放大样例被拒绝且正常包装仍可展开。
func TestUnwrapWordPreviewRejectsNamespaceAmplification(t *testing.T) {
	big := strings.Repeat("A", 50000)
	var hostile strings.Builder
	hostile.WriteString(`<w:document xmlns:w="` + wordNamespace + `"><w:body><w:sdt xmlns:a="` + big + `">`)
	for i := 0; i < 200; i++ {
		hostile.WriteString(`<w:x/>`)
	}
	hostile.WriteString(`</w:sdt></w:body></w:document>`)
	if out, err := unwrapWordPreview([]byte(hostile.String())); !errors.Is(err, ErrInvalid) {
		t.Fatalf("超大命名空间包装应被拒绝，输出 %d 字节，错误 %v", len(out), err)
	}
	normal := `<w:document xmlns:w="` + wordNamespace + `"><w:body><w:sdt xmlns:a="urn:small">` +
		`<w:p><w:r><w:t>正文</w:t></w:r></w:p></w:sdt></w:body></w:document>`
	out, err := unwrapWordPreview([]byte(normal))
	if err != nil || !bytes.Contains(out, []byte(`xmlns:a="urn:small"`)) {
		t.Fatalf("正常的局部命名空间仍应保留：%v", err)
	}
}

// TestDOCXRejectsOversizedTableGrid 用途 验证 gridSpan 展开前拒绝超限逻辑网格。
// 参数 t 为测试上下文。
// 返回值 无，超限文档返回 ErrInvalid 且边检函数判定一致。
func TestDOCXRejectsOversizedTableGrid(t *testing.T) {
	if tableGridWithinLimits([][]TableCell{{{ColumnSpan: 10000}}}) {
		t.Fatal("超出列数上限的单元格不应通过检查")
	}
	if !tableGridWithinLimits([][]TableCell{{{ColumnSpan: 2}, {ColumnSpan: 1}}}) {
		t.Fatal("正常合并单元格不应被拒绝")
	}
	part := `<w:document xmlns:w="` + wordNamespace + `"><w:body><w:tbl>` +
		`<w:tr><w:tc><w:tcPr><w:gridSpan w:val="10000"/></w:tcPr><w:p><w:r><w:t>x</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl></w:body></w:document>`
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte(part)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := DOCXWithTablesAndPictures(bytes.NewReader(archive.Bytes()), int64(archive.Len())); !errors.Is(err, ErrInvalid) {
		t.Fatalf("超限 gridSpan 应返回 ErrInvalid，实际 %v", err)
	}
}
