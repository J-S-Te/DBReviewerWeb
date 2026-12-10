package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// QualityReview 是独立于合规规则的语义质量审核结果。
type QualityReview struct {
	Status   string           `json:"status"`
	Findings []QualityFinding `json:"findings,omitempty"`
	Dropped  int              `json:"dropped,omitempty"`
}

// QualityFinding 是一条可回查的语义质量问题。
type QualityFinding struct {
	Category    string     `json:"category"`
	Type        string     `json:"type"`
	Severity    string     `json:"severity"`
	Message     string     `json:"message"`
	Wrong       string     `json:"wrong,omitempty"`
	Correct     string     `json:"correct,omitempty"`
	Location    string     `json:"location,omitempty"`
	CarriedOver bool       `json:"carriedOver,omitempty"`
	Evidence    []Evidence `json:"evidence,omitempty"`
}

const qualityTextPrompt = `你是网络安全等级保护定级报告和备案表的文字质量审核员。只审核输入材料，不补充材料中没有的事实。
审核：错别字、重复文字、重复段落、语病、语句不通、指代混乱。
只输出 JSON：{"findings":[{"category":"text","type":"typo|duplicate|grammar|unclear","severity":"advisory","message":"一句话结论","wrong":"错词","correct":"正确词","location":"表栏或段落","evidence":[{"fileName":"文件名","location":"段落位置","quote":"原文连续片段"}]}]}。
每条必须引用输入中逐字存在的短原文和位置；找不到原文时不要输出。没有发现就输出 {"findings":[]}。不要把通过项、建议性表述或模板占位当作问题。`

const qualityWindowPrompt = qualityTextPrompt + "\n" + qualitySemanticPrompt + "\n本次一次返回以上四类意见；每条 message 不超过60字，wrong/correct 不超过20字，evidence 只保留1条最短原文；每条仍必须引用输入中逐字存在的短原文和位置。"

const qualityRequestTimeout = 60 * time.Second

const qualitySemanticPrompt = `你是网络安全等级保护定级报告和备案表的业务与定级质量审核员。只审核输入材料，不补充材料中没有的事实。
审核三个维度：
1. business_description：业务描述是否说明业务类型、服务对象、业务范围、承载数据、责任主体，是否与备案表及报告其他章节一致。
2. system_description：系统组成、边界、部署方式、网络结构、数据流、云平台或支撑系统关系是否自洽，是否与 R02/R03/R04/R06/R07 等章节一致。
3. classification：业务信息、系统服务等级的确定是否有依据，最终等级是否为分项较高值，R09/R13/R14 与表三 01/02 是否一致。
云口径：表四“部署模式”的“公有云”包含政务云、行业云等由第三方云平台提供的部署方式；报告写“政务云部署”而表四勾选“公有云”不构成矛盾。表六“数据存储位置（名称）”指数据存放位置，不是部署模式，不得仅凭它与表四部署模式不同就判不一致；只有同一数据、同一口径的明确原文互相排斥时才提示。
隐私口径：输入中的【*已脱敏】是系统生成的隐私保护占位符。即使占位符旁有数字，也不得据此报告脱敏残留、乱码、无关内容或编号缺失。
只输出 JSON：{"findings":[{"category":"business_description|system_description|classification","type":"missing|unclear|inconsistent|grade_unsupported","severity":"advisory|defect","message":"一句话结论","location":"表栏或段落","evidence":[{"fileName":"文件名","location":"段落位置","quote":"原文连续片段"}]}]}。
每条必须引用输入中逐字存在的短原文和位置；找不到原文时不要输出。没有发现就输出 {"findings":[]}。只有明确的定级数值/矩阵/结论冲突才用 defect，其余 advisory。不要把通过项或模板占位当作问题。`

// ReviewQuality 用途 在合规审核之外执行文字质量与业务定级质量两次独立审核。
// 参数 ctx、docs 为调用上下文和本批原件。
// 返回值 合并后的结构化质量意见；未启用时 status=disabled。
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
	docs = slices.Clone(docs)
	for index := range docs {
		if docs[index].proof == nil {
			docs[index].proof = &proofSections{doc: docs[index]}
		}
	}
	chunks := qualitySourceChunks(docs, 22)
	if len(chunks) == 0 {
		return QualityReview{Status: "partial"}, errors.New("没有可审核的报告正文")
	}
	allowed := map[string]bool{"text": true, "business_description": true, "system_description": true, "classification": true}
	results := make([]qualityCallResult, len(chunks))
	var wait sync.WaitGroup
	// 每个窗口一次调用同时覆盖四类质量维度；20~25 段/窗，最多 16 窗，
	// 并发只保留 4~8 路，避免碎片请求打满上游队列。
	semaphore := make(chan struct{}, min(max(4, min(8, len(chunks))), len(chunks)))
	for index := range chunks {
		index := index
		wait.Add(1)
		go func() {
			defer wait.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			results[index].findings, results[index].dropped, results[index].err =
				d.reviewQualityWindow(ctx, chunks[index], 12288, docs, allowed)
		}()
	}
	wait.Wait()
	status := "complete"
	var findings []QualityFinding
	var errs []error
	dropped := 0
	for _, result := range results {
		dropped += result.dropped
		if result.err != nil {
			status = "partial"
			errs = append(errs, result.err)
			continue
		}
		findings = append(findings, result.findings...)
	}
	if len(errs) == len(results) {
		return QualityReview{Status: status, Dropped: dropped}, errors.Join(errs...)
	}
	return QualityReview{Status: status, Findings: mergeQualityFindings(findings), Dropped: dropped}, errors.Join(errs...)
}

type qualityCallResult struct {
	findings []QualityFinding
	dropped  int
	err      error
}

func qualitySemanticPromptFor(category string) string {
	return qualitySemanticPrompt + "\n本次只审核 " + category + "，只输出该 category 的意见；其他维度一律不要输出。"
}

// reviewQualityCall 用途 执行一次限定类别的质量模型调用。
// 参数 ctx、prompt、source、maxTokens、allowed 为上下文、系统指令、原件正文、输出额度和允许类别。
// 返回值 合法意见、被丢弃条数及调用错误。
func (d *DeepSeek) reviewQualityCall(ctx context.Context, prompt, source string, maxTokens int, docs []Document,
	allowed map[string]bool,
) ([]QualityFinding, int, error) {
	input := completionInput{
		Model: d.config.Model, ReasoningEffort: "low", MaxTokens: maxTokens,
		Messages:       []aiMessage{{Role: "system", Content: prompt}, {Role: "user", Content: source}},
		ResponseFormat: map[string]string{"type": "json_object"},
	}
	wire, err := json.Marshal(input)
	if err != nil {
		return nil, 0, err
	}
	raw, err := d.complete(withUsageCallKind(withUsageStage(ctx, "deepseek"), "quality"), wire, nil)
	if err != nil {
		return nil, 0, err
	}
	review, dropped, err := validateQualityResponse(raw, docs, allowed)
	if err != nil {
		return nil, dropped, err
	}
	return review.Findings, dropped, nil
}

// reviewQualityWindow 用途 执行一次质量窗口；超时后自动半切重试，避免整窗 attention 丢失。
// 参数 ctx、source、maxTokens、docs、allowed 为任务上下文、当前窗口正文、输出额度、原件和允许类别。
// 返回值 至少一窗成功的合并意见、丢弃数及最终错误。
func (d *DeepSeek) reviewQualityWindow(ctx context.Context, source string, maxTokens int,
	docs []Document, allowed map[string]bool,
) ([]QualityFinding, int, error) {
	callCtx, cancel := context.WithTimeout(ctx, qualityRequestTimeout)
	findings, dropped, err := d.reviewQualityCall(callCtx, qualityWindowPrompt, source, maxTokens, docs, allowed)
	cancel()
	if err == nil || !IsReviewTimeout(err) || ctx.Err() != nil {
		return findings, dropped, err
	}
	left, right := splitQualityWindow(source)
	if left == "" || right == "" {
		return findings, dropped, err
	}
	first, firstDropped, firstErr := d.reviewQualityCall(ctx, qualityWindowPrompt, left, maxTokens, docs, allowed)
	second, secondDropped, secondErr := d.reviewQualityCall(ctx, qualityWindowPrompt, right, maxTokens, docs, allowed)
	combined := append(append([]QualityFinding{}, first...), second...)
	totalDropped := dropped + firstDropped + secondDropped
	if firstErr != nil && secondErr != nil {
		return combined, totalDropped, errors.Join(firstErr, secondErr)
	}
	return combined, totalDropped, nil
}

func splitQualityWindow(source string) (string, string) {
	lines := strings.Split(strings.TrimSpace(source), "\n")
	if len(lines) < 2 {
		return "", ""
	}
	mid := len(lines) / 2
	return strings.Join(lines[:mid], "\n"), strings.Join(lines[mid:], "\n")
}

// validateQualityResponse 用途 校验一次质量回包，只保留能在原件中逐字定位的允许类别意见。
// 参数 raw、docs、allowed 为模型正文、本批原件和本次调用允许的类别。
// 返回值 合法质量意见、被丢弃条数及解析错误。
func validateQualityResponse(raw []byte, docs []Document, allowed map[string]bool) (QualityReview, int, error) {
	var response qualityWireResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return QualityReview{}, 0, fmt.Errorf("解析质量回包: %w", err)
	}
	out := QualityReview{Status: "complete"}
	dropped := 0
	for _, rawFinding := range response.Findings {
		category := strings.TrimSpace(rawFinding.Category)
		if !allowed[category] {
			dropped++
			continue
		}
		message := strings.TrimSpace(rawFinding.Message)
		if message == "" {
			dropped++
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
		if len(evidence) == 0 || qualityPlaceholderComplaint(rawFinding, evidence) {
			dropped++
			continue
		}
		out.Findings = append(out.Findings, QualityFinding{
			Category: category, Type: strings.TrimSpace(rawFinding.Type), Severity: severity,
			Message: message, Wrong: strings.TrimSpace(rawFinding.Wrong), Correct: strings.TrimSpace(rawFinding.Correct),
			Location: strings.TrimSpace(rawFinding.Location), Evidence: evidence,
		})
	}
	out.Dropped = dropped
	slog.Info("语义质量回包", "rawFindings", len(response.Findings), "kept", len(out.Findings), "dropped", dropped)
	return out, dropped, nil
}

var qualityPrivacyPlaceholder = regexp.MustCompile(`【[^【】\r\n]{1,20}已脱敏】`)

// qualityPlaceholderComplaint 用途 排除仅把系统隐私占位符误判为原文质量问题的意见。
// 参数 finding 为回包意见，evidence 为已定位的原件引文。
// 返回值 意见针对脱敏标记且缺乏独立原文依据时为真。
func qualityPlaceholderComplaint(finding qualityWireFinding, evidence []Evidence) bool {
	text := finding.Message + " " + finding.Wrong
	if !qualityPrivacyPlaceholder.MatchString(text) ||
		!containsOne(text, []string{"脱敏残留", "乱码", "无关内容", "编号缺失"}) {
		return false
	}
	return !slices.ContainsFunc(evidence, func(ref Evidence) bool {
		return !qualityPrivacyPlaceholder.MatchString(ref.Quote)
	})
}

// mergeQualityFindings 用途 合并两次质量调用并按事实去重。
// 参数 groups 为各次调用的合法意见。
// 返回值 保留首次顺序的合并意见。
func mergeQualityFindings(groups ...[]QualityFinding) []QualityFinding {
	seen := make(map[string]bool)
	var out []QualityFinding
	for _, group := range groups {
		for _, finding := range group {
			key := finding.Category + "\x00" + finding.Type + "\x00" + finding.Message
			for _, ref := range finding.Evidence {
				key += "\x00" + ref.Location + "\x00" + ref.Quote
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, finding)
			if len(out) >= 60 {
				return out
			}
		}
	}
	return out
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

// qualitySourceChunks 用途 将长文按有效段落切成小批次，降低单次质量请求长尾。
// 参数 docs 为原件，maxLines 为每批有效段落上限（建议 20–25）。
// 返回值 带文件名和物理位置的正文块。
func qualitySourceChunks(docs []Document, maxLines int) []string {
	if maxLines < 1 {
		maxLines = 50
	}
	var entries []string
	for _, doc := range docs {
		if doc.Kind != form && doc.Kind != report {
			continue
		}
		for i, masked := range maskedLinesFor(doc) {
			line, text := doc.Lines[i], fieldText(masked)
			if text == "" || (doc.Kind == form && templateInstructionText(text)) {
				continue
			}
			entries = append(entries, fmt.Sprintf("[%s | %s] %s", doc.FileName, line.Location, text))
		}
	}
	if len(entries) == 0 {
		return nil
	}
	// 单案质量窗口优先 20~25 段；最多 16 个窗口。长文超过 16 窗时
	// 才扩大单窗，避免退回 50+ 个碎片请求。
	windows := (len(entries) + maxLines - 1) / maxLines
	if windows > 16 {
		windows = 16
	}
	if windows < 1 {
		windows = 1
	}
	size := (len(entries) + windows - 1) / windows
	chunks := make([]string, 0, windows)
	for start := 0; start < len(entries); start += size {
		end := min(start+size, len(entries))
		chunks = append(chunks, strings.Join(entries[start:end], "\n"))
	}
	return chunks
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
		for i, masked := range maskedLinesFor(doc) {
			line, text := doc.Lines[i], fieldText(masked)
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

// qualityEvidence 用途 把模型引用锚定到实际文件、位置和脱敏原文。
// 参数 ref、docs 为模型引用和本批原件。
// 返回值 可回查的引用；找不到时为假。
func qualityEvidence(ref Evidence, docs []Document) (Evidence, bool) {
	quote := strings.TrimSpace(ref.Quote)
	if quote == "" {
		return Evidence{}, false
	}
	find := func(requireFile, requireLocation bool) (Evidence, bool) {
		for _, doc := range docs {
			if requireFile && ref.FileName != "" && doc.FileName != ref.FileName {
				continue
			}
			for i, masked := range maskedLinesFor(doc) {
				line := doc.Lines[i]
				if requireLocation && ref.Location != "" && line.Location != ref.Location {
					continue
				}
				if qualityQuoteMatches(fieldText(masked), quote) {
					return Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
						ScopeID: doc.ScopeID, Location: line.Location, Quote: quote, Kind: "text"}, true
				}
			}
		}
		return Evidence{}, false
	}
	// 优先使用模型给的文件和位置；模型常把章节位置写成表栏或跨行，逐级放宽但仍要求原文命中。
	if valid, ok := find(true, true); ok {
		return valid, true
	}
	if valid, ok := find(true, false); ok {
		return valid, true
	}
	if valid, ok := find(false, false); ok {
		return valid, true
	}
	// 引文跨行时按整份原件的连续文字回查，位置落到引用首段。
	for _, doc := range docs {
		var text strings.Builder
		for _, masked := range maskedLinesFor(doc) {
			text.WriteString(fieldText(masked))
			text.WriteByte('\n')
		}
		if !qualityQuoteMatches(text.String(), quote) {
			continue
		}
		location := ref.Location
		if location == "" && len(doc.Lines) != 0 {
			location = doc.Lines[0].Location
		}
		return Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
			ScopeID: doc.ScopeID, Location: location, Quote: quote, Kind: "text"}, true
	}
	return Evidence{}, false
}

// qualityQuoteMatches 用途 允许模型引用与原文存在空白、标点或全半角差异。
// 参数 text、quote 为原件脱敏文字和模型引用。
// 返回值 原样包含或忽略排版差异后包含时为真。
func qualityQuoteMatches(text, quote string) bool {
	if strings.Contains(text, quote) {
		return true
	}
	normalized := comparable(quote)
	return len([]rune(normalized)) >= 2 && strings.Contains(comparable(text), normalized)
}
