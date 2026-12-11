package filingaudit

import (
	"regexp"
	"strings"
)

const reportDataResponsibilityField = "report_data_responsibility"

var unitDataDuty = regexp.MustCompile(
	`^(?:并)?(?:承担|履行|负责)(?:(?:本|该)?(?:定级对象|系统)(?:的)?)?` +
		`(?:网络安全(?:和|及|与|、))?数据安全(?:保护|管理)?(?:责任|职责|义务)$`)

// reportDataUnitProof 用途 找到同一份报告中明确把数据保护责任交给定级责任单位的实填原句。
// 参数 job 为当前一个对象的材料和已送审报告原文。
// 返回值 单位级责任和可定位引用，缺少唯一证据时返回空值。
func reportDataUnitProof(job semanticJob) value {
	var doc Document
	for _, candidate := range job.docs {
		if candidate.Kind == report {
			if doc.AttachmentID != "" {
				return value{}
			}
			doc = candidate
		}
	}
	name, _ := uniqueSemanticCoreValue(doc, unitComparisonReadings(doc), unitComparisonNameKey)
	if name == "" {
		return value{}
	}
	for _, src := range job.sources {
		meta := src.Prompt.Metadata
		if src.Ref.materialKey() != doc.materialKey() || meta == nil || meta.DocType != report ||
			meta.ObjectID != job.owner || (meta.SectionCode != "R01" && meta.SectionCode != "R04" && meta.SectionCode != "R05") {
			continue
		}
		quote := explicitReportUnitDataDuty(src.Prompt.Text, name)
		ref := src.Ref
		ref.Quote = evidenceQuote(quote)
		if proof, ok := semanticOriginalAnchor(doc, ref); ok {
			return value{text: name, source: proof}
		}
	}
	return value{}
}

// explicitReportUnitDataDuty 用途 只把同句中的明确承担陈述归给已识别的定级责任单位。
// 参数 text、unit 为脱敏报告原文和已核定的单位名称。
// 返回值 保留原件标点的责任短句；泛泛提及数据安全、否定和历史陈述不成立。
func explicitReportUnitDataDuty(text, unit string) string {
	for _, sentence := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("。；;\n", r) }) {
		if nonActualProtectionText.MatchString(sentence) || historicalUnitClause.MatchString(strings.TrimSpace(sentence)) {
			continue
		}
		var preceding string
		for _, part := range strings.FieldsFunc(sentence, func(r rune) bool { return r == '，' || r == ',' }) {
			clause := strings.TrimSpace(part)
			body := strings.Join(strings.Fields(clause), "")
			if direct, ok := strings.CutPrefix(body, unit); ok && unitDataDuty.MatchString(direct) {
				return clause
			}
			if unitComparisonNameKey(declaredUnitName(preceding)) == unit && unitDataDuty.MatchString(body) {
				// 前一句明确指定责任单位，紧随其后的无主语分句才可回指该单位。
				offset := strings.Index(sentence, preceding)
				if offset >= 0 {
					if end := strings.Index(sentence[offset+len(preceding):], clause); end >= 0 {
						return sentence[offset : offset+len(preceding)+end+len(clause)]
					}
				}
			}
			preceding = clause
		}
	}
	return ""
}
