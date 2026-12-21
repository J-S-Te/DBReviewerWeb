package filingassistant

import (
	"bytes"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"grade-business/internal/cases"
	"grade-business/internal/wordtext"
)

type submissionCheck struct {
	TaskID        string          `json:"taskId"`
	HandoffID     string          `json:"handoffId,omitempty"`
	Revision      int64           `json:"revision"`
	ObjectIndex   int             `json:"objectIndex"`
	ExportCheckID string          `json:"exportCheckId"`
	ExportedAt    time.Time       `json:"exportedAt"`
	FilingID      string          `json:"filingId,omitempty"`
	Version       int64           `json:"version,omitempty"`
	Documents     []documentCheck `json:"documents"`
}

type documentCheck struct {
	Kind            string              `json:"kind"`
	AttachmentID    string              `json:"attachmentId,omitempty"`
	FileName        string              `json:"fileName"`
	Status          string              `json:"status"`
	Reason          string              `json:"reason,omitempty"`
	ExportDigest    string              `json:"exportDigest"`
	ActualDigest    string              `json:"actualDigest"`
	Fields          []paragraphEvidence `json:"fields,omitempty"`
	Differences     []paragraphEvidence `json:"differences,omitempty"`
	DifferenceCount int                 `json:"differenceCount"`
}

type fieldClue struct{ label, value string }
type paragraphEvidence struct {
	Label     string `json:"label,omitempty"`
	Paragraph int    `json:"paragraph"`
	Exported  string `json:"exported"`
	Actual    string `json:"actual"`
}

// checkSubmissionPair 用途 固定两类材料的比对顺序与版本，避免将整个归档摘要当作单件摘要。
// 参数 input 是本次选择，archive 为授权导出，form、report 为两件原文，clues 为字段定位线索。
// 返回值 仅属于本次材料和对象的双件核验结果。
func checkSubmissionPair(input submissionCheckRequest, archive storedExportArchive,
	form, report []byte, clues []fieldClue,
) submissionCheck {
	return submissionCheck{
		TaskID: archive.TaskID, HandoffID: input.handoffID,
		Revision: archive.Revision, ObjectIndex: archive.ObjectIndex,
		ExportCheckID: archive.CheckID, ExportedAt: archive.CreatedAt,
		FilingID: input.filingID, Version: input.version,
		Documents: []documentCheck{
			compareDocument("filing_form", input.pair.Form, form, report, clues),
			compareDocument("classification_report", input.pair.Report, report, form, clues),
		},
	}
}

// compareDocument 用途 仅字节相同才判为同一份文件，正文相同不推断图像、签章和版式一致。
// 参数 kind 指定材料类别，actual 为原件，exported、other 为本类和另一类导出，clues 为关键字段。
// 返回值 双摘要、比对范围与可复核的段落原文。
func compareDocument(kind string, actual cases.FilingSubmissionDocument,
	exported, other []byte, clues []fieldClue,
) documentCheck {
	result := documentCheck{Kind: kind, FileName: actual.FileName, AttachmentID: actual.ID, Status: "manual",
		ExportDigest: digestBytes(exported), ActualDigest: digestBytes(actual.Content)}
	if !strings.EqualFold(filepath.Ext(actual.FileName), ".docx") {
		result.Reason = "仅比对摘要，PDF、旧 DOC 或其他格式请对照原件。"
		return result
	}
	if bytes.Equal(actual.Content, other) && !bytes.Equal(actual.Content, exported) {
		result.Status = "wrong_kind"
		return result
	}
	before := documentParagraphs(exported)
	after := before
	if bytes.Equal(actual.Content, exported) {
		result.Status = "identical"
	} else {
		after = documentParagraphs(actual.Content)
	}
	if len(before) == 0 || len(after) == 0 {
		result.Reason = "正文为空、仅有图像或无法可靠读取，请人工核对。"
		return result
	}
	if len(before) != len(after) {
		result.Reason = "段落数量变化，无法可靠对齐，请人工核对原件。"
		return result
	}
	result.addEvidence(before, after, clues)
	if result.DifferenceCount > 0 {
		result.Status = "changed"
	} else if result.Status != "identical" {
		result.Reason = "可读段落文字相同，但文件字节已变化，请核对图片、表格和签章。"
	}
	return result
}

// documentParagraphs 用途 复用受限 Word 读取器，排除无正文的扫描和空白件。
// 参数 data 为 DOCX 文件字节。
// 返回值 包含空段的原始序列，读取失败或无有效文字时返回空。
func documentParagraphs(data []byte) []string {
	paragraphs, err := wordtext.DOCX(bytes.NewReader(data), int64(len(data)))
	if err == nil {
		for _, p := range paragraphs {
			if strings.TrimSpace(p) != "" {
				return paragraphs
			}
		}
	}
	return nil
}

// addEvidence 用途 只展示同序段落原文，不靠位置推断语义，限制返回的原文范围。
// 参数 before 和 after 为等长的导出、实际正文，clues 为源自任务与会话的定位值。
// 返回值 无，写入字段原文、差异总数及前五处差异。
func (result *documentCheck) addEvidence(before, after []string, clues []fieldClue) {
	for _, clue := range clues {
		if clue.value == "" {
			continue
		}
		for index, line := range before {
			if strings.Contains(line, clue.value) {
				result.Fields = append(result.Fields, submissionEvidence(clue, index, line, after[index]))
				break
			}
		}
	}
	for index, line := range before {
		if line == after[index] {
			continue
		}
		result.DifferenceCount++
		if len(result.Differences) < 5 {
			result.Differences = append(result.Differences, submissionEvidence(fieldClue{}, index, line, after[index]))
		}
	}
}

// submissionEvidence 用途 独立定位关键字段和首个差异，避免长段中远离改动的字段被截去。
// 参数 clue 为可选字段线索，index 为零基段号，before 与 after 是同序段落。
// 返回值 一基段号和两侧各不超过 120 字的摘录，截断处保留省略标记。
func submissionEvidence(clue fieldClue, index int, before, after string) paragraphEvidence {
	a, b := []rune(before), []rune(after)
	offset := 0
	if clue.value != "" {
		prefix, _, _ := strings.Cut(before, clue.value)
		offset = utf8.RuneCountInString(prefix)
	} else {
		for offset < len(a) && offset < len(b) && a[offset] == b[offset] {
			offset++
		}
	}
	excerpt := func(text []rune) string {
		start := max(0, min(offset, len(text))-40)
		end := min(len(text), start+120)
		value := string(text[start:end])
		if start > 0 {
			value = "…" + value
		}
		if end < len(text) {
			value += "…"
		}
		return value
	}
	return paragraphEvidence{Label: clue.label, Paragraph: index + 1, Exported: excerpt(a), Actual: excerpt(b)}
}
