package cases

import (
	"path"
	"regexp"
	"strings"
)

const (
	materialKindForm   = "filing_form"
	materialKindReport = "classification_report"
)

var supplementalTitlePrefix = regexp.MustCompile(
	`^附件[\t 　]*[0-9一二三四五六七八九十]+[\t 　]*[.．_、：:－-][\t 　]*`,
)
var supplementalTitleSuffix = regexp.MustCompile(`(?i)(?:\s*[（(][0-9]+[）)]|[_ .-]*(?:修订|签章|扫描|正式|盖章|签字)(?:版|件)?)$`)

// materialTitleKind 用途 仅识别材料包上传校验和原件导航所需的主件。
// 参数 name 为标题或文件名，可含附件前缀、版本、模板和用章后缀。
// 返回值 备案表或定级报告类别，其他成员为空，辅助材料归类由审核服务执行。
func materialTitleKind(name string) string {
	if filingPackageMetadata(name) {
		return ""
	}
	stem := materialTitleStem(name)
	switch strings.ToLower(stem) {
	case "filing_form", "备案表", "备案登记表", "等保备案表",
		"信息系统安全等级保护备案表", "网络安全等级保护备案表",
		"信息系统安全等级保护备案登记表", "网络安全等级保护备案登记表",
		"信息系统安全等级保护定级备案表", "网络安全等级保护定级备案表":
		return materialKindForm
	case "classification_report", "定级报告", "系统定级报告", "信息系统定级报告",
		"等级保护定级报告", "等保定级报告",
		"信息系统安全等级保护定级报告", "网络安全等级保护定级报告":
		return materialKindReport
	}
	return ""
}

// materialTitleStem 用途 去除附件前缀、版本、模板标记和用章后缀，保留标题主干。
// 参数 name 为标题或文件名。
// 返回值 可用于类别比对的主干。
func materialTitleStem(name string) string {
	base := path.Base(name)
	stem := strings.TrimSpace(strings.TrimSuffix(base, path.Ext(base)))
	stem = filingTemplatePrefix.ReplaceAllString(stem, "")
	stem = strings.TrimSpace(filingTemplateEdition.ReplaceAllString(stem, ""))
	stem = strings.TrimSuffix(strings.TrimSuffix(stem, "模板"), "模版")
	stem = supplementalTitlePrefix.ReplaceAllString(stem, "")
	for {
		trimmed := supplementalTitleSuffix.ReplaceAllString(stem, "")
		if trimmed == stem {
			break
		}
		stem = trimmed
	}
	digits := strings.TrimLeft(stem, "0123456789")
	withoutNumber := strings.TrimLeft(digits, "._-、 　")
	if len(withoutNumber) < len(digits) && len(digits) < len(stem) {
		stem = withoutNumber
	}
	return strings.TrimSpace(stem)
}
