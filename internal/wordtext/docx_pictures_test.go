package wordtext

import (
	"archive/zip"
	"bytes"
	"image"
	"image/png"
	"reflect"
	"testing"
)

const pictureDocumentStart = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"
xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"
xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"
xmlns:v="urn:schemas-microsoft-com:vml">`

const pictureRelationshipStart = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
const testImageRelationship = ` Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"`

// TestDOCXWithPicturesAnchorsOnlyEmbeddedBodyImages 用途 验证正文图片的原件段落与关联文件。
// 参数 t 为含空段落、外链、删除内容和独立媒体成员的合成 Word 文件。
// 返回值 无。
func TestDOCXWithPicturesAnchorsOnlyEmbeddedBodyImages(t *testing.T) {
	document := pictureDocumentStart + `<w:body>
<w:p><w:r><a:blip r:embed="rIdDetached"/></w:r></w:p>
<w:tbl><w:tr>
<w:tc><w:p><w:r><w:t>云计算系统备案证明</w:t></w:r></w:p></w:tc>
<w:tc><w:p><w:r><w:drawing><a:blip r:embed="rIdBody"/></w:drawing>
<w:pict><v:imagedata r:id="rIdBody"/></w:pict></w:r></w:p></w:tc>
</w:tr></w:tbl>
<w:p><w:r><w:drawing><a:blip r:embed="rIdExternal"/><a:blip r:link="rIdDetached"/>
<a:blip r:embed="rIdMissing"/></w:drawing></w:r></w:p>
<w:p><w:del><w:r><w:drawing><a:blip r:embed="rIdDetached"/></w:drawing></w:r></w:del></w:p>
<w:p><w:r><w:pict><v:imagedata r:id="rIdOther"/></w:pict></w:r></w:p>
</w:body></w:document>`
	rels := pictureRelationshipStart +
		`<Relationship Id="rIdBody"` + testImageRelationship + ` Target="media/cloud%20proof.png"/>
<Relationship Id="rIdOther"` + testImageRelationship + ` Target="/word/media/other.png"/>
<Relationship Id="rIdMissing"` + testImageRelationship + ` Target="media/missing.png"/>
<Relationship Id="rIdDetached"` + testImageRelationship + ` Target="media/not-in-body.png"/>
<Relationship Id="rIdExternal"` + testImageRelationship + ` TargetMode="External" Target="media/not-in-body.png"/>
</Relationships>`
	raw := pictureDOCXFixture(t, document, rels, "word/media/cloud proof.png", "word/media/other.png",
		"word/media/not-in-body.png", "word/media/orphan.png")
	for _, includeData := range []bool{false, true} {
		paragraphs, pictures, err := DOCXWithPictures(bytes.NewReader(raw), int64(len(raw)), includeData)
		if err != nil || len(paragraphs) != 6 || len(pictures) != 2 {
			t.Fatalf("正文段与图片数量错误：段数 %d，图片 %+v，错误 %v", len(paragraphs), pictures, err)
		}
		if paragraphs[1].Text != "云计算系统备案证明" || paragraphs[2].Text != "" ||
			paragraphs[1].Cell.Row != paragraphs[2].Cell.Row || paragraphs[2].Cell.Column != 2 {
			t.Fatalf("正文段与图片单元格未保留：%+v", paragraphs)
		}
		for i, paragraph := range []int{3, 6} {
			picture := pictures[i]
			if picture.Paragraph != paragraph || picture.MIME != "image/png" ||
				(len(picture.Data) > 0) != includeData {
				t.Fatalf("图片类型、正文位置或数据范围错误：%+v", picture)
			}
		}
		original, err := DOCXParagraphs(bytes.NewReader(raw), int64(len(raw)))
		if err != nil || !reflect.DeepEqual(original, paragraphs) {
			t.Fatalf("段落与预览结果不一致：%+v %v", original, err)
		}
	}
}

// TestDOCXWithPicturesRejectsAmbiguousOrInvalidTargets 用途 阻止错用重复、越界和伪装图片的关系。
// 参数 t 为合成文件关系和带错误名称的媒体成员。
// 返回值 无。
func TestDOCXWithPicturesRejectsAmbiguousOrInvalidTargets(t *testing.T) {
	document := pictureDocumentStart + `<w:body><w:p><w:r><w:drawing>
<a:blip r:embed="rIdRepeat"/><a:blip r:embed="rIdEscape"/>
<a:blip r:embed="rIdFake"/><a:blip r:embed="rIdWrongType"/>
</w:drawing></w:r></w:p></w:body></w:document>`
	rels := pictureRelationshipStart +
		`<Relationship Id="rIdRepeat"` + testImageRelationship + ` Target="media/duplicate.png"/>
<Relationship Id="rIdEscape"` + testImageRelationship + ` Target="../../escaped.png"/>
<Relationship Id="rIdFake"` + testImageRelationship + ` Target="document.xml"/>
<Relationship Id="rIdWrongType" Type="urn:other" Target="media/valid.png"/>
</Relationships>`
	raw := pictureDOCXFixture(t, document, rels, "word/media/duplicate.png", "word/media/duplicate.png",
		"escaped.png", "word/media/valid.png")
	paragraphs, pictures, err := DOCXWithPictures(bytes.NewReader(raw), int64(len(raw)), false)
	if err != nil || len(paragraphs) != 1 || len(pictures) != 0 {
		t.Fatalf("错误媒体关系不得作为有效图片，也不影响正文：%+v %+v %v", paragraphs, pictures, err)
	}
}

// pictureDOCXFixture 用途 使用真实 PNG 数据构建可读的 Word 归档。
// 参数 t 为测试上下文，document 和 rels 为原件与关系 XML，images 为图片成员名称。
// 返回值 独立 Word 归档字节。
func pictureDOCXFixture(t *testing.T, document, rels string, images ...string) []byte {
	t.Helper()
	var contents, picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(&contents)
	entries := []struct {
		name, body string
	}{{"word/document.xml", document}, {"word/_rels/document.xml.rels", rels}}
	for _, name := range images {
		entries = append(entries, struct{ name, body string }{name, picture.String()})
	}
	for _, entry := range entries {
		writer, err := archive.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return contents.Bytes()
}
