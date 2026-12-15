package cases

import (
	"context"
	"strconv"
	"strings"

	"grade-business/internal/filingcontract"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/wordtext"
)

// issueReviewWordLines 用途 从同一备案的原附件按需恢复历史批次 Word 段落。
// 参数 ctx、id、doc、issues 为审阅会话、备案标识、批次原件及同批已留存的定位。
// 返回值 匹配当前快照的原段，文件或归属不可核实时为空。
func (s *Service) issueReviewWordLines(ctx context.Context, id string, doc filingcontract.Document,
	issues []filingcontract.Issue,
) []filingcontract.Line {
	item, err := s.readAttachment(ctx, filing, id, doc.AttachmentID, "")
	if err != nil {
		return nil
	}
	isPackage := item.Kind == "filing_package"
	member, found := strings.CutPrefix(doc.FileName, item.FileName+" / ")
	if isPackage && !found || !isPackage && doc.FileName != item.FileName {
		return nil
	}
	file, err := openAttachment(s.attachmentDir, item.fileKey)
	if err != nil {
		return nil
	}
	defer file.Close()
	input, err := filingLayoutInput(file, item.Attachment, isPackage, member)
	if err != nil {
		return nil
	}
	source, size, cleanup, _, err := openFilingWord(s.filingWordContext(ctx), input.name, input, input.size, false)
	if err != nil {
		return nil
	}
	defer cleanup()
	paragraphs, _, _, structure, err := wordtext.DOCXWithTablesAndPictures(source, size)
	if err != nil {
		return nil
	}
	var positions map[int]bool
	if item.Kind == filingpolicy.DirectDocumentKind {
		positions = issueReviewPositions(doc, issues)
	}
	lines := make([]filingcontract.Line, 0, len(paragraphs))
	for i, text := range paragraphs {
		if positions != nil && !positions[i+1] {
			continue
		}
		cell := structure[i].CellPosition
		lines = append(lines, filingcontract.NavigationLine(text, filingcontract.WordEvidenceAnchor{
			Paragraph: i + 1, TableIndex: cell.Table, RawRow: cell.Row, RawCol: cell.Column}))
	}
	return lines
}

// issueReviewPositions 用途 从本批已存的原件锚点限制合订件复核范围，避免跨段误定位。
// 参数 doc 为已识别的合订件逻辑材料，issues 为同批审核意见。
// 返回值 与文件和逻辑范围都一致的物理段号，无法确认时只保留文件入口。
func issueReviewPositions(doc filingcontract.Document, issues []filingcontract.Issue) map[int]bool {
	positions := make(map[int]bool)
	accept := func(ref filingcontract.Evidence) {
		if ref.AttachmentID != doc.AttachmentID || ref.FileName != doc.FileName || ref.ScopeID != doc.ScopeID {
			return
		}
		paragraph := ref.WordAnchor.Paragraph
		if paragraph == 0 && strings.HasPrefix(ref.Location, "第 ") && strings.HasSuffix(ref.Location, " 段") {
			value, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(ref.Location, "第 "), " 段"))
			if err != nil {
				return
			}
			paragraph = value
		}
		if paragraph > 0 {
			positions[paragraph] = true
		}
	}
	for _, issue := range issues {
		if issue.Source == "human" {
			continue
		}
		for _, ref := range issue.Evidence {
			accept(ref)
		}
		for _, ref := range issue.ReviewLocations {
			accept(ref.Evidence)
		}
	}
	return positions
}

// issueReviewDocuments 用途 恢复历史批次能够确认的文件级导航。
// 参数 materials、reviews 分别为该批次保存的附件快照及逐件识别结果。
// 返回值 属于同批次的已确认主材料，不携带未经核验的段落信息。
func issueReviewDocuments(materials []filingpolicy.Material, reviews []filingcontract.MaterialReview) []filingcontract.Document {
	var docs []filingcontract.Document
	for _, item := range materials {
		if item.Kind == materialKindForm || item.Kind == materialKindReport {
			docs = append(docs, filingcontract.Document{AttachmentID: item.ID, FileName: item.FileName, Kind: item.Kind})
			continue
		}
		for _, review := range reviews {
			if review.AttachmentID != item.ID {
				continue
			}
			kind := review.ScopeID
			if item.Kind == "filing_package" && strings.HasPrefix(review.FileName, item.FileName+" / ") {
				kind = materialTitleKind(review.FileName)
			} else if review.FileName != item.FileName {
				continue
			}
			if kind == materialKindForm || kind == materialKindReport {
				docs = append(docs, filingcontract.Document{AttachmentID: item.ID, FileName: review.FileName,
					Kind: kind, ScopeID: review.ScopeID})
			}
		}
	}
	return docs
}
