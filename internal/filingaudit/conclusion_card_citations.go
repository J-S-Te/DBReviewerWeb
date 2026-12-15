package filingaudit

import (
	"slices"
	"strings"
)

const maxConclusionCardCitations = 4

// AuditConclusionCitationPreview 保存最终卡片可直接查阅的代表性原件出处。
type AuditConclusionCitationPreview struct {
	Evidence        []Evidence            `json:"evidence,omitempty"`
	ReviewLocations []IssueReviewLocation `json:"reviewLocations,omitempty"`
}

type conclusionCardCitation struct {
	ref      Evidence
	index    int
	review   bool
	position bool
}

// buildConclusionCitationPreview 用途 为超过四个可查阅出处的卡片选择代表性入口。
// 参数 item 为保留完整证据的发布结论，source 为原件与物理表六的索引。
// 返回值 共用最多四个入口的预览，原件出处已足够简洁时为空。
func buildConclusionCitationPreview(item AuditConclusion, source conclusionSourceIndex) *AuditConclusionCitationPreview {
	if len(item.Evidence)+len(item.ReviewLocations) <= maxConclusionCardCitations {
		return nil
	}
	var candidates []conclusionCardCitation
	for i, ref := range item.Evidence {
		hasPosition := hasPlaceholderSourceLocation(ref) ||
			ref.WordAnchor.TableIndex > 0 && ref.WordAnchor.RawRow > 0 && ref.WordAnchor.RawCol > 0
		if ref.AttachmentID == "" || !hasPosition && !ref.HasDirectQuote() {
			continue
		}
		candidates = append(candidates, conclusionCardCitation{ref, i, false, hasPosition})
	}
	for i, ref := range item.ReviewLocations {
		if ref.AttachmentID == "" {
			continue
		}
		candidates = append(candidates, conclusionCardCitation{ref.Evidence, i, true,
			hasPlaceholderSourceLocation(ref.Evidence)})
	}
	if item.CheckKey == "filing_table_6_count" {
		// 张数依据优先展示表六标题和表一计数栏，完整底稿仍保留每张实填格。
		return tableSixCountCitationPreview(item, candidates)
	}
	keepEvidence := make([]bool, len(item.Evidence))
	keepReviews := make([]bool, len(item.ReviewLocations))
	var selected []conclusionCardCitation
	for len(candidates) > 0 && len(selected) < maxConclusionCardCitations {
		best, bestRank := 0, -1
		for i, candidate := range candidates {
			rank := candidate.rank(selected, source)
			// 同一物理值格的多选可能在不同段落，不能按逻辑格去掉第二个实填值。
			if !candidate.review && slices.ContainsFunc(item.preferredEvidence, func(ref Evidence) bool {
				return ref.materialKey() == candidate.ref.materialKey() && ref.Location == candidate.ref.Location && ref.Quote == candidate.ref.Quote
			}) {
				rank += 128
			}
			if rank > bestRank {
				best, bestRank = i, rank
			}
		}
		citation := candidates[best]
		selected = append(selected, citation)
		candidates = slices.Delete(candidates, best, best+1)
		if citation.review {
			keepReviews[citation.index] = true
		} else {
			keepEvidence[citation.index] = true
		}
	}
	return &AuditConclusionCitationPreview{
		Evidence:        keepConclusionCitations(item.Evidence, keepEvidence),
		ReviewLocations: keepConclusionCitations(item.ReviewLocations, keepReviews),
	}
}

// rank 用途 优先选双边依据和每张表六的代表位置，再补充不同原件或图片与正文。
// 参数 selected 为已选入口，source 为实际物理表六索引。
// 返回值 按覆盖来源及引用精度计算的候选优先级。
func (candidate conclusionCardCitation) rank(selected []conclusionCardCitation, source conclusionSourceIndex) int {
	ref := candidate.ref
	sheet := source.dataSheetAt(ref)
	freshRole := ref.AnchorRole != ""
	freshSheet := sheet.number > 0
	freshMaterial := true
	for _, prior := range selected {
		if candidate.position && prior.position && sameConclusionEvidencePosition(ref, prior.ref) {
			return 0
		}
		freshRole = freshRole && ref.AnchorRole != prior.ref.AnchorRole
		freshSheet = freshSheet && sheet != source.dataSheetAt(prior.ref)
		freshMaterial = freshMaterial && (ref.materialKey() != prior.ref.materialKey() ||
			conclusionCitationVisual(ref) != conclusionCitationVisual(prior.ref))
	}
	score := 1
	if !candidate.review {
		score += 2
	}
	if candidate.position {
		score += 4
	}
	if ref.VerificationStatus == evidenceVerified || ref.HasDirectQuote() {
		score += 8
	}
	if freshMaterial {
		score += 16
	}
	if freshSheet {
		score += 32
	}
	if freshRole {
		score += 64
	}
	return score
}

// conclusionCitationVisual 用途 识别同份原件中的图像一侧以兼顾图文证据。
// 参数 ref 为最终卡片的候选证据。
// 返回值 指向原图或图像区域时为真。
func conclusionCitationVisual(ref Evidence) bool {
	return ref.VisualRegionID != "" || ref.Kind == "image" || ref.Kind == "image_location"
}

// keepConclusionCitations 用途 原样保留已选择的条目及原有阅读顺序。
// 参数 refs 为同类原件出处，keep 为下标对应的选择标识。
// 返回值 只含已保留条目的结果。
func keepConclusionCitations[T any](refs []T, keep []bool) []T {
	var result []T
	for i, ref := range refs {
		if keep[i] {
			result = append(result, ref)
		}
	}
	return result
}

// tableSixCountCitationPreview 用途 让表六张数卡优先展示计数依据，避免把逐张明细折叠进卡片。
// 参数 item、candidates 为带完整原件的发布卡和可定位的候选。
// 返回值 优先选中表六题签和表一数量字段的卡片预览。
func tableSixCountCitationPreview(item AuditConclusion, candidates []conclusionCardCitation) *AuditConclusionCitationPreview {
	preview := &AuditConclusionCitationPreview{}
	var caption, count, location *conclusionCardCitation
	for i := range candidates {
		candidate := &candidates[i]
		ref := candidate.ref
		word := comparable(ref.Quote + ref.PreviewText)
		switch {
		case caption == nil && (filingTableNumber(word) == 6 || strings.HasPrefix(word, "表六")):
			caption = candidate
		case count == nil && containsOne(word, []string{"本次备案定级对象数量", "本次备案定级对象数", "定级对象总数"}):
			count = candidate
		}
		if location == nil && candidate.position {
			location = candidate
		}
	}
	if caption == nil && count == nil {
		caption = location
	}
	for _, candidate := range []*conclusionCardCitation{count, caption} {
		if candidate == nil {
			continue
		}
		if candidate.review {
			preview.ReviewLocations = append(preview.ReviewLocations, item.ReviewLocations[candidate.index])
		} else {
			preview.Evidence = append(preview.Evidence, candidate.ref)
		}
	}
	return preview
}
