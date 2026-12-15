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
	"unicode/utf8"
)

// QualityReview 是独立于合规规则的语义质量审核结果。
type QualityReview struct {
	UnfinishedRanges []QualityRange                  `json:"unfinishedRanges,omitempty"`
	Status           string                          `json:"status"`
	Findings         []QualityFinding                `json:"findings,omitempty"`
	Dropped          int                             `json:"dropped,omitempty"`
	CompletedWindows map[string]QualityWindowReceipt `json:"completedWindows,omitempty"`
}

// QualityWindowReceipt 只存已验收的意见和丢弃数，空结果也可续用，不持久化窗口正文。
type QualityWindowReceipt struct {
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
	Alternative string     `json:"alternative,omitempty"`
	Location    string     `json:"location,omitempty"`
	CarriedOver bool       `json:"carriedOver,omitempty"`
	Evidence    []Evidence `json:"evidence,omitempty"`
}

const qualityWindowPrompt = qualitySemanticPrompt

const qualityRequestTimeout = 5 * time.Second
const qualityReviewTimeout = 10 * time.Second
const maxQualityWindowChars = 3500

const qualitySemanticPrompt = `审阅网络安全等级保护备案表和定级报告的实填文字。非必要不输出，默认 {"findings":[]}。逐字核对明显错字、漏字及技术术语，发现确凿问题应报告。
移动互联、通用终端或专用无线接入本身不能证明开放互联网访问，必须有同口径公网开放原文才能认定矛盾。
只允许以下四类问题：
- fact_conflict：同一对象、同一时间和同一字段的两处明确事实不能同时成立。evidence 必须分别引用两侧实际声明，保留实填值。不把互联与数据交换、功能与模块、正式名称与别称、不同范围或层次的描述当作矛盾。
- spelling_error：明显错别字、漏字或技术术语拼写写错，例如 laaS 写成了小写 l，正确为 IaaS。wrong 是原文中的错词，correct 只填一个确定的改正词，不列括号备选。同义词、大小写、空格或连字符差异不报。
- citation_error：有把握确认法律法规或标准的名称、编号确实写错，wrong 抄引原引用，correct 给出能确认的正确名称或编号。不确定则不报。
- material_ambiguity：原句严重不通，能读出两种不同含义，且会改变对对象、责任、范围、等级、数量或时间等事实的判断。wrong 引用原句，correct 与 alternative 分别写出这两种解释。只有一种清楚意思即不报。
附件文件名仅用作定位标识，只审核文档内部实填正文，严禁将附件文件名作为拼写或遗漏问题。禁止文风润色、建议进一步细化或补充说明、主观评价笼统或冗余、要求列举案例或制度细节、格式统一、标点与复选框排版、正常的重复说明。模板预印说明、选项、矩阵固定内容不属于实填正文。单个窗口未展示的章节、字段或实填值不报缺失，由合规检查点负责核验。
表一 14、15 的本次备案定级对象数量、累计总数、按等级加总及同表数量关系由本地确定性规则复算，禁止输出这些字段的算术不一致问题。
个人信息仅核对同范围实填事实矛盾，严禁仅凭个人信息类别、敏感性或规模推定数据级别、损害程度或等保级别。
实体印章是否加盖和签章真伪由签章规则处理，文字复核不生成这两类意见。
口径：表四公有云包含政务云及第三方行业云。表六数据存储位置不是部署模式。输入中的【*已脱敏】是系统隐私占位符，不得报脱敏残留、乱码、无关内容或编号缺失。
每条只报一个问题，message 不超过60字。evidence 使用本次输入中的文件名、位置和逐字可找到的最短引文；缺证据不报。仅能证实的定级事实矛盾可为 defect，其余 advisory。
只输出 JSON：{"findings":[{"category":"text|business_description|system_description|classification","type":"fact_conflict|spelling_error|citation_error|material_ambiguity","severity":"advisory|defect","message":"具体问题","wrong":"原词或原句","correct":"更正或第一种明确含义","alternative":"第二种明确含义，仅严重歧义使用","evidence":[{"fileName":"文件名","location":"段落位置","quote":"原文连续片段"}]}]}。`

// ReviewQuality 用途 在合规审核之外并发审核各原文窗口的实质质量问题。
// 参数 ctx、docs 为调用上下文和本批原件。
// 返回值 合并后的结构化质量意见；未启用时 status=disabled。
func (d *DeepSeek) ReviewQuality(ctx context.Context, docs []Document) (QualityReview, error) {
	return d.ReviewQualityResuming(ctx, docs, nil)
}

// QualityRange 只保存同一对象、同一原件上的核对位置，不复制送审正文。
type QualityRange struct {
	ObjectID     string `json:"objectId,omitempty"`
	AttachmentID string `json:"attachmentId,omitempty"`
	FileName     string `json:"fileName"`
	ScopeID      string `json:"scopeId,omitempty"`
	Start        string `json:"start"`
	End          string `json:"end,omitempty"`
	Reason       string `json:"reason"`
	Retryable    bool   `json:"retryable,omitempty"`
}

type qualityWindow struct {
	ranges              []QualityRange
	docs                []Document
	prefix, source, key string
}

// planObjectQualityWindows 用途 同一对象的材料可联读，不同对象分窗且只在所属原件内验收。
// 参数 docs 为已脱敏材料来源，模型及请求策略取自当前客户端。
// 返回值 按对象与阅读顺序排列的窗口和无法安全切分的原件位置。
func (d *DeepSeek) planObjectQualityWindows(docs []Document) ([]qualityWindow, []QualityRange) {
	docs = slices.Clone(docs)
	for index := range docs {
		if docs[index].proof == nil {
			docs[index].proof = &proofSections{doc: docs[index]}
		}
	}
	var windows []qualityWindow
	var skipped []QualityRange
	protocol, _ := json.Marshal([]any{qualityWindowPrompt, d.config.Model, d.config.QualityRequest})
	for _, object := range semanticObjects(docs) {
		chunks, missed := planQualitySourceChunks(object.documents, object.id, 0)
		skipped = append(skipped, missed...)
		prefix := qualitySharedPrefix(object)
		parts := []string{string(protocol), object.id, prefix}
		for _, doc := range object.documents {
			parts = append(parts, doc.AttachmentID, doc.FileName, doc.ScopeID)
		}
		scope := usageDigest([]byte(strings.Join(parts, "\x00")))
		for _, chunk := range chunks {
			chunk.docs, chunk.prefix = object.documents, prefix
			chunk.key = usageDigest([]byte(scope + chunk.source))
			windows = append(windows, chunk)
		}
	}
	return windows, skipped
}

// ReviewQualityResuming 用途 仅补审同一对象未完成的质量窗口，按原顺序合并结果。
// 参数 ctx 控制整轮期限，docs 为本次原件，previous 为同版部分完成回执，可为空。
// 返回值 完整或部分质量结论及窗口执行错误。全部完成后不再返回临时窗口回执。
func (d *DeepSeek) ReviewQualityResuming(ctx context.Context, docs []Document, previous *QualityReview) (QualityReview, error) {
	if !d.config.SemanticQuality {
		return QualityReview{Status: "disabled"}, nil
	}
	if !slices.ContainsFunc(docs, func(doc Document) bool { return doc.Kind == report }) {
		return QualityReview{Status: "skipped"}, nil
	}
	windows, skipped := d.planObjectQualityWindows(docs)
	if len(windows) == 0 {
		return QualityReview{Status: "partial", UnfinishedRanges: skipped}, errors.New("没有可审核的报告正文")
	}
	ctx, cancel := context.WithTimeout(ctx, qualityReviewTimeout)
	defer cancel()
	allowed := map[string]bool{"text": true, "business_description": true, "system_description": true, "classification": true}
	results := make([]qualityCallResult, len(windows))
	var wait sync.WaitGroup
	work := make(chan int, len(windows))
	for i, window := range windows {
		if previous != nil && previous.Status == "partial" {
			if cached, ok := previous.CompletedWindows[window.key]; ok {
				results[i] = qualityCallResult{findings: cached.Findings, dropped: cached.Dropped}
				continue
			}
		}
		work <- i
	}
	close(work)
	for range min(8, len(work)) {
		wait.Go(func() {
			for i := range work {
				w := windows[i]
				results[i].findings, results[i].dropped, results[i].err = d.reviewQualityWindow(ctx, w.prefix, w.source, w.docs, allowed, true)
			}
		})
	}
	wait.Wait()
	return collectQualityWindows(windows, results, skipped)
}

// collectQualityWindows 用途 保留半切返回的有效发现，续审只跳过整窗验收完成的请求。
// 参数 windows、results、skipped 为计划、对应回执和超长句位置。
// 返回值 含成功窗口回执的部分结果或最终合并结果，以及合并的错误。
func collectQualityWindows(windows []qualityWindow, results []qualityCallResult, skipped []QualityRange) (QualityReview, error) {
	review := QualityReview{Status: "complete"}
	var errs []error
	if len(skipped) > 0 {
		review.UnfinishedRanges = skipped
		errs = append(errs, fmt.Errorf("质量复核有 %d 处单句超出窗口长度，需核对原件", len(skipped)))
	}
	groups := make([][]QualityFinding, len(results))
	for i, result := range results {
		review.Dropped += result.dropped
		groups[i] = result.findings
		if result.err != nil {
			errs = append(errs, result.err)
			reason := ModelFailureMessage(result.err)
			if reason == "" {
				reason = "文字质量复核未完成"
			}
			for _, source := range windows[i].ranges {
				source.Reason, source.Retryable = reason, true
				review.UnfinishedRanges = append(review.UnfinishedRanges, source)
			}
		}
	}
	review.Findings = mergeQualityFindings(groups...)
	if len(errs) > 0 {
		review.Status = "partial"
		review.CompletedWindows = make(map[string]QualityWindowReceipt)
		for i, result := range results {
			if result.err == nil {
				review.CompletedWindows[windows[i].key] = QualityWindowReceipt{result.findings, result.dropped}
			}
		}
	}
	return review, errors.Join(errs...)
}

type qualityCallResult struct {
	findings []QualityFinding
	dropped  int
	err      error
}

// reviewQualityCall 用途 执行一次限定类别的质量模型调用。
// 参数 ctx、prefix、source、docs、allowed 为上下文、共享背景、本窗正文、原件和允许类别。
// 返回值 合法意见、被丢弃条数及调用错误。
func (d *DeepSeek) reviewQualityCall(ctx context.Context, prefix, source string, docs []Document,
	allowed map[string]bool,
) ([]QualityFinding, int, error) {
	input := completionInput{
		Model: d.config.Model, ReasoningEffort: qualityDefaultReasoningEffort, MaxTokens: 8192,
		Messages: []aiMessage{{Role: "system", Content: qualityWindowPrompt},
			{Role: "user", Content: prefix + "\n【本窗原文】\n" + source +
				"\n仅核验本窗，使用最短连续引文，按规定 JSON 交回可证实问题。"}},
		ResponseFormat: map[string]string{"type": "json_object"},
	}
	wire, err := stageCompletion(input, d.config.QualityRequest)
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

// reviewQualityWindow 用途 执行质量窗口并对截断回执按连续原文分半恢复。
// 参数 ctx、prefix、source、docs、allowed 为上下文、共享背景、本窗正文、原件和允许类别。
// 参数 retry 为是否允许对超时或不完整回包执行一次半切。
// 返回值 合并后有效意见、丢弃数以及未恢复窗口的错误。
func (d *DeepSeek) reviewQualityWindow(ctx context.Context, prefix, source string,
	docs []Document, allowed map[string]bool, retry bool,
) ([]QualityFinding, int, error) {
	callCtx, cancel := context.WithTimeout(ctx, qualityRequestTimeout)
	findings, dropped, err := d.reviewQualityCall(callCtx, prefix, source, docs, allowed)
	cancel()
	retryable := errors.Is(err, modelOutputLimit) || errors.Is(err, modelIncomplete) || IsReviewTimeout(err)
	if ctx.Err() != nil || !retry || !retryable || errors.Is(err, catalogUnavailable) {
		return findings, dropped, err
	}
	left, right := splitQualityWindow(source)
	if left == "" || right == "" {
		return findings, dropped, err
	}
	var halves [2]qualityCallResult
	var wait sync.WaitGroup
	for i, half := range [2]string{left, right} {
		wait.Go(func() {
			halves[i].findings, halves[i].dropped, halves[i].err =
				d.reviewQualityWindow(ctx, prefix, half, docs, allowed, false)
		})
	}
	wait.Wait()
	return append(halves[0].findings, halves[1].findings...),
		dropped + halves[0].dropped + halves[1].dropped, errors.Join(halves[0].err, halves[1].err)
}

// splitQualityWindow 用途 在完整原文记录边界半切已送审窗口。
// 参数 source 为带原件锚点的窗口文字。
// 返回值 有两个或更多连续记录时返回两半，否则为空。
func splitQualityWindow(source string) (string, string) {
	lines := strings.Split(strings.TrimSpace(source), "\n")
	if len(lines) < 2 {
		label, sentence, ok := strings.Cut(source, "] ")
		if !ok {
			return "", ""
		}
		// 单行可含多个完整句子。只在句末切，给两半保留同一原件出处。
		middle, boundary, distance := len(sentence)/2, 0, len(sentence)
		for i, ch := range sentence {
			end := i + utf8.RuneLen(ch)
			if end == len(sentence) || !strings.ContainsRune("。！？；!?;", ch) {
				continue
			}
			if gap := max(middle-end, end-middle); gap < distance {
				boundary, distance = end, gap
			}
		}
		if boundary == 0 {
			return "", ""
		}
		return label + "] " + sentence[:boundary], label + "] " + strings.TrimSpace(sentence[boundary:])
	}
	mid, size := 1, len(lines[0])
	for mid < len(lines)-1 && size < len(source)/2 {
		size += len(lines[mid]) + 1
		mid++
	}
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
		kind := strings.TrimSpace(rawFinding.Type)
		category := strings.TrimSpace(rawFinding.Category)
		if kind == "spelling_error" || kind == "typo" {
			category = "text"
		}
		if !allowed[category] {
			dropped++
			continue
		}
		message := strings.TrimSpace(rawFinding.Message)
		if message == "" || strings.TrimSpace(rawFinding.Location) == "文件名" {
			dropped++
			continue
		}
		severity := "advisory"
		if category == "classification" && (kind == "fact_conflict" || !materialQualityKind(kind)) &&
			strings.Contains(strings.ToLower(rawFinding.Severity), "defect") {
			severity = "defect"
		}
		wrong := strings.TrimSpace(rawFinding.Wrong)
		evidence := make([]Evidence, 0, len(rawFinding.Evidence))
		for _, ref := range rawFinding.Evidence {
			if strings.TrimSpace(ref.Location) == "文件名" {
				continue
			}
			if valid, ok := bindQualityEvidence(ref, docs, kind, wrong); ok {
				if kind == "typo" || kind == "spelling_error" {
					valid.HighlightSnippet = qualityWrongHighlight(valid.Quote, wrong)
				}
				evidence = append(evidence, valid)
			}
		}
		if len(evidence) == 0 || qualityPlaceholderComplaint(rawFinding, evidence) {
			dropped++
			continue
		}
		out.Findings = append(out.Findings, QualityFinding{
			Category: category, Type: kind, Severity: severity,
			Message: message, Wrong: wrong, Correct: strings.TrimSpace(rawFinding.Correct),
			Alternative: strings.TrimSpace(rawFinding.Alternative),
			Location:    strings.TrimSpace(rawFinding.Location), Evidence: evidence,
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

// mergeQualityFindings 用途 按原件及事实合并所有窗口，不在发布审核前截断。
// 参数 groups 为各次调用的合法意见。
// 返回值 保留首次顺序的合并意见。
func mergeQualityFindings(groups ...[]QualityFinding) []QualityFinding {
	seen := make(map[string]bool)
	var out []QualityFinding
	for _, group := range groups {
		for _, finding := range group {
			key := finding.ConclusionID()
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, finding)
		}
	}
	return out
}

type qualityWireFinding struct {
	Category    string     `json:"category"`
	Type        string     `json:"type"`
	Severity    string     `json:"severity"`
	Message     string     `json:"message"`
	Wrong       string     `json:"wrong"`
	Correct     string     `json:"correct"`
	Alternative string     `json:"alternative"`
	Location    string     `json:"location"`
	Evidence    []Evidence `json:"evidence"`
}

type qualityWireResponse struct {
	Findings []qualityWireFinding `json:"findings"`
}

// qualitySourceChunks 用途 取得按自然段组织的质量复核窗口。
// 参数 docs 为原件，maxLines 为可选段落数上限。
// 返回值 带文件名和物理位置的正文块。
func qualitySourceChunks(docs []Document, maxLines int) []string {
	chunks, _ := planQualitySourceChunks(docs, "", maxLines)
	var texts []string
	for _, chunk := range chunks {
		texts = append(texts, chunk.source)
	}
	return texts
}

// planQualitySourceChunks 用途 优先保持一节原文完整，保证每个窗口不超过 3500 字符。
// 参数 docs 为原件，objectID 为所属对象，maxLines 为可选段落数上限。
// 返回值 保留原始顺序和出处的窗口及无法按句切分的超长条目位置。
func planQualitySourceChunks(docs []Document, objectID string, maxLines int) ([]qualityWindow, []QualityRange) {
	type entry struct {
		text string
		ref  QualityRange
	}
	var chunks []qualityWindow
	var section []entry
	var window []string
	var skipped, ranges []QualityRange
	characters := 0
	flush := func() {
		if len(window) != 0 {
			chunks = append(chunks, qualityWindow{source: strings.Join(window, "\n"), ranges: ranges})
			ranges = nil
		}
		window, characters = nil, 0
	}
	flushSection := func() {
		size := 0
		for _, entry := range section {
			size += utf8.RuneCountInString(entry.text) + 1
		}
		if size <= maxQualityWindowChars+1 && characters+size > maxQualityWindowChars+1 {
			flush()
		}
		for _, entry := range section {
			length := utf8.RuneCountInString(entry.text) + 1
			if characters+length > maxQualityWindowChars+1 || maxLines > 0 && len(window) == maxLines {
				flush()
			}
			window = append(window, entry.text)
			n := len(ranges)
			if n > 0 && ranges[n-1].AttachmentID == entry.ref.AttachmentID && ranges[n-1].FileName == entry.ref.FileName && ranges[n-1].ScopeID == entry.ref.ScopeID {
				if ranges[n-1].Start != entry.ref.Start {
					ranges[n-1].End = entry.ref.Start
				}
			} else {
				ranges = append(ranges, entry.ref)
			}
			characters += length
		}
		section = nil
	}
	for _, doc := range docs {
		if doc.Kind != form && doc.Kind != report {
			continue
		}
		codes := semanticSectionCodes(doc)
		currentSection := ""
		for i, masked := range maskedLinesFor(doc) {
			line, text := doc.Lines[i], fieldText(masked)
			if text == "" || line.Matrix != nil || (doc.Kind == form && templateInstructionText(text)) {
				continue
			}
			if codes[i] != currentSection {
				flushSection()
				currentSection = codes[i]
			}
			label := fmt.Sprintf("[%s | %s] ", doc.FileName, line.Location)
			parts, missed := qualityParagraphParts(text, maxQualityWindowChars-utf8.RuneCountInString(label))
			ref := QualityRange{ObjectID: objectID, AttachmentID: doc.AttachmentID, FileName: doc.FileName, ScopeID: doc.ScopeID, Start: line.Location}
			if missed > 0 {
				ref.Reason = "单句超出文字质量复核窗口，请核对原件"
				skipped = append(skipped, ref)
			}
			for _, part := range parts {
				section = append(section, entry{label + part, ref})
			}
		}
		flushSection()
	}
	flush()
	return chunks, skipped
}

// qualityParagraphParts 用途 保存自然行和长段的完整句子，避免以字符截断语义。
// 参数 text、limit 为段落及扣除出处标签后的字符上限。
// 返回值 可发送片段及本身已超限的完整句子数。
func qualityParagraphParts(text string, limit int) ([]string, int) {
	var parts []string
	skipped := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if utf8.RuneCountInString(line) <= limit {
			parts = append(parts, line)
			continue
		}
		start := 0
		add := func(end int) {
			sentence := strings.TrimSpace(line[start:end])
			start = end
			if utf8.RuneCountInString(sentence) > limit {
				skipped++
			} else if sentence != "" {
				parts = append(parts, sentence)
			}
		}
		for i, ch := range line {
			if strings.ContainsRune("。！？；!?;", ch) {
				add(i + utf8.RuneLen(ch))
			}
		}
		if start < len(line) {
			add(len(line))
		}
	}
	return parts, skipped
}

// qualitySharedPrefix 用途 为同一个已确认对象的质量窗口建立可复用、不可引用的背景。
// 参数 object 为已完成配对的材料范围。
// 返回值 固定顺序的脱敏摘要和业务短文。材料归属不清时为空。
func qualitySharedPrefix(object semanticObject) string {
	if object.unresolved {
		return ""
	}
	summary := buildSemanticObjectSummary(object.documents)
	if summary == nil {
		return ""
	}
	base := *summary
	core := base.BusinessSummary
	base.BusinessSummary = ""
	raw, _ := json.Marshal(struct {
		ObjectSummary semanticObjectSummary `json:"object_summary"`
		SharedCore    string                `json:"shared_core,omitempty"`
	}{base, core})
	return "同对象共享背景，仅辅助理解术语。证据只能取自本窗原文。\n" + string(raw)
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
	return bindQualityEvidence(ref, docs, "", "")
}

// qualitySpanningEvidence 用途 在同一原件中回查唯一的连续跨行引文并绑定真实起点。
// 参数 ref 为已限定文件名的引文，docs 为同对象材料。
// 返回值 唯一命中的原件首段及是否成功，多个候选不猜测位置。
func qualitySpanningEvidence(ref Evidence, docs []Document) (Evidence, bool) {
	quote := comparable(ref.Quote)
	if utf8.RuneCountInString(quote) < 2 {
		return Evidence{}, false
	}
	var found Evidence
	for _, doc := range docs {
		if !qualityEvidenceSource(doc, ref) {
			continue
		}
		var text strings.Builder
		ends := make([]int, len(doc.Lines))
		for i, masked := range maskedLinesFor(doc) {
			line := doc.Lines[i]
			value := fieldText(masked)
			if line.Matrix != nil || line.Location == "" || doc.Kind == form && templateInstructionText(value) {
				text.WriteByte(0)
			} else {
				text.WriteString(comparable(value))
			}
			ends[i] = text.Len()
		}
		start := strings.Index(text.String(), quote)
		if start < 0 {
			continue
		}
		if found.Location != "" || start != strings.LastIndex(text.String(), quote) {
			return Evidence{}, false
		}
		index := slices.IndexFunc(ends, func(end int) bool { return end > start })
		found = doc.evidenceAt(doc.Lines[index].Location, strings.TrimSpace(ref.Quote))
		found.Kind = "text"
	}
	return found, found.Location != ""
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
