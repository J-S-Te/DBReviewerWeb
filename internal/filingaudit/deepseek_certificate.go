package filingaudit

import (
	"slices"
	"strings"
)

// verifyCertificateFinding 用途 用原件已知的勾选和附图事实复核对应的 AI 结论。
// 参数 finding 为模型发现，index 为本轮允许引用的原件及结构事实。
// 返回值 校正后的发现及是否取得足够的原件依据。
func verifyCertificateFinding(finding reviewFinding, index map[string]preparedSource) (reviewFinding, bool) {
	var technology string
	switch finding.Field {
	case "cloud_certificate_presence", "cloud_certificate_content", "cloud_adoption":
		technology = "cloud"
	case "bigdata_certificate_presence", "bigdata_certificate_content", "bigdata_adoption":
		technology = "bigdata"
	default:
		return finding, false
	}
	var refs []Evidence
	var text string
	if strings.HasSuffix(finding.Field, "_adoption") {
		refs, _ = checkedTechnologyEvidence(index, technology, finding.Evidence)
	} else {
		refs = citedCertificateImages(index, technology, finding.Evidence)
		if strings.HasSuffix(finding.Field, "_content") {
			if len(refs) == 0 || verifiedCertificateContent(index, technology, finding.Evidence) {
				return finding, false
			}
			finding.Kind = findingPending
			finding.Text = refs[0].Quote + "请核对图片内容及平台归属。"
			finding.Locators = distinctFindingEvidence(refs, finding.Locators)
			finding.Evidence = nil
			return finding, true
		}
	}
	if len(refs) != 0 {
		text = refs[0].Quote
	}
	if text == "" {
		return finding, false
	}
	finding.Kind, finding.Text = findingChecked, text
	finding.Evidence, finding.Locators = refs, nil
	return finding, true
}

// citedCertificateImages 用途 选择属于当前核对备案表的已附图片证据。
// 参数 index 为审查可用出处，technology 为技术类别，cited 为已通过校验的模型引文。
// 返回值 唯一能对应本项的图片出处。
func citedCertificateImages(index map[string]preparedSource, technology string, cited []Evidence) []Evidence {
	var refs []Evidence
	for _, source := range index {
		if source.Ref.Kind == certificateImageKind+technology {
			refs = distinctFindingEvidence(refs, []Evidence{source.Ref})
		}
	}
	exact := slices.DeleteFunc(slices.Clone(refs), func(candidate Evidence) bool {
		return !slices.Contains(cited, candidate)
	})
	if len(exact) != 0 {
		return exact
	}
	if selected, ok := uniqueCertificateForm(index, cited); ok {
		refs = slices.DeleteFunc(refs, func(candidate Evidence) bool {
			return !sameFilingDocument(candidate, selected)
		})
		if len(refs) == 1 || sameCertificateSlot(index, refs) {
			slices.SortFunc(refs, func(a, b Evidence) int { return strings.Compare(a.Location, b.Location) })
			return refs
		}
	}
	return nil
}

// sameCertificateSlot 用途 确认多张图片均属于同一个实际证明栏。
// 参数 index 为本轮证据，refs 为已按同一备案表过滤的证明附图。
// 返回值 所有附图的可核对栏位相同且非空时为真。
func sameCertificateSlot(index map[string]preparedSource, refs []Evidence) bool {
	var slot string
	for _, source := range index {
		if !slices.Contains(refs, source.Ref) {
			continue
		}
		if source.CertificateSlot == "" || (slot != "" && slot != source.CertificateSlot) {
			return false
		}
		slot = source.CertificateSlot
	}
	return slot != ""
}

// uniqueCertificateForm 用途 限定原件结构复核只能采用已明确归属的备案表。
// 参数 index 为本轮可审证据，cited 为模型本条引文。
// 返回值 唯一被引用或本轮唯一的备案表标识，以及是否成立。
func uniqueCertificateForm(index map[string]preparedSource, cited []Evidence) (Evidence, bool) {
	var forms, referenced []Evidence
	for _, source := range index {
		if source.Prompt.Category != form || slices.ContainsFunc(forms, func(ref Evidence) bool {
			return sameFilingDocument(source.Ref, ref)
		}) {
			continue
		}
		forms = append(forms, source.Ref)
		if slices.ContainsFunc(cited, func(ref Evidence) bool { return sameFilingDocument(ref, source.Ref) }) {
			referenced = append(referenced, source.Ref)
		}
	}
	if len(referenced) == 1 {
		return referenced[0], true
	}
	if len(referenced) == 0 && len(forms) == 1 {
		return forms[0], true
	}
	return Evidence{}, false
}

// verifiedCertificateContent 用途 识别真正可核对内容的证明图片或独立证明原件。
// 参数 index、technology、refs 为本轮原件、核对技术类别和有效引文。
// 返回值 已引用对应图像或独立证明时为真。
func verifiedCertificateContent(index map[string]preparedSource, technology string, refs []Evidence) bool {
	for _, source := range index {
		standalone := source.Prompt.Category == proof &&
			standaloneCertificateTechnology(source.Ref.FileName+" "+source.Prompt.Text) == technology
		if !standalone && !(source.Prompt.Image && source.Prompt.CertificateTechnology == technology) {
			continue
		}
		if slices.ContainsFunc(refs, func(ref Evidence) bool {
			return sameFilingDocument(ref, source.Ref) && ref.Location == source.Ref.Location &&
				(!source.Prompt.Image || ref.Kind == "image")
		}) {
			return true
		}
	}
	return false
}

// standaloneCertificateTechnology 用途 识别独立证明明确标注的技术类别。
// 参数 text 为原件文件名及真实引文。
// 返回值 可唯一识别的技术类别。
func standaloneCertificateTechnology(text string) string {
	cloud := strings.Contains(text, "云平台") || strings.Contains(text, "云计算") || strings.Contains(text, "云服务")
	bigdata := strings.Contains(text, "大数据")
	switch {
	case cloud && !bigdata:
		return "cloud"
	case bigdata && !cloud:
		return "bigdata"
	default:
		return ""
	}
}

// reviewLegacyCertificateResult 用途 将可证的旧式缺件误报改为已附图，同时保留内容审核。
// 参数 result 为未提供结构化发现的模型结论，index 为本轮原件。
// 返回值 无。
func reviewLegacyCertificateResult(result *Result, index map[string]preparedSource) {
	if result.Status == "not_applicable" {
		cloudRefs, cloud := checkedTechnologyEvidence(index, "cloud", result.Evidence)
		bigdataRefs, bigdata := checkedTechnologyEvidence(index, "bigdata", result.Evidence)
		if cloud != "no" || bigdata != "no" {
			result.Status = "manual"
			result.Message = "请按表四实选的云计算及大数据场景确认备案证明的适用条件。"
			result.Evidence = mergeFindingEvidence(cloudRefs, bigdataRefs, result.Evidence)
		}
		return
	}
	if result.Status == "pass" {
		for _, technology := range []string{"cloud", "bigdata"} {
			refs := citedCertificateImages(index, technology, result.Evidence)
			if len(refs) != 0 && !verifiedCertificateContent(index, technology, result.Evidence) {
				result.Status = "manual"
				result.Message = refs[0].Quote + "请核对图片内容及平台归属。"
				result.Evidence = distinctFindingEvidence(refs, result.Evidence)
				return
			}
		}
	}
	if result.Status != "fail" && result.Status != "manual" {
		return
	}
	reconcileLegacyCertificateAbsence(result, index)
}

// reconcileLegacyCertificateAbsence 用途 按条更正可匹配到证明栏的旧式附件名称误报。
// 参数 result 为待复核的原有文字结论，index 为本轮原件。
// 返回值 无。
func reconcileLegacyCertificateAbsence(result *Result, index map[string]preparedSource) {
	var findings []reviewFinding
	corrected := false
	for _, raw := range strings.Split(reviewMessageBreaks.Replace(result.Message), "\n") {
		line := strings.TrimSpace(raw)
		finding, keep := legacyReviewFinding(line, *result)
		if !keep {
			continue
		}
		technology := legacyCertificateAbsenceTechnology(finding.Text)
		if technology != "" {
			refs := citedCertificateImages(index, technology, result.Evidence)
			if len(refs) != 0 {
				finding = reviewFinding{Kind: findingChecked, Text: refs[0].Quote, Evidence: refs}
				corrected = true
			}
		}
		if finding.Kind == findingScope && result.Status == "fail" && !strings.HasPrefix(line, "【") {
			finding.Kind = findingDefect
		}
		findings = append(findings, finding)
	}
	if corrected {
		result.Status = "manual"
		renderReviewFindings(result, findings)
	}
}

// legacyCertificateAbsenceTechnology 用途 识别仅因附件名空白而质疑证明是否提供的说明。
// 参数 text 为单条旧版审核说明。
// 返回值 可对应的技术类别，内容核对问题及歧义返回空值。
func legacyCertificateAbsenceTechnology(text string) string {
	if strings.Contains(text, "图片") || !strings.Contains(text, "备案证明") ||
		!slices.ContainsFunc([]string{"附件名称未填", "附件名未填", "附件名称留空", "没有附件", "未见附件"},
			func(phrase string) bool { return strings.Contains(text, phrase) }) {
		return ""
	}
	cloud := strings.Contains(text, "云平台") || strings.Contains(text, "云计算")
	bigdata := strings.Contains(text, "大数据平台")
	switch {
	case cloud && !bigdata:
		return "cloud"
	case bigdata && !cloud:
		return "bigdata"
	default:
		return ""
	}
}

// checkedTechnologyEvidence 用途 读取本次唯一备案表的明确技术勾选事实。
// 参数 index 为本轮出处，technology 为技术字段，cited 为模型本项引用。
// 返回值 可核对的选项原文和 yes 或 no；材料或选项不唯一时返回空值。
func checkedTechnologyEvidence(index map[string]preparedSource, technology string,
	cited []Evidence,
) ([]Evidence, string) {
	var doc Document
	for _, source := range index {
		if source.Prompt.Category != form || len(source.OriginalText) == 0 ||
			(len(cited) != 0 && !slices.ContainsFunc(cited, func(ref Evidence) bool {
				return sameFilingDocument(ref, source.Ref)
			})) {
			continue
		}
		if doc.Kind != "" && (doc.AttachmentID != source.Ref.AttachmentID || doc.FileName != source.Ref.FileName) {
			return nil, ""
		}
		doc = Document{AttachmentID: source.Ref.AttachmentID, FileName: source.Ref.FileName,
			Kind: form, Lines: source.OriginalText}
	}
	choices, refs := valuesFor(collect([]Document{doc})[form][technology], technologyChoice)
	if len(choices) != 1 || len(refs) == 0 {
		return nil, ""
	}
	return refs, choices[0]
}
