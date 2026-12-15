package filingaudit

import (
	"regexp"
	"strings"
)

const reportDataResponsibilityField = "report_data_responsibility"

const supplementalDataDutyMessage = "跨材料补充核实：报告仅核实到单位级数据安全责任，" +
	"未在报告中核实具体部门分工，责任部门和负责人由各张表六补充证明。"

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

// filingDutyEvidence 用途 在语义包配对的同一对象中逐张验证表六 04、05，不能跨表凑齐。
// 参数 job 是当前对象的审核包，unit 是已经回查报告的单位级责任。
// 返回值 各表部门和负责人实填引文，存在未核对的报告分工、缺栏或不唯一时返回空。
func filingDutyEvidence(job semanticJob, unit value) []Evidence {
	if len(job.docs) != 2 || job.docs[0].Kind != form || job.docs[1].Kind != report ||
		job.docs[1].materialKey() != unit.source.materialKey() || job.owner == "" {
		return nil
	}
	filing, doc := job.docs[0], job.docs[1]
	if !supplementalPair(filing, doc) {
		return nil
	}
	for _, line := range job.docs[1].Lines {
		for _, clause := range strings.FieldsFunc(line.Text, func(r rune) bool { return strings.ContainsRune("，,；;。\n", r) }) {
			if !strings.Contains(unit.source.Quote, clause) && hasDataDuty(clause) {
				return nil
			}
		}
	}
	var refs []Evidence
	for _, table := range filingSubcheckTables(filing, 6) {
		facts, _ := filingDetailFactsFromRows(filing, table.rows)
		for _, key := range []string{filingDataDepartmentField, filingDataOfficerField} {
			if len(facts[key]) != 1 || !branchActualValue(facts[key][0].text) {
				return nil
			}
			fact := facts[key][0]
			ref := fact.source
			ref.Quote = evidenceQuote(fact.text)
			verified, ok := carriedValueAnchor(filing, ref)
			if !ok {
				return nil
			}
			refs = append(refs, verified)
		}
	}
	return refs
}
