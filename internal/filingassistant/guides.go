package filingassistant

import (
	"encoding/json"
	"errors"
	"regexp"
)

var guideIDRE = regexp.MustCompile(`^[a-z][a-z0-9_]{1,99}$`)
var guideFactRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)

// guideRule 只保留张次生成需要的选项形状；完整校验仍由当前资源版本的助手执行。
type guideRule struct {
	Type    string   `json:"type"`
	Options []string `json:"options"`
	Codes   []string `json:"codes"`
}

// guideCondition 与助手发布的 showWhen 同形；平台不内嵌第二份条件配置。
type guideCondition struct {
	FieldID      string   `json:"fieldId"`
	Option       string   `json:"option"`
	Required     bool     `json:"required"`
	Alternatives []string `json:"alternatives"`
	Fallback     []string `json:"fallback"`
}

// assistantGuide 是 GET /v1/guides 响应的最小投影；未知的展示字段被忽略。
type assistantGuide struct {
	FieldID       string          `json:"fieldId"`
	ValidatorRule guideRule       `json:"validatorRule"`
	ShowWhen      *guideCondition `json:"showWhen"`
	Fact          string          `json:"fact,omitempty"`
}

// parseGuides 只接受唯一字段标识和可解释的条件形状，避免把畸形目录带入编号算法。
func parseGuides(data []byte) ([]assistantGuide, error) {
	var guides []assistantGuide
	if err := json.Unmarshal(data, &guides); err != nil || len(guides) == 0 {
		return nil, errors.New("invalid assistant guides")
	}
	seen := make(map[string]struct{}, len(guides))
	for index := range guides {
		guide := &guides[index]
		if !guideIDRE.MatchString(guide.FieldID) || guide.ValidatorRule.Type == "" || (guide.Fact != "" && !guideFactRE.MatchString(guide.Fact)) {
			return nil, errors.New("invalid assistant guide")
		}
		if _, duplicate := seen[guide.FieldID]; duplicate {
			return nil, errors.New("duplicate assistant guide")
		}
		seen[guide.FieldID] = struct{}{}
		if when := guide.ShowWhen; when != nil {
			if when.FieldID == "" || when.Option == "" {
				return nil, errors.New("invalid assistant guide condition")
			}
		}
	}
	return guides, nil
}

func guideByID(guides []assistantGuide) map[string]*assistantGuide {
	index := make(map[string]*assistantGuide, len(guides))
	for position := range guides {
		guide := &guides[position]
		index[guide.FieldID] = guide
	}
	return index
}
