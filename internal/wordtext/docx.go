package wordtext

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

const (
	mainPart            = "word/document.xml"
	wordNamespace       = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	strictWordNamespace = "http://purl.oclc.org/ooxml/wordprocessingml/main"
	maxXML              = 2 << 20
	maxParagraphs       = 10000
)

// ErrInvalid 表示文件内容无法作为可读取的 Word 正文。
var ErrInvalid = errors.New("invalid or oversized word document")

// isWordName 识别 Word 的过渡和严格两类正文命名空间。
// 参数 name 为正文中的 XML 元素。
// 返回值 元素使用 Word 命名空间时为真。
func isWordName(name xml.Name) bool {
	return name.Space == wordNamespace || name.Space == strictWordNamespace
}

// DOCX 读取 Word 正文和表格中的段落，保留正文顺序。
// 参数 source 为归档内容，size 为归档的文件大小。
// 返回值 正文段落，或无法读取正文的错误。
func DOCX(source io.ReaderAt, size int64) ([]string, error) {
	paragraphs, err := DOCXParagraphs(source, size)
	if err != nil {
		return nil, err
	}
	var text []string
	for _, paragraph := range paragraphs {
		text = append(text, paragraph.Text)
	}
	return text, nil
}

// DOCXParagraphs 用途 读取附有原件结构及视觉属性的 Word 正文段落。
// 参数 source、size 为归档内容和实际文件大小。
// 返回值 按原文顺序排列的段落，或读取和解析错误。
func DOCXParagraphs(source io.ReaderAt, size int64) ([]Paragraph, error) {
	_, part, err := readDOCXSource(source, size)
	if err != nil {
		return nil, err
	}
	return readParagraphs(part)
}

// readDOCXSource 用途 打开有界 Word 归档并读取主文档 XML。
// 参数 source 和 size 为归档原件和大小。
// 返回值 归档目录、主文档 XML 和解析错误。
func readDOCXSource(source io.ReaderAt, size int64) (*zip.Reader, []byte, error) {
	archive, err := zip.NewReader(source, size)
	if err != nil || len(archive.File) > 2000 {
		return nil, nil, ErrInvalid
	}
	part, err := readDOCXXMLPart(archive.File, mainPart)
	return archive, part, err
}

// readDOCXXMLPart 用途 限量读取 DOCX 中名称唯一的 XML 部件。
// 参数 entries 为归档成员目录，name 为部件路径。
// 返回值 XML 内容，或部件缺失、重复及超限错误。
func readDOCXXMLPart(entries []*zip.File, name string) ([]byte, error) {
	var result []byte
	for _, entry := range entries {
		if entry.Name != name {
			continue
		}
		if result != nil || entry.UncompressedSize64 > maxXML {
			return nil, ErrInvalid
		}
		reader, err := entry.Open()
		if err != nil {
			return nil, ErrInvalid
		}
		result, err = io.ReadAll(io.LimitReader(reader, maxXML+1))
		reader.Close()
		if err != nil || len(result) == 0 || len(result) > maxXML {
			return nil, ErrInvalid
		}
	}
	if len(result) == 0 {
		return nil, ErrInvalid
	}
	return result, nil
}

type paragraphReader struct {
	stack           []xml.Name
	body            int
	paragraph       int
	text            int
	buffer          strings.Builder
	paragraphs      []Paragraph
	gotBody         bool
	current         Paragraph
	tables          []tablePosition
	tableCount      int
	collectPictures bool
	pictures        []docxPictureRef
	checkboxes      docxCheckboxReader
}

// readParagraphs 按正文顺序读取 Word 段落，包括表格单元格内的段落。
// 参数 source 为经限长的 DOCX 正文。
// 返回值 含空段落的有序段落文本，或无法解析的错误。
func readParagraphs(source []byte) ([]Paragraph, error) {
	state, err := decodeDOCXBody(source, false)
	return state.paragraphs, err
}

// decodeDOCXBody 用途 读取正文段落、表格结构及可选的内嵌图片引用。
// 参数 source 为限长的 DOCX 正文，collectPictures 表示是否记录图片引用。
// 返回值 已读正文和对应结构，或无法解析的错误。
func decodeDOCXBody(source []byte, collectPictures bool) (paragraphReader, error) {
	decoder := xml.NewDecoder(bytes.NewReader(source))
	state := paragraphReader{collectPictures: collectPictures}
	for {
		token, err := decoder.Token()
		if err == io.EOF && len(state.stack) == 0 && state.gotBody {
			return state, nil
		}
		if err != nil {
			return paragraphReader{}, ErrInvalid
		}
		switch node := token.(type) {
		case xml.StartElement:
			if !state.start(node) {
				return paragraphReader{}, ErrInvalid
			}
		case xml.EndElement:
			if !state.end() {
				return paragraphReader{}, ErrInvalid
			}
		case xml.CharData:
			if state.text > 0 {
				state.buffer.Write(node)
			}
			state.checkboxes.readInstruction(node)
		case xml.Directive:
			return paragraphReader{}, ErrInvalid
		}
	}
}

// start 跟踪正文内的段落与文本元素并限制 XML 嵌套。
// 参数 node 为开始读取的元素及其属性。
// 返回值 元素结构可接受时为真。
func (p *paragraphReader) start(node xml.StartElement) bool {
	name := node.Name
	depth := len(p.stack) + 1
	if depth > 128 || depth == 1 && (p.gotBody || !isWordName(name) || name.Local != "document") {
		return false
	}
	p.stack = append(p.stack, name)
	if p.paragraph != 0 && p.captureCheckbox(node) {
		return true
	}
	if !isWordName(name) {
		if p.collectPictures && p.paragraph != 0 {
			p.capturePicture(node)
		}
		return true
	}
	switch name.Local {
	case "body":
		if depth == 2 && !p.gotBody {
			p.body, p.gotBody = depth, true
		}
	case "p":
		if p.body > 0 && p.paragraph == 0 {
			p.paragraph = depth
		}
	case "t":
		if p.paragraph > 0 && p.text == 0 {
			p.text = depth
		}
	case "tab", "br":
		if p.paragraph > 0 {
			p.buffer.WriteByte(' ')
		}
	}
	if p.body != 0 {
		p.captureStructure(node)
	}
	return true
}

// end 结束元素读取并保留已读取的段落及位置。
// 参数 无。
// 返回值 段落数仍在限制内时为真。
func (p *paragraphReader) end() bool {
	depth := len(p.stack)
	name := p.stack[depth-1]
	p.stack = p.stack[:depth-1]
	p.checkboxes.end(depth)
	switch depth {
	case p.text:
		p.text = 0
	case p.paragraph:
		p.current.Text = strings.TrimSpace(p.buffer.String())
		p.paragraphs = append(p.paragraphs, p.current)
		p.current = Paragraph{}
		p.buffer.Reset()
		p.paragraph = 0
		p.checkboxes = docxCheckboxReader{}
	case p.body:
		p.body = 0
	}
	if p.body != 0 && name.Local == "tbl" && isWordName(name) && len(p.tables) != 0 {
		p.tables = p.tables[:len(p.tables)-1]
	}
	return len(p.paragraphs) <= maxParagraphs
}
