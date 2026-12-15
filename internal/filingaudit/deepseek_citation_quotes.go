package filingaudit

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// minLooseCitationRunes 限制宽松匹配的最短引文长度，避免过短引文在原文里误配。
const minLooseCitationRunes = 6

// modelCitationQuote 用途 在单条已送审原文内查找模型引文。
// 参数 citation 为模型返回的引文，source 为指定编号对应的来源。
// 返回值 可定位的原文连续片段，内容改变或位置有歧义时返回假。
func modelCitationQuote(citation aiCitation, source preparedSource) (string, bool) {
	span, reason := locateCitationSpan(source.Prompt.Text, citation.Quote)
	return span, reason == ""
}

// locateCitationSpan 用途 先查原句，再有限恢复排版差异，始终返回原文中的连续片段。
// 参数 text 为本次送审的单条原文，quote 为模型引文。
// 返回值 原始片段和安全的拒绝原因，无法唯一定位时不返回片段。
func locateCitationSpan(text, quote string) (string, string) {
	const mismatch = "引文与送审原文不符"
	const ambiguous = "引文在同一来源有多处匹配，无法唯一定位"
	quote = strings.TrimSpace(quote)
	if quote == "" {
		return "", mismatch
	}
	if pos := strings.Index(text, quote); pos >= 0 {
		if citationCutsFact(text, pos, pos+len(quote)) {
			return "", mismatch
		}
		if pos != strings.LastIndex(text, quote) && !repeatedWholeSentence(text, quote) {
			return "", ambiguous
		}
		return quote, ""
	}
	target, _ := citationKey(quote)
	terminal := len(target) > 0 && strings.ContainsRune("。,;.", target[len(target)-1])
	if terminal {
		target = target[:len(target)-1]
	}
	if len(target) < minLooseCitationRunes {
		return "", mismatch
	}
	key, offsets := citationKey(text)
	start := citationKeyIndex(key, target)
	if start < 0 {
		return "", mismatch
	}
	if citationKeyIndex(key[start+1:], target) >= 0 {
		return "", ambiguous
	}
	end := start + len(target)
	// 句中摘录可能把逗号写成句号。只能在真实断句处恢复，严禁截短数字或标识符。
	if terminal && end < len(key) {
		if !strings.ContainsRune("。,;.", key[end]) || end+1 < len(key) &&
			(key[end] == '.' || key[end] == ',') && unicode.IsDigit(key[end-1]) && unicode.IsDigit(key[end+1]) {
			return "", mismatch
		}
		end++
	}
	if start > 0 && citationIdentifier(key[start-1]) && citationIdentifier(key[start]) ||
		end < len(key) && citationIdentifier(key[end-1]) && citationIdentifier(key[end]) {
		return "", mismatch
	}
	left, right := offsets[start], offsets[end-1]
	_, size := utf8.DecodeRuneInString(text[right:])
	right += size
	if citationCutsFact(text, left, right) {
		return "", mismatch
	}
	return text[left:right], ""
}

// repeatedWholeSentence 用途 仅当同一来源的重复文字每处都是相同的独立整句时复用段落锚点。
// 参数 text 为送审段落，quote 为逐字匹配的重复引文。
// 返回值 每处均有独立句界时为真，重复片段仍须补足上下文。
func repeatedWholeSentence(text, quote string) bool {
	const stops = "。！？!?；;"
	last, _ := utf8.DecodeLastRuneInString(quote)
	for offset := 0; ; {
		pos := strings.Index(text[offset:], quote)
		if pos < 0 {
			return true
		}
		pos += offset
		before, leftSize := utf8.DecodeLastRuneInString(strings.TrimSpace(text[:pos]))
		after, rightSize := utf8.DecodeRuneInString(strings.TrimSpace(text[pos+len(quote):]))
		if leftSize > 0 && !strings.ContainsRune(stops, before) ||
			rightSize > 0 && !strings.ContainsRune(stops, last) && !strings.ContainsRune(stops, after) {
			return false
		}
		offset = pos + 1
	}
}

// citationCutsFact 用途 防止引文边界截掉相邻否定词或把数字截成不同的值。
// 参数 text 为原文，start 和 end 为引文起止字节位置，末端不含。
// 返回值 截断明显的否定表述或数值时为真。
func citationCutsFact(text string, start, end int) bool {
	prefix := strings.TrimSpace(text[:start])
	before, _ := utf8.DecodeLastRuneInString(prefix)
	if strings.ContainsRune("未不非", before) || strings.HasSuffix(prefix, "禁止") ||
		strings.HasSuffix(prefix, "不得") || strings.HasSuffix(prefix, "没有") {
		return true
	}
	first, _ := utf8.DecodeRuneInString(text[start:end])
	last, size := utf8.DecodeLastRuneInString(text[start:end])
	next, n := utf8.DecodeRuneInString(text[end:])
	if unicode.IsDigit(first) && (unicode.IsDigit(before) || strings.ContainsRune("-－−", before)) {
		return true
	}
	if unicode.IsDigit(last) {
		following, _ := utf8.DecodeRuneInString(text[end+n:])
		return unicode.IsDigit(next) || strings.ContainsRune(".,．，", next) && unicode.IsDigit(following)
	}
	penultimate, _ := utf8.DecodeLastRuneInString(text[start : end-size])
	return strings.ContainsRune(".,．，", last) && unicode.IsDigit(penultimate) && unicode.IsDigit(next)
}

// citationIdentifier 用途 识别排版处理时不得拼接或截断的数字和拉丁字母。
// 参数 char 为宽度归一后的字符。
// 返回值 字符可构成数字或标识符时为真。
func citationIdentifier(char rune) bool {
	return unicode.IsDigit(char) || unicode.Is(unicode.Latin, char)
}

// citationKey 用途 归一排版空白、全半角及同状态勾选符号，保留事实内容与原句位置。
// 参数 text 为已送审原文或模型引文。
// 返回值 归一后的字符序列和对应的原文字节下标。
func citationKey(text string) ([]rune, []int) {
	var key []rune
	var offsets []int
	gap := -1
	for index, char := range text {
		switch {
		case unicode.IsSpace(char) || char == '\u200b' || char == '\ufeff':
			gap = index
			continue
		case char >= '！' && char <= '～':
			char -= 0xFEE0
		case strings.ContainsRune("☑☒✓✔√", char):
			char = '■'
		case char == '☐':
			char = '□'
		case strings.ContainsRune("“”", char):
			char = '"'
		case strings.ContainsRune("‘’", char):
			char = '\''
		}
		if gap >= 0 && len(key) > 0 && citationIdentifier(key[len(key)-1]) && citationIdentifier(char) {
			key = append(key, ' ')
			offsets = append(offsets, gap)
		}
		gap = -1
		key = append(key, char)
		offsets = append(offsets, index)
	}
	return key, offsets
}

// citationKeyIndex 用途 在比较键中查找引文键的首次位置。
// 参数 key 为原文的比较键，target 为引文的比较键。
// 返回值 首个匹配的键下标，找不到时为负数。
func citationKeyIndex(key, target []rune) int {
	for start := 0; start+len(target) <= len(key); start++ {
		if citationKeyEqual(key[start:start+len(target)], target) {
			return start
		}
	}
	return -1
}

// citationKeyEqual 用途 比较两段等长的比较键。
// 参数 key、target 为原文和引文的键片段。
// 返回值 逐字符相同时为真。
func citationKeyEqual(key, target []rune) bool {
	for index := range target {
		if key[index] != target[index] {
			return false
		}
	}
	return true
}
