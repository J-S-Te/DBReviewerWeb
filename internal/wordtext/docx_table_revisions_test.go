package wordtext

import (
	"archive/zip"
	"bytes"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"
)

// TestDOCXDeletedTableContent 用途 确认整行和单格删除对正文、网格、图像与预览使用同一段序。
// 参数 t 为包含插入行、嵌套表和图片的合成归档测试上下文。
// 返回值 无，出现已删内容或任一定位不一致时失败。
func TestDOCXDeletedTableContent(t *testing.T) {
	raw := revisionTableArchive(t)
	reader := bytes.NewReader(raw)
	size := int64(len(raw))
	want := []string{"表题", "左格", "右格", "内格", "外格续文", "尾段"}
	paragraphs, tables, pictures, structure, err := DOCXWithTablesAndPictures(reader, size)
	if err != nil || !slices.Equal(paragraphs, want) {
		t.Fatalf("删除项不应占用段号，实际 %q，%v", paragraphs, err)
	}
	if len(tables) != 1 || len(tables[0].Rows) != 1 || len(tables[0].Rows[0]) != 2 ||
		len(tables[0].Grid[0]) != 3 || tables[0].Grid[0][1].ColumnSpan != 2 ||
		tables[0].Rows[0][1].Text != "右格 内格 外格续文" || tables[0].Rows[0][1].Paragraph != 2 {
		t.Fatalf("物理单元格与合并网格未同步 %+v", tables)
	}
	if len(pictures) != 1 || pictures[0].Paragraph != 3 || !pictures[0].VerifiedImage {
		t.Fatalf("仅应保留内格图片 %+v", pictures)
	}
	for index, cell := range []CellPosition{{}, {1, 1, 1}, {1, 1, 2}, {2, 1, 1}, {1, 1, 2}, {}} {
		if got := structure[index].CellPosition; got != cell {
			t.Errorf("第 %d 段格位为 %+v，期望 %+v", index+1, got, cell)
		}
	}
	preview, prefix, err := AnchoredDOCX(reader, size)
	if err != nil {
		t.Fatal(err)
	}
	assertRevisionPreview(t, preview, prefix, want)
}

// assertRevisionPreview 用途 核实预览副本已移除被删表格内容且可按段号、格位定位。
// 参数 t 为测试上下文，preview 为带书签归档，prefix 为书签前缀，want 为可见段落。
// 返回值 无，预览泄漏已删除值、丢失嵌套或存在多余书签时失败。
func assertRevisionPreview(t *testing.T, preview []byte, prefix string, want []string) {
	reader := bytes.NewReader(preview)
	size := int64(len(preview))
	part, err := docxPart(reader, size)
	if err != nil || bytes.Contains(part, []byte("废弃")) || bytes.Count(part, []byte("r:embed")) != 1 {
		t.Fatalf("预览仍含已删行格或图片，%v", err)
	}
	for _, key := range []string{"1", "2", "3", "4", "5", "6", "cell_1_1_1", "cell_1_1_2", "cell_2_1_1"} {
		if strings.Count(string(part), `fr:name="`+prefix+key+`"`) != 1 {
			t.Errorf("缺少或重复书签 %s", key)
		}
	}
	if bytes.Count(part, []byte(prefix)) != 9 {
		t.Error("已删除的行或格不应生成书签")
	}
	if got, err := DOCX(reader, size); err != nil || !slices.Equal(got, want) {
		t.Fatalf("预览与审核段落不一致 %q，%v", got, err)
	}
}

// revisionTableArchive 用途 生成同时包含普通段落、被删行格、有效嵌套表及图像的 DOCX。
// 参数 t 为内存归档的测试上下文。
// 返回值 仅供本测试读取的合成原件字节。
func revisionTableArchive(t *testing.T) []byte {
	const drawing = `<w:drawing><a:blip r:embed="pic"/></w:drawing>`
	const obsolete = `<w:p><w:r><w:t>废弃</w:t>` + drawing + `</w:r></w:p>`
	part := `<w:document xmlns:w="` + wordNamespace + `" xmlns:r="` + documentRelations + `"
 xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><w:body>
<w:p><w:r><w:t>表题</w:t></w:r></w:p><w:tbl>
<w:tr><w:trPr><w:tblHeader/><w:del w:id="1"/></w:trPr><w:tc>` + obsolete + `
<w:tbl><w:tr><w:tc>` + obsolete + `</w:tc></w:tr></w:tbl></w:tc></w:tr>
<w:ins><w:tr><w:trPr><w:ins w:id="2"/></w:trPr>
<w:tc><w:p><w:r><w:t>左格</w:t></w:r></w:p></w:tc>
<w:sdt><w:sdtContent><w:tc><w:tcPr><w:cellDel w:id="3"/></w:tcPr>` + obsolete + `</w:tc></w:sdtContent></w:sdt>
<w:tc><w:tcPr><w:cellIns w:id="4"/><w:gridSpan w:val="2"/></w:tcPr>
<w:p><w:r><w:t>右格</w:t></w:r></w:p><w:tbl>
<w:tr><w:trPr><w:del/></w:trPr><w:tc>` + obsolete + `</w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>内格</w:t>` + drawing + `</w:r></w:p></w:tc></w:tr></w:tbl>
<w:p><w:r><w:t>外格续文</w:t></w:r></w:p></w:tc></w:tr></w:ins></w:tbl>
<w:p><w:r><w:t>尾段</w:t></w:r></w:p></w:body></w:document>`
	var raster, data bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(&data)
	for name, content := range map[string][]byte{
		mainPart: []byte(part), "word/media/sample.png": raster.Bytes(),
		"word/_rels/document.xml.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="pic" Target="media/sample.png" Type="` + documentRelations + `/image"/></Relationships>`),
	} {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

// TestDOCXDirectTableDeletionOnly 用途 限定严格版和过渡版 Word 仅采纳当前行、格的直接删除标志。
// 参数 t 为历史属性、无关命名空间、段落标志和嵌套表的测试上下文。
// 返回值 无，误删有效文字或将被删除行格保留到预览时失败。
func TestDOCXDirectTableDeletionOnly(t *testing.T) {
	for _, namespace := range []string{strictWordNamespace, wordNamespace} {
		part := []byte(`<document xmlns="` + namespace + `" xmlns:x="urn:unrelated"><body><tbl>
<tr><trPr><del/></trPr><tc><p><r><t>废弃行</t></r></p></tc></tr>
<tr><trPr><x:del/><trPrChange><trPr><del/></trPr></trPrChange></trPr>
<tc><tcPr><x:cellDel/><tcPrChange><tcPr><cellDel/></tcPr></tcPrChange></tcPr>
<p><pPr><rPr><del/></rPr></pPr><r><t>有效</t></r><ins><r><t>插入</t></r></ins></p></tc>
<tc><tcPr><cellDel/></tcPr><p><r><t>废弃格</t></r></p></tc>
<tc><p><r><t>保留</t></r></p></tc></tr></tbl></body></document>`)
		got, err := readParagraphs(part, nil, nil)
		if err != nil || !slices.Equal(got, []string{"有效插入", "保留"}) {
			t.Errorf("使用 %s 的正文与期望不符 %q，%v", namespace, got, err)
		}
		prefix, marked, err := anchorParagraphs(part)
		if err != nil || bytes.Contains(marked, []byte("废弃")) ||
			!bytes.Contains(marked, []byte(prefix+"cell_1_1_2")) {
			t.Errorf("使用 %s 的预览内容或定位有误，%v", namespace, err)
		}
	}
}
