package cases

import (
	"strings"

	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
)

// issueReviewDocuments 用途 恢复历史批次能够确认的文件级导航。
// 参数 materials、reviews 分别为该批次保存的附件快照及逐件识别结果。
// 返回值 属于同批次的已确认主材料，不携带未经核验的段落信息。
func issueReviewDocuments(materials []filingpolicy.Material, reviews []filingaudit.MaterialReview) []filingaudit.Document {
	var docs []filingaudit.Document
	for _, item := range materials {
		if item.Kind == directAuditForm || item.Kind == directAuditReport {
			docs = append(docs, filingaudit.Document{AttachmentID: item.ID, FileName: item.FileName, Kind: item.Kind})
			continue
		}
		for _, review := range reviews {
			if review.AttachmentID != item.ID {
				continue
			}
			kind := review.ScopeID
			if item.Kind == "filing_package" && strings.HasPrefix(review.FileName, item.FileName+" / ") {
				kind = auditMaterialKind("", review.FileName)
			} else if review.FileName != item.FileName {
				continue
			}
			if kind == directAuditForm || kind == directAuditReport {
				docs = append(docs, filingaudit.Document{AttachmentID: item.ID, FileName: review.FileName,
					Kind: kind, ScopeID: review.ScopeID})
			}
		}
	}
	return docs
}
