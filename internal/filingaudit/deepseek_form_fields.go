package filingaudit

import (
	"slices"
	"strings"
)

var filingFormFieldChecks = map[string]struct{ rule, checked string }{
	"district_code":      {"system_and_unit", "备案表行政区划代码为四位数字。"},
	"filing_affiliation": {"system_and_unit", "备案表隶属关系恰好勾选一项。"},
	"filing_form_dates":  {"classification_date", "备案表定级时间与填表日期为同一天。"},
}

// verifyFilingFormFinding 用途 依据原件实填值复核模型对三个表内字段的结论。
// 参数 finding、citations、index 为该条模型发现、引文和本轮原件出处。
// 返回值 统一口径的已核对事实、缺陷或待核实事项。
func verifyFilingFormFinding(finding reviewFinding, citations []aiCitation,
	index map[string]preparedSource,
) reviewFinding {
	docs := citedReviewDocuments(citations, index, func(doc Document, location string) bool {
		return doc.Kind == form && slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
			return ref.AttachmentID == doc.AttachmentID && ref.FileName == doc.FileName && ref.Location == location
		})
	})
	var verified evaluation
	fields := collect(docs)[form]
	switch finding.Field {
	case "district_code":
		districtCodeCheck(&verified, fields["district_code"])
	case "filing_affiliation":
		affiliationCheck(&verified, fields["relation"])
	case "filing_form_dates":
		evaluateFilingFormDates(&verified, docs)
	}
	hasImage := formFieldImageCitation(docs, finding.Evidence)
	matches := formFieldCitationMatches(verified.Evidence, finding.Evidence) ||
		hasImage && len(verified.Evidence) != 0
	switch {
	case matches && len(verified.Failed) != 0:
		finding.Kind, finding.Text = findingDefect, strings.Join(verified.Failed, "；")+"。"
	case matches && len(verified.Manual) == 0:
		finding.Kind, finding.Text = findingChecked, filingFormFieldChecks[finding.Field].checked
	case hasImage && finding.Kind != findingCrossDefect:
		return finding
	default:
		finding.Kind = findingPending
		finding.Text = "当前备案表原件依据不足，需核实该字段。"
		if len(verified.Manual) != 0 {
			finding.Text = verified.Manual[0] + "。"
		}
		finding.Locators = distinctFindingEvidence(finding.Evidence, finding.Locators)
		finding.Evidence = nil
		return finding
	}
	finding.Source, finding.Evidence = "local_rules", verified.Evidence
	return finding
}

// citedReviewDocuments 用途 读取已授权引文所属的原件并按附件成员去重。
// 参数 citations、index 为本条引文及本轮出处，accept 判断引文是否关联目标字段。
// 返回值 对应的独立原件及本地解析正文。
func citedReviewDocuments(citations []aiCitation, index map[string]preparedSource,
	accept func(Document, string) bool,
) []Document {
	var docs []Document
	for _, citation := range citations {
		source, ok := index[citation.SourceID]
		if !ok {
			continue
		}
		doc := Document{AttachmentID: source.Ref.AttachmentID, FileName: source.Ref.FileName,
			Kind: source.Prompt.Category, Lines: source.OriginalText}
		if accept(doc, source.Ref.Location) && !slices.ContainsFunc(docs, func(existing Document) bool {
			return existing.AttachmentID == doc.AttachmentID && existing.FileName == doc.FileName
		}) {
			docs = append(docs, doc)
		}
	}
	return docs
}

// formFieldCitationMatches 用途 确认模型引文覆盖本地定位的目标字段证据。
// 参数 actual 和 cited 分别为本地确证的原文与已经逐字核验的模型引文。
// 返回值 同一原件的一条引文能对应到实际字段时为真。
func formFieldCitationMatches(actual, cited []Evidence) bool {
	for _, field := range actual {
		for _, ref := range cited {
			if sameFilingDocument(ref, field) && ref.Quote != "" &&
				(strings.Contains(field.Quote, ref.Quote) || strings.Contains(ref.Quote, field.Quote)) {
				return true
			}
		}
	}
	return false
}

// formFieldImageCitation 用途 检查模型是否引用了本份备案表的可用原件图像。
// 参数 docs 为已确认归属的备案表，refs 为通过引用核验的原件依据。
// 返回值 至少引用一张属于这些备案表的原件图像时为真。
func formFieldImageCitation(docs []Document, refs []Evidence) bool {
	for _, ref := range refs {
		if ref.Kind == "image" && slices.ContainsFunc(docs, func(doc Document) bool {
			return ref.AttachmentID == doc.AttachmentID && ref.FileName == doc.FileName
		}) {
			return true
		}
	}
	return false
}
