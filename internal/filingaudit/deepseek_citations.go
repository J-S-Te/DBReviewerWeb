package filingaudit

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var quotedReviewText = regexp.MustCompile(`“([^”\n]+)”|「([^」\n]+)」|"([^"\n]+)"`)
var exactReviewPosition = regexp.MustCompile(`^第\s*[0-9]+\s*(?:段|页)`)

// verifiedTextCitation 用途 核对文本引文，漏填时只从已指定的来源恢复可以逐字核对的依据。
// 参数 status 为模型结论，summary 为脱敏说明，quote 为单独提供的引文，source 为指定出处。
// 返回值 可用原文及是否可支持确定结论。待核实的位置只作补充引用。
func verifiedTextCitation(status, summary, quote string, source promptSource) (string, bool) {
	if quote != "" {
		if strings.Contains(source.Text, quote) {
			return quote, true
		}
		return "", false
	}
	if (status != "fail" && status != "manual") ||
		utf8.RuneCountInString(summary) > maxReviewMessageRunes || source.Text == "" {
		return "", false
	}
	position := exactReviewPosition.FindString(source.Location)
	located := false
	for raw := range strings.SplitSeq(reviewMessageBreaks.Replace(summary), "\n") {
		line := strings.TrimSpace(raw)
		defect := strings.HasPrefix(line, reportDefectPrefix) ||
			strings.HasPrefix(line, crossMaterialDefectPrefix)
		if status == "manual" || defect {
			if text := matchedQuotedReviewText(line, source.Text); text != "" {
				return text, true
			}
		}
		pending := strings.HasPrefix(line, reportUnresolvedPrefix) ||
			strings.HasPrefix(line, newUnresolvedPrefix) || strings.HasPrefix(line, "【待比对】")
		located = located || (pending && position != "" &&
			strings.Contains(strings.Join(strings.Fields(line), ""), strings.Join(strings.Fields(position), "")))
	}
	if located {
		return source.Text, false
	}
	return "", false
}

// matchedQuotedReviewText 用途 提取说明中明确加引号并与指定原文相符的引文。
// 参数 line 是一行审核说明，sourceText 是该引用标识对应的原文。
// 返回值 最长的匹配片段。少于六个字符的简短词语不用于恢复引文。
func matchedQuotedReviewText(line, sourceText string) string {
	var matched string
	for _, quote := range quotedReviewText.FindAllStringSubmatch(line, -1) {
		for _, part := range quote[1:] {
			text := strings.Join(strings.Fields(part), " ")
			if len(text) > len(matched) && utf8.RuneCountInString(text) >= 6 &&
				strings.Contains(sourceText, text) {
				matched = text
			}
		}
	}
	return matched
}
