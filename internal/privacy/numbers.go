package privacy

import (
	"context"
	"regexp"
	"strings"
)

var embeddedNumber = regexp.MustCompile(`[0-9]+[xX]?`)
var formattedNumber = regexp.MustCompile(`[0-9](?:[ \t　 -]*[0-9])*(?:[ \t　 -]*[xX])?`)

// SealNumberText 加密提取或校对文本中包含个人手机号或身份证号码的字段。
// 参数 ctx 为业务操作上下文，domain 为字段域，text 为原始片段。
// 返回值 包含个人号码的整段密文，其他文本维持原值。
func SealNumberText(ctx context.Context, domain, text string) (string, error) {
	if HasProtector(ctx) && (strings.HasPrefix(text, textPrefix) || containsPersonalNumber(text)) {
		return SealText(ctx, domain, text)
	}
	return text, nil
}

// OpenNumberText 恢复授权流程需要使用的报告原文，保留未匹配个人号码的普通字段。
// 参数 ctx 为业务操作上下文，domain 为字段域，text 为数据库中的片段。
// 返回值 原始片段或密文验证错误。
func OpenNumberText(ctx context.Context, domain, text string) (string, error) {
	if HasProtector(ctx) {
		if strings.HasPrefix(text, textPrefix) {
			return OpenText(ctx, domain, text)
		}
		if containsPersonalNumber(text) {
			return "", errEnvelope
		}
	}
	return text, nil
}

// containsPersonalNumber 识别报告文本中的连续、全角或带简单分隔符的个人号码。
// 参数 text 为提取原文或人工校对片段。
// 返回值 匹配手机号、带国家码手机号或常见身份证号码格式时为真。
func containsPersonalNumber(text string) bool {
	normalized := strings.Map(normalizeNumberRune, text)
	for _, pattern := range []*regexp.Regexp{embeddedNumber, formattedNumber} {
		for _, match := range pattern.FindAllString(normalized, -1) {
			number := strings.Map(func(ch rune) rune {
				if ('0' <= ch && ch <= '9') || ch == 'x' || ch == 'X' {
					return ch
				}
				return -1
			}, match)
			if personalIdentifier.MatchString(number) {
				return true
			}
			number = strings.TrimRight(number, "xX")
			if len(number) == 13 && strings.HasPrefix(number, "86") {
				number = number[2:]
			}
			if personalIdentifier.MatchString(number) {
				return true
			}
		}
	}
	return false
}

// normalizeNumberRune 为识别保留原始文本结构，并把 OCR 全角数字转成半角。
// 参数 ch 为原文中的一个字符。
// 返回值 数字和全角 X 对应的半角字符，其余字符原样返回。
func normalizeNumberRune(ch rune) rune {
	switch {
	case '０' <= ch && ch <= '９':
		return ch - '０' + '0'
	case ch == 'ｘ' || ch == 'Ｘ':
		return 'x'
	case strings.ContainsRune("－‐‑–—", ch):
		return '-'
	default:
		return ch
	}
}
