package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var namedBusinessList = regexp.MustCompile(
	`(?:业务信息|业务数据)(?:主要)?(?:包括|为|是|包含)[：:]?\s*(?:[^（(，,；;。]{1,26}[（(])?([^，,；;。()（）]{3,110})`)
var businessName = regexp.MustCompile(`^[\p{Han}A-Za-z0-9_-]{2,28}(?:数据|信息|记录|清单|日志)$`)

// businessNames 用途 从明确列举的业务信息中提取同层名称，排除示例、否定和重复项。
// 参数 text 为包含数据清单的连续原文。
// 返回值 唯一可拆分的名称集合，无法确认列举口径时返回空。
func businessNames(text string) []string {
	matches := namedBusinessList.FindAllStringSubmatch(text, 2)
	if len(matches) != 1 || containsOne(text, []string{"示例", "例如", "不包括", "不包含", "不涉及", "拟", "原先", "曾经", "计划"}) {
		return nil
	}
	raw, _, _ := strings.Cut(matches[0][1], "等")
	var result []string
	for _, name := range strings.Split(raw, "、") {
		name = strings.TrimSpace(name)
		if !businessName.MatchString(name) || slices.Contains(result, name) {
			return nil
		}
		result = append(result, name)
	}
	return result
}

// differingName 用途 检查两组清单是否仅有一项名称不同，顺序变化不算差异。
// 参数 left 和 right 分别为前后章节的名称列表。
// 返回值 仅在左侧出现的单项名称，其余情况返回空。
func differingName(left, right []string) string {
	if len(left) != len(right) || len(left) < 2 {
		return ""
	}
	var extra string
	for _, name := range left {
		if !slices.Contains(right, name) {
			if extra != "" {
				return ""
			}
			extra = name
		}
	}
	return extra
}

var statedImpact = regexp.MustCompile(`(?:将导致|将造成|会导致|会造成)([^，,；;。！？\n]{3,23})(?:[，,；;。！？]|$)`)

// impactVerdict 用途 优先展示清单名称差异，否则引用直接写明的后果，保留无法确认的关系。
// 参数 pair 为业务影响检查项，chain 为同件已定位的范围和后果，fallback 为缺少精确对照的说明。
// 返回值 可核对的单句判定及对应原句，无法安全提取时保留原始证据链。
func (w relationWindow) impactVerdict(pair reviewRelation, chain []relationSource, fallback string) (string, relationSource) {
	if message, extended := w.impactNameDifference(pair, chain); message != "" {
		return message, extended
	}
	right := chain[1]
	effects := statedImpact.FindAllStringSubmatch(right.ref.Quote, 2)
	if len(effects) == 1 && !containsOne(right.ref.Quote, []string{"不会", "不一定", "并非", "避免", "示例", "不应", "无法导致"}) {
		return right.Section + " 描述了“" + effects[0][1] + "”，现有引文无法确定该后果对应 " + chain[0].Section + " 所列的哪项业务信息。", right
	}
	return fallback, right
}

// impactNameDifference 用途 在后果原句内补齐同句举例的数据名称，只陈述有原文支撑的字面差异。
// 参数 pair 为业务信息与后果关系，chain 为已验收的有序证据。
// 返回值 名称差异和包含差异的后果引文，无唯一对应关系时不作推断。
func (w relationWindow) impactNameDifference(pair reviewRelation, chain []relationSource) (string, relationSource) {
	if w.incomplete[pair.Key] {
		return "", relationSource{}
	}
	left, right := chain[0], chain[1]
	quote := right.ref.Quote
	if strings.Count(right.Text, quote) != 1 {
		return "", relationSource{}
	}
	before, _, _ := strings.Cut(right.Text, quote)
	extended := before + quote
	if i := strings.LastIndexAny(before, "。！？\n"); i >= 0 {
		_, width := utf8.DecodeRuneInString(before[i:])
		extended = before[i+width:] + quote
	}
	if utf8.RuneCountInString(extended) > 240 {
		return "", relationSource{}
	}
	a, b := businessNames(left.ref.Quote), businessNames(extended)
	first, second := differingName(a, b), differingName(b, a)
	if first == "" || second == "" {
		return "", relationSource{}
	}
	// 只报告同一名称增减限定词，避免把完全不同的业务项配成一对。
	for _, suffix := range []string{"数据", "信息", "记录", "清单", "日志"} {
		x, ok := strings.CutSuffix(first, suffix)
		y, ok2 := strings.CutSuffix(second, suffix)
		if !ok || !ok2 || !(strings.HasPrefix(x, y) || strings.HasPrefix(y, x)) {
			continue
		}
		recovered, reason := w.quote(pair, pair.Right, aiCitation{right.SourceID, extended})
		if reason == "" {
			return left.Section + " 列为“" + first + "”，" + right.Section + " 写作“" + second + "”，两处名称的限定词不同。", recovered
		}
	}
	return "", relationSource{}
}
