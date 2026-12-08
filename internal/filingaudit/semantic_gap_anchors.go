package filingaudit

import (
	"cmp"
	"slices"
	"strings"
)

const locatedSealMessage = "已定位落款单位及（盖章）字样，需人工查验原件印章图像"

// bindSemanticGapAnchor 用途 将待核事项定位到所属材料的已读原文。
// 参数 coverage、doc、job、spec、gap 为覆盖记录、目标原件、已投喂范围、检查职责和缺口。
// 返回值 无。签章文字只提供原件导航，仍须查看印章图像。
func bindSemanticGapAnchor(coverage *Coverage, doc Document, job semanticJob,
	spec checkpointRegistration, gap *CoverageGap,
) {
	if ref, title := semanticSealTextAnchor(doc, spec.CheckpointID); ref.Location != "" {
		gap.Location, gap.Reason = ref.Location, locatedSealMessage
		coverage.Subchecks = append(coverage.Subchecks, AuditSubcheck{
			RuleID: spec.RuleID, Key: spec.CheckpointID, ScopeKey: gap.SubcheckScopeKey,
			Title: title, Status: "insufficient_evidence", Message: locatedSealMessage,
			Evidence: []Evidence{ref}, target: ref,
		})
		return
	}
	location := ""
	for _, source := range job.sources {
		ref := source.Ref
		if ref.materialKey() != doc.materialKey() || !hasPhysicalReviewLocation(ref) ||
			!semanticTargetSource(spec, source, job.sources) {
			continue
		}
		if source.Prompt.Metadata.SubsectionCode == spec.ReportCheck {
			location = ref.Location
			break
		}
		location = cmp.Or(location, ref.Location)
	}
	gap.Location = cmp.Or(location, gap.Location)
}

// semanticSealTextAnchor 用途 查找封面或末尾落款处唯一的具名盖章文字。
// 参数 doc、checkpoint 为同一对象的备案表或定级报告及要求的用章位置。
// 返回值 可核对的文字锚点与子项名称；无法唯一识别时保留原待核。
func semanticSealTextAnchor(doc Document, checkpoint string) (Evidence, string) {
	var section, title string
	switch {
	case doc.Kind == form && checkpoint == "filing_cover_seal":
		section, title = "COVER", "备案表封面用章"
	case doc.Kind == report && checkpoint == "report_seal":
		section, title = "R14", "定级报告签章"
	default:
		return Evidence{}, ""
	}
	var match Evidence
	for i, code := range semanticSectionCodes(doc) {
		line := doc.Lines[i]
		if code != section || !hasNamedSealText(line.Text) {
			continue
		}
		ref := anchoredFilingLine(doc, line)
		if !hasPhysicalReviewLocation(ref) {
			continue
		}
		if match.Location != "" {
			return Evidence{}, ""
		}
		match = ref
	}
	return match, title
}

// hasNamedSealText 用途 识别实际署名后附带的印章题签。
// 参数 text 为同一原件段落的文字。
// 返回值 存在非空署名和常见括号印章标记时为真。
func hasNamedSealText(text string) bool {
	text = strings.TrimSpace(text)
	return slices.ContainsFunc([]string{"（盖章）", "(盖章)", "（签章）", "(签章)"}, func(suffix string) bool {
		name, found := strings.CutSuffix(text, suffix)
		name = strings.TrimSpace(name)
		if _, value, labeled := strings.Cut(name, "："); labeled {
			name = value
		} else if _, value, labeled := strings.Cut(name, ":"); labeled {
			name = value
		}
		return found && len([]rune(strings.TrimSpace(name))) >= 2 &&
			!strings.Contains(name, "示例") && !strings.Contains(name, "说明")
	})
}

// hasPhysicalReviewLocation 用途 判断出处是否具备原件可打开的位置。
// 参数 ref 为实际原件引用或历史记录中的导航信息。
// 返回值 具有 Word 段格、PDF 页，或等效真实段页号时为真。
func hasPhysicalReviewLocation(ref Evidence) bool {
	location, _, _ := strings.Cut(ref.Location, " · ")
	return ref.WordAnchor.Paragraph > 0 || ref.PDFAnchor.Page > 0 ||
		originalWordParagraph.MatchString(location) || issuePageLocation.MatchString(ref.Location)
}
