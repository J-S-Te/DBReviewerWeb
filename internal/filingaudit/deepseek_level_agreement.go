package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var reportedFinalLevelField = regexp.MustCompile(
	`^(?:最终(?:安全保护)?等级|定级对象安全保护等级)\s*[:：]\s*(第?\s*[一二三四五1-5]\s*级)$`,
)
var standaloneLevelExample = regexp.MustCompile(`^(?:填写示例|填表示例|示例|样例|例如)\s*[:：]?$`)
var reportedAgreementValue = regexp.MustCompile(
	`(?:均(?:填报|填写|填)(?:为)?|均为|均是|同为)\s*[“"]?(第?\s*[一二三四五1-5]\s*级)`,
)
var reportedAgreementPair = regexp.MustCompile(
	`最终(?:安全保护)?等级\s*[:：]?\s*[“"]?(第?\s*[一二三四五1-5]\s*级)[”"]?[^。；;]*?` +
		`最终(?:安全保护)?等级\s*[:：]?\s*[“"]?(第?\s*[一二三四五1-5]\s*级)[”"]?\s*(?:一致|相同)`,
)
var pendingReportedLevelOnly = regexp.MustCompile(
	`^(?:备案表(?:所填|填报的)?最终(?:安全保护)?等级(?:待与|需与)(?:定级)?报告` +
		`(?:所填)?(?:最终(?:安全保护)?等级)?(?:比对|核对)|` +
		`(?:定级)?报告(?:的)?最终(?:安全保护)?等级(?:缺失|未提供具体值|未见具体值)，` +
		`无法与备案表(?:所填)?最终(?:安全保护)?等级(?:比对|核对))$`,
)
var pendingReportedLevelExcerpt = regexp.MustCompile(
	`^(.+?) 第[0-9]+段已载“最终(?:安全保护)?等级[:：]\s*(第?\s*[一二三四五1-5]\s*级)”[；;]\s*` +
		`(.+?) 结论表在本轮摘录仅见等级值但未提供具体值，无法与备案表最终(?:安全保护)?等级` +
		`(?:及(业务信息(?:安全保护)?等级(?:、系统服务(?:安全保护)?等级)?|系统服务(?:安全保护)?等级))?` +
		`逐项核对$`,
)

// addReportedLevelAgreement 用途 补充双方所填最终等级的一致事实并结清已完成的比较。
// 参数 result 为保护等级汇总结论，files 为已进入本次审核的原件。
// 返回值 无。
func addReportedLevelAgreement(result *Result, files []reviewedDocument) {
	level, formRef, reportRef := reportedLevelComparison(files)
	verifyBilateralLevelFindings(result, files)
	if level == "" {
		withholdUnsupportedReportedAgreement(result)
		return
	}
	comparison := comparedFactPrefix + "备案表与报告所填最终等级均为" + gradeLabel(level) + "。"
	lines := strings.Split(result.Message, "\n")
	for i, line := range lines {
		if isReportedAgreement(line) && (reportedAgreementValue.MatchString(line) || reportedAgreementPair.MatchString(line)) &&
			!describesReportedAgreement(line, level) {
			lines[i] = comparison
			continue
		}
		lines[i] = closeReportedLevelPending(line, level, formRef, reportRef)
	}
	if slices.ContainsFunc(lines, func(line string) bool {
		return line != comparison && describesReportedAgreement(line, level)
	}) {
		lines = slices.DeleteFunc(lines, func(line string) bool { return line == comparison })
	} else {
		lines = append([]string{comparison}, lines...)
	}
	result.Message = mergeFindingMessages(lines, nil)
	result.Evidence = mergeFindingEvidence([]Evidence{formRef, reportRef}, result.Evidence)
}

// withholdUnsupportedReportedAgreement 用途 防止模型在对象或实际等级未能配对时直接给出一致结论。
// 参数 result 为已经核验引文可定位的模型汇总项。
// 返回值 无。原模型引用可供人工定位。
func withholdUnsupportedReportedAgreement(result *Result) {
	const pending = "请按同一定级对象核对备案表和报告的实填最终等级。"
	if len(result.findings) != 0 {
		var changed bool
		findings := slices.Clone(result.findings)
		for i, f := range findings {
			if f.Kind != findingChecked || (f.Field != finalLevelField && !isReportedAgreement(f.line())) {
				continue
			}
			changed = true
			findings[i].Kind, findings[i].Text = findingPending, pending
			findings[i].Locators = distinctFindingEvidence(f.Locators, f.Evidence)
			findings[i].Evidence = nil
		}
		if changed {
			renderReviewFindings(result, mergeReviewFindings(nil, findings))
		}
		return
	}
	lines := strings.Split(reviewMessageBreaks.Replace(result.Message), "\n")
	var changed bool
	for i, line := range lines {
		if isReportedAgreement(line) || ((result.Status == "pass" || result.Status == "not_applicable") &&
			mentionsBilateralLevel(line) && (strings.Contains(line, "均") || strings.Contains(line, "一致"))) {
			lines[i], changed = reportUnresolvedPrefix+pending, true
		}
	}
	if changed {
		result.Message = mergeFindingMessages(lines, nil)
		if result.Status != "fail" {
			result.Status = "manual"
			result.locators = distinctFindingEvidence(result.locators, result.Evidence)
		}
	}
}

// isReportedAgreement 用途 识别模型声明的备案表和报告最终等级核对结论。
// 参数 line 为带结论标签的审核说明。
// 返回值 涉及双方最终填报等级的已核对声明时为真。
func isReportedAgreement(line string) bool {
	return strings.HasPrefix(line, comparedFactPrefix) && mentionsBilateralLevel(line)
}

// mentionsBilateralLevel 用途 识别关于备案表与定级报告最终填报值的表述。
// 参数 line 为模型说明。
// 返回值 同时涉及两份材料及最终填报等级时为真。
func mentionsBilateralLevel(line string) bool {
	return strings.Contains(line, "备案表") && strings.Contains(line, "报告") &&
		(strings.Contains(line, "最终等级") || strings.Contains(line, "最终安全保护等级") ||
			strings.Contains(line, "填报等级"))
}

// reportedLevelComparison 用途 确认单份备案表与单份报告明确填报的最终等级一致。
// 参数 files 为已进入本次审核的原件。
// 返回值 归一化等级及备案表、报告的出处，无法确认一致时均为空值。
func reportedLevelComparison(files []reviewedDocument) (string, Evidence, Evidence) {
	formLevel, reportLevel, formRef, reportRef := matchedReportedLevels(files)
	if formLevel == "" || formLevel != reportLevel {
		return "", Evidence{}, Evidence{}
	}
	return formLevel, formRef, reportRef
}

// matchedReportedLevels 用途 读取唯一本次候选对象在备案表和报告中的最终等级。
// 参数 files 为本轮已审核原件。
// 返回值 两份材料的实填等级及引文，有对象冲突或多个候选时均为空。
func matchedReportedLevels(files []reviewedDocument) (string, string, Evidence, Evidence) {
	var formDoc, reportDoc *Document
	for i := range files {
		doc := &files[i].doc
		switch doc.Kind {
		case form:
			if formDoc != nil {
				return "", "", Evidence{}, Evidence{}
			}
			formDoc = doc
		case report:
			if reportDoc != nil {
				return "", "", Evidence{}, Evidence{}
			}
			reportDoc = doc
		}
	}
	if formDoc == nil || reportDoc == nil || !compatibleReportedLevelObjects(*formDoc, *reportDoc) {
		return "", "", Evidence{}, Evidence{}
	}
	formLevel, formRef := reportedFinalLevel(*formDoc)
	reportLevel, reportRef := reportedFinalLevel(*reportDoc)
	return formLevel, reportLevel, formRef, reportRef
}

// verifyBilateralLevelFindings 用途 校正模型关于双方最终等级的一致或差异结论。
// 参数 result 为模型核验后的结果，files 为本轮全部实际原件。
// 返回值 无。缺少同一对象的可比证据时交回人工核实。
func verifyBilateralLevelFindings(result *Result, files []reviewedDocument) {
	if len(result.findings) == 0 {
		return
	}
	left, right, formRef, reportRef := matchedReportedLevels(files)
	findings := slices.Clone(result.findings)
	changed := false
	for i, f := range findings {
		if (f.Field != finalLevelField && !mentionsBilateralLevel(f.Text)) ||
			(f.Kind != findingCrossDefect && f.Kind != findingChecked) {
			continue
		}
		if f.Kind == findingChecked && left != "" && left == right && !describesReportedAgreement(f.line(), left) {
			findings[i].Text = "备案表与报告所填最终等级均为" + gradeLabel(left) + "。"
			findings[i].Evidence = []Evidence{formRef, reportRef}
			changed = true
		}
		if f.Kind == findingCrossDefect && (left == "" || right == "" || left == right) {
			findings[i].Kind = findingPending
			findings[i].Text = "目前原件无法证实双方最终等级存在差异，请按同一定级对象复核。"
			findings[i].Locators = distinctFindingEvidence(f.Locators, f.Evidence)
			findings[i].Evidence = nil
			changed = true
		}
	}
	if changed {
		if result.Status == "fail" && !slices.ContainsFunc(findings, func(f reviewFinding) bool {
			return f.Kind == findingCrossDefect || f.Kind == findingDefect
		}) {
			result.Status = "manual"
		}
		renderReviewFindings(result, findings)
	}
}

// compatibleReportedLevelObjects 用途 判定两个单件的定级对象标识有无冲突或歧义。
// 参数 formDoc 和 reportDoc 为唯一候选的备案表和报告原件。
// 返回值 已读的对象名称、编号没有冲突时为真。
func compatibleReportedLevelObjects(formDoc, reportDoc Document) bool {
	for _, key := range []string{"object", "system"} {
		first := reportedLevelObjectValues(formDoc, key)
		second := reportedLevelObjectValues(reportDoc, key)
		if len(first) > 1 || len(second) > 1 ||
			(len(first) == 1 && len(second) == 1 && first[0] != second[0]) {
			return false
		}
	}
	return true
}

// reportedLevelObjectValues 用途 取得实际填报的对象名称或编号，排除模板及假设。
// 参数 doc 是原件，field 是当前要检查的对象字段。
// 返回值 去重后的可比值。
func reportedLevelObjectValues(doc Document, field string) []string {
	var lines []Line
	fields := make(map[string]string)
	for key, aliases := range labels {
		for _, alias := range aliases {
			fields[alias] = key
		}
	}
	fields["最终安全保护等级"], fields["最终等级"] = "level", "level"
	for _, name := range labels[field] {
		fields[name] = "selected"
	}
	for _, line := range actualReportedLines(doc.Lines) {
		for _, sentence := range actualLevelSentences(line.Text) {
			for _, part := range strings.FieldsFunc(sentence, splitLevelClauses) {
				lines = append(lines, Line{Location: line.Location, Text: strings.TrimSpace(part)})
			}
		}
	}
	var values []string
	for i := range lines {
		key, raw, _ := fieldAt(lines, i, fields)
		value := comparable(raw)
		if field == "object" {
			value = codeValue(raw)
		}
		if key == "selected" && filled(raw) && value != "" && !slices.Contains(values, value) {
			values = append(values, value)
		}
	}
	return values
}

// closeReportedLevelPending 用途 结清一行中有原件支持的最终等级待比对句子。
// 参数 line 是汇总行，level 是已核对的等级，formRef 和 reportRef 是双方原件出处。
// 返回值 带标记的剩余事项，全部结清时为空，未知表达继续保留。
func closeReportedLevelPending(line, level string, formRef, reportRef Evidence) string {
	const prefix = "【待比对】"
	detail, ok := strings.CutPrefix(strings.TrimSpace(line), prefix)
	if !ok {
		return line
	}
	formName, reportName := maskPersonalData(formRef.FileName), maskPersonalData(reportRef.FileName)
	var remaining strings.Builder
	for raw := range strings.SplitAfterSeq(detail, "。") {
		phrase, period := strings.CutSuffix(strings.TrimSpace(raw), "。")
		if pendingReportedLevelOnly.MatchString(phrase) {
			continue
		}
		match := pendingReportedLevelExcerpt.FindStringSubmatch(phrase)
		if match == nil || levelValue(match[2]) != level ||
			match[1] != formName || match[3] != reportName {
			remaining.WriteString(raw)
			continue
		}
		if match[4] != "" {
			remaining.WriteString(match[3] + " 结论表与备案表的" + match[4] + "仍待逐项核对")
			if period {
				remaining.WriteString("。")
			}
		}
	}
	rest := remaining.String()
	if rest == detail {
		return line
	}
	if rest = strings.TrimSpace(rest); rest != "" {
		return prefix + rest
	}
	return ""
}

// describesReportedAgreement 用途 确认模型比对说明已明确记录双方填报的相同最终等级。
// 参数 line 是汇总说明中的一行，level 是从双方原件读取的归一化等级。
// 返回值 该行有明确比对范围且所述最终等级与原件一致时为真。
func describesReportedAgreement(line, level string) bool {
	if !isReportedAgreement(line) {
		return false
	}
	match := reportedAgreementValue.FindStringSubmatch(line)
	if match != nil {
		return levelValue(match[1]) == level
	}
	pair := reportedAgreementPair.FindStringSubmatch(line)
	return pair != nil && levelValue(pair[1]) == level && levelValue(pair[2]) == level
}

// reportedFinalLevel 用途 读取原件明确标出的最终等级，并在有多个取值时放弃比较。
// 参数 doc 为一份已解析的备案表或定级报告。
// 返回值 归一化等级及可定位的原文字段，无法确定时返回空值。
func reportedFinalLevel(doc Document) (string, Evidence) {
	var level string
	var ref Evidence
	for _, line := range actualReportedLines(doc.Lines) {
		for _, sentence := range actualLevelSentences(line.Text) {
			for _, part := range strings.FieldsFunc(sentence, splitLevelClauses) {
				field := strings.TrimSpace(part)
				match := reportedFinalLevelField.FindStringSubmatch(field)
				if match == nil {
					continue
				}
				value := levelValue(match[1])
				if level != "" && value != level {
					return "", Evidence{}
				}
				if level == "" {
					level = value
					quote := evidenceQuote(sentence)
					if !strings.Contains(quote, evidenceQuote(field)) {
						quote = evidenceQuote(field)
					}
					ref = Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
						Location: line.Location, Quote: quote}
				}
			}
		}
	}
	return level, ref
}

// actualReportedLines 用途 排除原件中示例和填写指导所占的文本位置。
// 参数 lines 是同一份原件的顺序行。
// 返回值 可供核验实际填报字段的短句和原件定位。
func actualReportedLines(lines []Line) []Line {
	var actual []Line
	skipExample := false
	for _, line := range lines {
		text := strings.TrimSpace(line.Text)
		if text == "" {
			continue
		}
		if standaloneLevelExample.MatchString(text) {
			skipExample = true
			continue
		}
		if skipExample {
			skipExample = false
			continue
		}
		for _, sentence := range actualLevelSentences(text) {
			actual = append(actual, Line{Location: line.Location, Text: sentence})
		}
	}
	return actual
}
