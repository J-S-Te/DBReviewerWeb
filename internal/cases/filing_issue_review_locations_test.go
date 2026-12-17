package cases

import (
	"testing"

	"grade-business/internal/filingcontract"
)

// TestCombinedReviewParagraphsUseOnlyRecordedScope 用途 防止人工复核合订件时将他处同名段落当作原范围的证据。
// 参数 t 为已有原件锚点和合订件范围的测试上下文。
// 返回值 无。
func TestCombinedReviewParagraphsUseOnlyRecordedScope(t *testing.T) {
	doc := filingcontract.Document{AttachmentID: "same", FileName: "合订件.docx", ScopeID: materialKindReport}
	issues := []filingcontract.Issue{{Evidence: []filingcontract.Evidence{
		{AttachmentID: "same", FileName: "合订件.docx", ScopeID: materialKindReport, Location: "第 7 段"},
		{AttachmentID: "same", FileName: "合订件.docx", ScopeID: materialKindForm, Location: "第 2 段"},
		{AttachmentID: "other", FileName: "合订件.docx", ScopeID: materialKindReport, Location: "第 1 段"},
		{AttachmentID: "same", FileName: "合订件.docx", ScopeID: materialKindReport, WordAnchor: filingcontract.WordEvidenceAnchor{Paragraph: 9}},
	}, ReviewLocations: []filingcontract.IssueReviewLocation{{Evidence: filingcontract.Evidence{
		AttachmentID: "same", FileName: "合订件.docx", ScopeID: materialKindReport, Location: "第 8 段",
	}}}}, {Source: "human", Evidence: []filingcontract.Evidence{
		{AttachmentID: "same", FileName: "合订件.docx", ScopeID: materialKindReport, Location: "第 10 段"},
	}}}
	positions := issueReviewPositions(doc, issues)
	if !positions[7] || !positions[8] || !positions[9] || positions[1] || positions[2] || positions[10] {
		t.Fatalf("历史锚点跨材料或跨范围，实际 %v", positions)
	}
}
