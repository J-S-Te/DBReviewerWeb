package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// QualityReview 是独立于合规规则的语义质量审核结果。
type QualityReview struct {
	Status   string           `json:"status"`
	Findings []QualityFinding `json:"findings,omitempty"`
}

// QualityFinding 是一条可回查的语义质量问题。
type QualityFinding struct {
	Category string     `json:"category"`
	Type     string     `json:"type"`
	Severity string     `json:"severity"`
	Message  string     `json:"message"`
	Wrong    string     `json:"wrong,omitempty"`
	Correct  string     `json:"correct,omitempty"`
	Location string     `json:"location,omitempty"`
	Evidence []Evidence `json:"evidence,omitempty"`
}

const qualitySystemPrompt = `你是网络安全等级保护定级报告和备案表的语义质量审核员。只审核输入材料，不补充材料中没有的事实。
审核四个独立维度：
1. text：错别字、重复文字/重复段落、语病、语句不通、指代混乱。
2. business_description：业务描述是否说明业务类型、服务对象、业务范围、承载数据、责任主体，是否与备案表及报告其他章节一致。
3. system_description：系统组成、边界、部署方式、网络结构、数据流、云平台或支撑系统关系是否自洽，是否与 R02/R03/R04/R06/R07 等章节一致。
4. classification：业务信息、系统服务等级的确定是否有依据，最终等级是否为分项较高值，R09/R13/R14 与表三 01/02 是否一致。
只输出 JSON：{"findings":[{"category":"text|business_description|system_description|classification","type":"typo|duplicate|grammar|unclear|missing|inconsistent|grade_unsupported","severity":"advisory|defect","message":"一句话结论","wrong":"错词","correct":"正确词","location":"表栏或段落","evidence":[{"fileName":"文件名","location":"段落位置","quote":"原文连续片段"}]}]}。
每条必须引用输入中逐字存在的短原文和位置。找不到原文时不要输出。文字质量默认 severity=advisory；只有明确的定级数值/矩阵/结论冲突才用 defect。不要把通过项、建议性表述或模板占位当作问题。`

// ReviewQuality 用途 在合规审核之外执行一次独立的语义质量审核。
// 参数 ctx、docs 为调用上下文和本批原件。
// 返回值 结构化质量意见；未启用时 status=disabled。
func (d *DeepSeek) ReviewQuality(ctx context.Context, docs []Document) (QualityReview, error) {
	if !d.config.SemanticQuality {
		return QualityReview{Status: "disabled"}, nil
	}
	hasReport := false
	for _, doc := range docs {
		if doc.Kind == report {
			hasReport = true
			break
		}
	}
	if !hasReport {
		return QualityReview{Status: "skipped"}, nil
	}
	source, truncated := qualitySourceText(docs)
	if strings.TrimSpace(source) == "" {
		return QualityReview{Status: "partial"}, errors.New("没有可审核的报告正文")
	}
	user := source
	if truncated {
		user += "\n[来源已截断：只审核以上可见范围]"
	}
	maxTokens := d.config.MaxTokens
	if maxTokens < 16384 {
		maxTokens = 16384
	}
	input := completionInput{
		Model: d.config.Model, ReasoningEffort: "low", MaxTokens: maxTokens,
		Messages:       []aiMessage{{Role: "system", Content: qualitySystemPrompt}, {Role: "user", Content: user}},
		ResponseFormat: map[string]string{"type": "json_object"},
	}
	wire, err := json.Marshal(input)
	if err != nil {
		return QualityReview{Status: "partial"}, err
	}
	// 质量调用复用 deepseek 阶段，避免写入仅允许两种阶段的使用台账。
	raw, err := d.complete(withUsageStage(ctx, "deepseek"), wire, nil)
	if err != nil {
		return QualityReview{Status: "partial"}, err
	}
	review, err := validateQualityResponse(raw, docs)
	if err != nil {
		return QualityReview{Status: "partial"}, err
	}
	return review, nil
}

type qualityWireFinding struct {
	Category string     `json:"category"`
	Type     string     `json:"type"`
	Severity string     `json:"severity"`
	Message  string     `json:"message"`
	Wrong    string     `json:"wrong"`
	Correct  string     `json:"correct"`
	Location string     `json:"location"`
	Evidence []Evidence `json:"evidence"`
}

type qualityWireResponse struct {
	Findings []qualityWireFinding `json:"findings"`
}

// qualitySourceText 用途 为质量审核拼接带文件及位置的脱敏正文。
// 参数 docs 为本批原件。
// 返回值 拼接后的正文以及是否截断。
func qualitySourceText(docs []Document) (string, bool) {
	var out strings.Builder
	truncated := false
	const limit = 120000
	for _, doc := range docs {
		if doc.Kind != form && doc.Kind != report {
			continue
		}
		for _, line := range doc.Lines {
			text := strings.TrimSpace(maskPersonalData(fieldText(line.Text)))
			if text == "" {
				continue
			}
			entry := fmt.Sprintf("[%s | %s] %s\n", doc.FileName, line.Location, text)
			if out.Len()+len(entry) > limit {
				truncated = true
				break
			}
			out.WriteString(entry)
		}
		if truncated {
			break
		}
	}
	return out.String(), truncated
}

// validateQualityResponse 用途 校验模型质量回包，只保留能在原件中逐字定位的意见。
// 参数 raw、docs 为模型正文和本批原件。
// 返回值 合法质量意见；没有可回查证据的意见被丢弃。
func validateQualityResponse(raw []byte, docs []Document) (QualityReview, error) {
	var response qualityWireResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return QualityReview{}, fmt.Errorf("解析质量回包: %w", err)
	}
	out := QualityReview{Status: "complete"}
	categories := map[string]bool{"text": true, "business_description": true, "system_description": true, "classification": true}
	for _, rawFinding := range response.Findings {
		category := strings.TrimSpace(rawFinding.Category)
		if !categories[category] {
			category = "text"
		}
		message := strings.TrimSpace(rawFinding.Message)
		if message == "" {
			continue
		}
		severity := "advisory"
		if category == "classification" && strings.Contains(strings.ToLower(rawFinding.Severity), "defect") {
			severity = "defect"
		}
		evidence := make([]Evidence, 0, len(rawFinding.Evidence))
		for _, ref := range rawFinding.Evidence {
			if valid, ok := qualityEvidence(ref, docs); ok {
				evidence = append(evidence, valid)
			}
		}
		if len(evidence) == 0 {
			continue
		}
		out.Findings = append(out.Findings, QualityFinding{
			Category: category, Type: strings.TrimSpace(rawFinding.Type), Severity: severity,
			Message: message, Wrong: strings.TrimSpace(rawFinding.Wrong), Correct: strings.TrimSpace(rawFinding.Correct),
			Location: strings.TrimSpace(rawFinding.Location), Evidence: evidence,
		})
		if len(out.Findings) >= 40 {
			break
		}
	}
	return out, nil
}

// qualityEvidence 用途 把模型引用锚定到实际文件、位置和脱敏原文。
// 参数 ref、docs 为模型引用和本批原件。
// 返回值 可回查的引用；找不到时为假。
func qualityEvidence(ref Evidence, docs []Document) (Evidence, bool) {
	quote := strings.TrimSpace(ref.Quote)
	if quote == "" {
		return Evidence{}, false
	}
	for _, doc := range docs {
		if ref.FileName != "" && doc.FileName != ref.FileName {
			continue
		}
		for _, line := range doc.Lines {
			if ref.Location != "" && line.Location != ref.Location {
				continue
			}
			text := maskPersonalData(fieldText(line.Text))
			if !strings.Contains(text, quote) {
				continue
			}
			return Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
				ScopeID: doc.ScopeID, Location: line.Location, Quote: quote, Kind: "text"}, true
		}
	}
	return Evidence{}, false
}
