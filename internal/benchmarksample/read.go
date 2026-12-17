package benchmarksample

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"grade-business/internal/localwork"
	"grade-business/internal/wordtext"
)

const (
	maxDocumentBytes = 20 << 20
	maxTextBytes     = 2 << 20
	maxParagraphs    = 10000
)

var errUnreadable = errors.New("材料无可读正文、格式异常或超出大小限制")

type content struct {
	paragraphs []string
	tables     []wordtext.Table
	structure  map[int]wordtext.ParagraphStructure
}

// readDocument 用途 本地提取一份材料的可见段落和结构，不将原件路径或工具错误传出。
// 参数 ctx 控制本机工具运行期限，doc 包含格式名和有界字节。
// 返回值 临时正文结构或安全的解析错误。
func readDocument(ctx context.Context, doc Document) (content, error) {
	if err := ctx.Err(); err != nil {
		return content{}, err
	}
	size := int64(len(doc.Data))
	if size == 0 || size > maxDocumentBytes {
		return content{}, errUnreadable
	}
	ext := strings.ToLower(filepath.Ext(doc.Name))
	if ext == ".pdf" {
		return readPDF(ctx, doc.Data)
	}
	if ext != ".doc" && ext != ".docx" {
		return content{}, errors.New("样本仅支持 DOCX、DOC 和含可读文字层的 PDF 材料")
	}
	source, size, release, err := wordtext.OpenWordDOCX(ctx, "input"+ext, bytes.NewReader(doc.Data), size)
	if err != nil {
		if ctx.Err() != nil {
			return content{}, ctx.Err()
		}
		if errors.Is(err, wordtext.ErrDOCConverterUnavailable) {
			return content{}, err
		}
		return content{}, errUnreadable
	}
	defer release()
	if !boundedWordGrid(source, size) {
		return content{}, errUnreadable
	}
	text, tables, _, structure, err := wordtext.DOCXWithTablesAndPictures(source, size)
	if err != nil || strings.TrimSpace(strings.Join(text, "")) == "" {
		return content{}, errUnreadable
	}
	return content{text, tables, structure}, nil
}

// readPDF 用途 通过固定参数和标准流读取本机 PDF 文字层，拒绝无文字的页和异常输出。
// 参数 ctx 控制子进程生命周期，data 是只供标准输入读取的原件。
// 返回值 按版面行分段的文字，或未能安全完整提取的错误。
func readPDF(ctx context.Context, data []byte) (content, error) {
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return content{}, errUnreadable
	}
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := localwork.CommandContext(bounded, "pdftotext", "-layout", "-l", "201",
		"-enc", "UTF-8", "-eol", "unix", "-", "-")
	cmd.Env = []string{"LANG=C", "LC_ALL=C"}
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return content{}, errors.New("本机 PDF 文字提取工具不可用")
	}
	text, err := io.ReadAll(io.LimitReader(out, maxTextBytes+1))
	if err != nil || len(text) > maxTextBytes {
		cancel()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return content{}, ctx.Err()
	}
	if waitErr != nil || err != nil || len(text) > maxTextBytes || !utf8.Valid(text) {
		return content{}, errUnreadable
	}
	return pdfParagraphs(string(text))
}

// pdfParagraphs 用途 校验每一页均有可读文字，避免把扫描页当作已脱敏完成。
// 参数 text 为本机按物理分页提取的正文。
// 返回值 有界的段落或缺失、乱码、超限错误。
func pdfParagraphs(text string) (content, error) {
	if strings.Count(text, "\f") > 200 || strings.Count(text, "\n") > maxParagraphs {
		return content{}, errUnreadable
	}
	var doc content
	for page := range strings.SplitSeq(strings.TrimSuffix(text, "\f"), "\f") {
		if strings.IndexFunc(page, unicode.IsLetter) < 0 || strings.ContainsRune(page, utf8.RuneError) {
			return content{}, errors.New("PDF 包含无可读文字层或无法解码的页面")
		}
		doc.paragraphs = append(doc.paragraphs, strings.Split(strings.TrimSpace(page), "\n")...)
	}
	if len(doc.paragraphs) > maxParagraphs {
		return content{}, errUnreadable
	}
	return doc, nil
}

// boundedWordGrid 用途 在正式解析器按最大列宽展开逻辑表格之前限制内存放大量。
// 参数 source 和 size 为 DOCX 数据源及实际大小。
// 返回值 正文存在、大小可控且逻辑表格未超限时为真。
func boundedWordGrid(source io.ReaderAt, size int64) bool {
	archive, err := zip.NewReader(source, size)
	if err != nil || len(archive.File) > 2000 {
		return false
	}
	for _, file := range archive.File {
		if file.Name != "word/document.xml" {
			continue
		}
		if file.UncompressedSize64 > maxTextBytes {
			return false
		}
		part, err := file.Open()
		if err != nil {
			return false
		}
		defer part.Close()
		return gridFits(xml.NewDecoder(io.LimitReader(part, maxTextBytes+1)))
	}
	return false
}

// gridFits 用途 计算行数和最大逻辑列宽的保守上限，避免小型压缩包展开为超大网格。
// 参数 reader 为受限的正文流解析器。
// 返回值 最多 256 列且整体展开不超过 10 万格时为真。
func gridFits(reader *xml.Decoder) bool {
	rows, depth, width, widest := 0, 0, 0, 0
	for {
		token, err := reader.Token()
		if err != nil {
			return err == io.EOF
		}
		switch node := token.(type) {
		case xml.StartElement:
			switch node.Name.Local {
			case "tr":
				rows++
				depth++
			case "tc":
				width++
			case "gridSpan":
				for _, attr := range node.Attr {
					if attr.Name.Local == "val" {
						span, err := strconv.Atoi(attr.Value)
						if err != nil || span < 1 || span > 256 {
							return false
						}
						width += span - 1
					}
				}
			}
			widest = max(widest, width)
			if widest > 256 || rows*widest > 100000 {
				return false
			}
		case xml.EndElement:
			if node.Name.Local == "tr" {
				depth--
				if depth == 0 {
					width = 0
				}
			}
		}
	}
}
