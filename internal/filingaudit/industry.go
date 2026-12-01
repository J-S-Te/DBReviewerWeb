package filingaudit

import (
	"encoding/json"
	"regexp"
	"strings"
)

const filingIndustryPrompt = `

【备案表行业类别】
如原件表一明确填写了行业类别（旧表也可能写为行业类型），或有唯一可辨认的已选行业选项，
在 items 同级额外返回 "filingIndustry":{"sourceId":"S1","quote":"行业类别：022银行"}。
填写值引用含字段名的整条原文。选项引用包含勾选标记、三位行业代码和完整名称的连续原文，
例如 "☑022银行"。仅有备选项、选中状态不可辨认、存在冲突或字段无值时省略。
不得从单位名称、单位类型、主管部门或业务描述推断。该字段不影响 11 项审核状态。`

var filledIndustry = regexp.MustCompile(`^行业(?:类别|类型)\s*[：:]\s*(?:[0-9]{3}\s*)?([\p{Han}]{1,40})$`)
var selectedIndustry = regexp.MustCompile(`[☑☒✓✔√]\s*[0-9]{3}\s*([\p{Han}]{1,40})`)

// verifiedFilingIndustry 用途 从模型给出的引文核对备案表实际填写或勾选的行业类别。
// 参数 raw 为可选结构化引文，sources 为本轮可引用的材料原文。
// 返回值 可确认的行业名称，原件依据不足或选项不唯一时返回空值。
func verifiedFilingIndustry(raw []byte, sources []preparedSource) string {
	var response struct {
		FilingIndustry json.RawMessage `json:"filingIndustry"`
	}
	var citation aiCitation
	if json.Unmarshal(raw, &response) != nil || len(response.FilingIndustry) == 0 ||
		json.Unmarshal(response.FilingIndustry, &citation) != nil {
		return ""
	}
	var source promptSource
	for _, entry := range sources {
		if entry.Prompt.ID == citation.SourceID {
			source = entry.Prompt
			break
		}
	}
	if source.Category != form {
		return ""
	}
	rawQuote := strings.Join(strings.Fields(citation.Quote), " ")
	if rawQuote == "" || !strings.Contains(source.Text, rawQuote) {
		return ""
	}
	quote, text := rawQuote, source.Text
	var industry string
	if quote == text {
		if match := filledIndustry.FindStringSubmatch(text); match != nil {
			industry = match[1]
		}
	}
	if industry == "" {
		matches := selectedIndustry.FindAllStringSubmatch(text, 2)
		if len(matches) == 1 && quote == matches[0][0] {
			industry = matches[0][1]
		}
	}
	switch industry {
	case "未填", "未填写", "未选择", "不详", "未知", "待确认", "待定", "无":
		return ""
	}
	if !filled(industry) {
		return ""
	}
	return industry
}

// reviewedFilingIndustry 用途 汇总可核对的备案表单件审核行业。
// 参数 files 为本批次各份材料及已核验的单件结论。
// 返回值 一致且唯一的行业类别，缺少依据或原件不一致时为空。
func reviewedFilingIndustry(files []reviewedDocument) string {
	var industry string
	for _, file := range files {
		if file.doc.Kind != form || file.industryType == "" {
			continue
		}
		if industry != "" && industry != file.industryType {
			return ""
		}
		industry = file.industryType
	}
	return industry
}
