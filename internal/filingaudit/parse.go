package filingaudit

import (
	"context"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"grade-business/internal/wordtext"
)

// PDFText 从有界的本地 PDF 输入中读取文字层并保留物理分页。
type PDFText func(context.Context, io.ReadSeeker) ([]string, error)

// Parse 根据保存附件的格式读取可用于规则比对的原文。
// 参数 ctx、name、source、size 和 pdf 分别为执行上下文、文件名、内容、大小和文字层解析器。
// 返回值 带实际位置的文档文字，或类型、边界及解析错误。
func Parse(ctx context.Context, name string, source io.ReaderAt, size int64, pdf PDFText) ([]Line, error) {
	switch strings.ToLower(path.Ext(name)) {
	case ".doc":
		text, err := wordtext.DOC(source, size)
		return wordLines(text), err
	case ".docx":
		paragraphs, err := wordtext.DOCXParagraphs(source, size)
		return structuredWordLines(paragraphs), err
	case ".pdf":
		if pdf == nil || size < 1 || size > 20<<20 {
			return nil, wordtext.ErrInvalid
		}
		pages, err := pdf(ctx, io.NewSectionReader(source, 0, size))
		return pdfLines(pages), err
	case ".xlsx":
		return workbookLines(source, size)
	default:
		return nil, wordtext.ErrInvalid
	}
}

// structuredWordLines 用途 将 Word 段落、标题及表格视觉属性转成可审查的证据。
// 参数 paragraphs 为保留原件结构的 Word 解析结果。
// 返回值 带原件段落及表格坐标的证据。
func structuredWordLines(paragraphs []wordtext.Paragraph) []Line {
	var sections [9]string
	lines := make([]Line, 0, len(paragraphs))
	for i, paragraph := range paragraphs {
		if level := paragraph.HeadingLevel; level > 0 && level <= len(sections) {
			clear(sections[level-1:])
			title := []rune(maskPersonalData(paragraph.Text))
			sections[level-1] = string(title[:min(len(title), 80)])
		}
		location := fmt.Sprintf("第 %d 段", i+1)
		if cell := paragraph.Cell; cell.Column != 0 {
			location = fmt.Sprintf("表 %d · 行 %d · 列 %d · %s", cell.Table, cell.Row, cell.Column, location)
		}
		var path []string
		for _, chapter := range sections {
			if chapter != "" {
				path = append(path, chapter)
			}
		}
		if len(path) != 0 {
			location = strings.Join(path, " / ") + " · " + location
		}
		lines = append(lines, Line{Location: location, Text: paragraphEvidence(paragraph)})
	}
	return lines
}

// paragraphEvidence 用途 保留单元格显示属性和原始符号码，供模型或人工核对。
// 参数 paragraph 为原文段落及其单元格结构。
// 返回值 文本和可还原的结构属性说明。
func paragraphEvidence(paragraph wordtext.Paragraph) string {
	parts := []string{paragraph.Text}
	for _, symbol := range paragraph.Symbols {
		parts = append(parts, fmt.Sprintf("〔Word 符号 字体=%q 编码=%q〕", symbol.Font, symbol.Code))
	}
	cell := paragraph.Cell
	if cell.ColumnSpan > 1 || cell.VerticalMerge != "" {
		parts = append(parts, fmt.Sprintf("〔合并单元格 横跨=%d 纵向=%q〕", cell.ColumnSpan, cell.VerticalMerge))
	}
	if cell.Fill != "" || cell.Pattern != "" {
		parts = append(parts, fmt.Sprintf("〔单元格底纹 填充=%q 样式=%q〕", cell.Fill, cell.Pattern))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

// wordLines 将 Word 正文及表格段落保留为从一开始的定位。
// 参数 text 为解析得到的全部段落。
// 返回值 带段落序号的文字。
func wordLines(text []string) []Line {
	lines := make([]Line, 0, len(text))
	for i, paragraph := range text {
		lines = append(lines, Line{"第 " + strconv.Itoa(i+1) + " 段", paragraph})
	}
	return lines
}

// pdfLines 将 PDF 的物理页拆为原文行。
// 参数 pages 为正序物理页中的文字层。
// 返回值 带准确页码的原文片段。
func pdfLines(pages []string) []Line {
	var lines []Line
	for i, page := range pages {
		location := "第 " + strconv.Itoa(i+1) + " 页"
		if strings.TrimSpace(page) == "" {
			lines = append(lines, Line{Location: location})
			continue
		}
		for raw := range strings.SplitSeq(page, "\n") {
			if line := strings.TrimSpace(raw); line != "" {
				lines = append(lines, Line{location, line})
			}
		}
	}
	return lines
}
