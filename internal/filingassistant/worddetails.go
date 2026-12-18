package filingassistant

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode"
)

const (
	wordLinksID      = "form_t2_07_links"
	wordTopologyID   = "report_topology"
	wordSubsystemsID = "report_subsystems"
	wordFormLayout   = "form_layout"
	wordReportLayout = "report_layout"
)

var (
	errInvalidWordDetails = errors.New("invalid word details")
	wordNoteIDRE          = regexp.MustCompile(`^form_t2_07_note_([123])$`)
	wordNoteValueRE       = regexp.MustCompile(`^(?:（[^（）()\r\n]{1,200}）|\([^（）()\r\n]{1,200}\))$`)
	wordNoteForbiddenRE   = regexp.MustCompile(`[□☑☐☒■√✓✔]`)
	wordLayoutRE          = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
	wordDigitsRE          = regexp.MustCompile(`^[0-9]+$`)
	proofDataRE           = regexp.MustCompile(`^data:image/(png|jpeg);base64,[a-zA-Z0-9+/]+=*$`)
)

// trimJS 近似 ECMAScript String.trim；额外覆盖其视为空白的 BOM。
func trimJS(text string) string {
	return strings.TrimFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || r == '\uFEFF'
	})
}

func validSubsystemRows(text string) bool {
	if len([]byte(text)) > 128*1024 {
		return false
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(text), &rows); err != nil || len(rows) == 0 || len(rows) > 98 {
		return false
	}
	for _, row := range rows {
		if len(row) != 2 {
			return false
		}
		name, nameOK := row["name"].(string)
		function, functionOK := row["function"].(string)
		if !nameOK || !functionOK || (trimJS(name) == "" && trimJS(function) == "") ||
			len([]byte(name)) > 16000 || len([]byte(function)) > 16000 {
			return false
		}
	}
	return true
}

// checkedWordDetails 移植旧读取路径的附加项白名单和大小校验，不改变有效值。
func checkedWordDetails(details map[string]string) (map[string]string, error) {
	checked := make(map[string]string, len(details))
	for id, value := range details {
		switch {
		case id == wordFormLayout || id == wordReportLayout:
			if len(value) > 512*1024 || len(value)%4 == 1 || !wordLayoutRE.MatchString(value) || (strings.HasSuffix(value, "=") && len(value)%4 != 0) {
				return nil, errInvalidWordDetails
			}
		case id == "form_record_number" || id == "form_object_number":
			length := 5
			if id == "form_record_number" {
				length = 12
			}
			if len(value) != length || !wordDigitsRE.MatchString(value) {
				return nil, errInvalidWordDetails
			}
		case id == wordTopologyID:
			base64Value := value
			if comma := strings.IndexByte(value, ','); comma >= 0 {
				base64Value = value[comma+1:]
			}
			padding := 0
			if strings.HasSuffix(base64Value, "==") {
				padding = 2
			} else if strings.HasSuffix(base64Value, "=") {
				padding = 1
			}
			size := len(base64Value)/4*3 - padding
			if !proofDataRE.MatchString(value) || len(base64Value)%4 != 0 || size > 1024*1024 {
				return nil, errInvalidWordDetails
			}
		case id == wordSubsystemsID:
			if !validSubsystemRows(value) {
				return nil, errInvalidWordDetails
			}
		case wordNoteIDRE.MatchString(id):
			if !wordNoteValueRE.MatchString(value) || wordNoteForbiddenRE.MatchString(value) {
				return nil, errInvalidWordDetails
			}
			runes := []rune(value)
			if len(runes) < 2 || trimJS(string(runes[1:len(runes)-1])) == "" {
				return nil, errInvalidWordDetails
			}
		default:
			return nil, errInvalidWordDetails
		}
		checked[id] = value
	}
	return checked, nil
}

// wordLinkOption 按表二选项的印刷编号返回名称；有 codes 时仅按 codes 定位，与原前端一致。
func wordLinkOption(id string, guides []assistantGuide) string {
	match := wordNoteIDRE.FindStringSubmatch(id)
	if match == nil {
		return ""
	}
	var rule *guideRule
	for index := range guides {
		if guides[index].FieldID == wordLinksID {
			rule = &guides[index].ValidatorRule
			break
		}
	}
	if rule == nil {
		return ""
	}
	code := match[1]
	position := -1
	if rule.Codes != nil {
		for index, item := range rule.Codes {
			if item == code {
				position = index
				break
			}
		}
	} else {
		switch code {
		case "1":
			position = 0
		case "2":
			position = 1
		case "3":
			position = 2
		}
	}
	if position < 0 || position >= len(rule.Options) {
		return ""
	}
	return rule.Options[position]
}

// applicableDetails 只保留当前对象实际选中的互联备注；编号和报告附加项不受影响。
func applicableDetails(details map[string]string, guides []assistantGuide, values map[string]string) map[string]string {
	checked := map[string]struct{}{}
	var linksRule *guideRule
	for index := range guides {
		if guides[index].FieldID == wordLinksID {
			linksRule = &guides[index].ValidatorRule
			break
		}
	}
	if linksRule != nil {
		for _, name := range optionValues(*linksRule, values[wordLinksID]) {
			checked[name] = struct{}{}
		}
	}
	applicable := make(map[string]string, len(details))
	for id, value := range details {
		if !wordNoteIDRE.MatchString(id) {
			applicable[id] = value
			continue
		}
		if _, selected := checked[wordLinkOption(id, guides)]; selected {
			applicable[id] = value
		}
	}
	return applicable
}
