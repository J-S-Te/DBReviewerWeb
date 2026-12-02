package filingaudit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

// Usage 保存一次模型 HTTP 调用的状态和可核验计量。
// Reported 指供应商给出了可信的输入与输出总量，CacheReported 表示缓存细分也可用。
type Usage struct {
	Model, RequestID, Stage, Outcome  string
	FinishReason, Validation          string
	ReasoningEffort                   string
	HTTPStatus                        int
	DurationMS                        int64
	Reported, CacheReported           bool
	PromptTokens, CacheHitTokens      int64
	CacheMissTokens, CompletionTokens int64
	ReasoningTokens                   int64
	Trace                             *ModelCallTrace
}

// ModelCallTrace 将审核范围、实际 HTTP 调用和重试关联起来，只保存编号及摘要。
type ModelCallTrace struct {
	CallID        string   `json:"callId,omitempty"`
	ScopeKey      string   `json:"scopeKey,omitempty"`
	InputDigest   string   `json:"inputDigest,omitempty"`
	RuleGroup     string   `json:"ruleGroup,omitempty"`
	Window        int      `json:"window,omitempty"`
	WindowCount   int      `json:"windowCount,omitempty"`
	RuleIDs       []string `json:"ruleIds,omitempty"`
	Attempt       int      `json:"attempt,omitempty"`
	RetryReason   string   `json:"retryReason,omitempty"`
	MaxTokens     int      `json:"maxTokens,omitempty"`
	SlotWaitMS    int64    `json:"slotWaitMs,omitempty"`
	StartedUnixMS int64    `json:"startedUnixMs,omitempty"`
}

type usageContextKey uint8

const (
	usageObserverKey usageContextKey = iota
	usageStageKey
	usageTraceKey
	maxUsageTokens = 10_000_000
)

// WithUsageObserver 注册当前审核范围内的模型调用计量观察器。
// 参数 ctx 为审核上下文，observe 为接收调用元数据的同步回调。
// 返回值 携带观察器的上下文。
func WithUsageObserver(ctx context.Context, observe func(context.Context, Usage)) context.Context {
	return context.WithValue(ctx, usageObserverKey, observe)
}

// withUsageStage 标记当前模型调用所属的审核阶段。
// 参数 ctx 为审核上下文，stage 为逐件或汇总阶段。
// 返回值 携带阶段标识的上下文。
func withUsageStage(ctx context.Context, stage string) context.Context {
	return context.WithValue(ctx, usageStageKey, stage)
}

// withUsageAttempt 为本次实发请求记录首次请求摘要及当前重试原因。
// 参数 ctx、firstWire、attempt、reason、wait 分别为上下文、首次请求、序号增量、原因及排槽时长。
// 返回值 携带本次请求范围和尝试信息的上下文。
func withUsageAttempt(ctx context.Context, firstWire []byte, attempt int, reason string, wait time.Duration) context.Context {
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	if trace.ScopeKey == "" {
		trace.ScopeKey = usageDigest(firstWire)
	}
	trace.Attempt += attempt
	if reason != "" {
		trace.RetryReason = reason
	}
	trace.SlotWaitMS = wait.Milliseconds()
	return context.WithValue(ctx, usageTraceKey, trace)
}

// withUsageScope 将请求关联到稳定的审核范围或检查点键。
// 参数 ctx 为本次审核上下文，scope 为已有的审核范围摘要，reason 为本次调度原因。
// 返回值 带有范围和调度信息的上下文。
func withUsageScope(ctx context.Context, scope, reason string) context.Context {
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	trace.ScopeKey = scope
	if reason != "" {
		trace.RetryReason = reason
	}
	return context.WithValue(ctx, usageTraceKey, trace)
}

// withUsageImage 关联同一原图区域的视觉和 OCR 请求，不留下原图或位置明文。
// 参数 ctx、image、group 为当前上下文、送检区域与请求类别。
// 返回值 携带图像范围、规则及图像摘要的上下文。
func withUsageImage(ctx context.Context, image Image, group string) context.Context {
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	trace.InputDigest = usageDigest(image.Data)
	if trace.ScopeKey == "" {
		trace.ScopeKey, _ = fingerprint(image.RuleID, image.Location, trace.InputDigest)
	}
	trace.RuleGroup = group
	trace.RuleIDs = []string{image.RuleID}
	return context.WithValue(ctx, usageTraceKey, trace)
}

// usageDigest 生成请求或图像的日志关联摘要。
// 参数 payload 为请求或者图像的完整字节。
// 返回值 可记录的 SHA-256 十六进制摘要。
func usageDigest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// modelCallTrace 生成一次实际 HTTP 请求的独立标识并读取最终请求参数。
// 参数 ctx、wire、stage、started 为审核范围、实际请求、阶段和请求起点。
// 返回值 不含原文、原图或提示词的用量上下文。
func modelCallTrace(ctx context.Context, wire []byte, stage string, started time.Time) *ModelCallTrace {
	trace, _ := ctx.Value(usageTraceKey).(ModelCallTrace)
	trace.CallID = rand.Text()
	trace.StartedUnixMS = started.UnixMilli()
	if trace.Attempt == 0 {
		trace.Attempt = 1
	}
	if len(wire) != 0 {
		trace.InputDigest = usageDigest(wire)
	}
	if trace.ScopeKey == "" {
		trace.ScopeKey = trace.InputDigest
	}
	if stage != ObservingImages {
		readUsageRuleScope(wire, &trace)
	}
	return &trace
}

// readUsageRuleScope 从实际请求的结构化输入提取规则编号、组和额度。
// 参数 wire 为实际请求，trace 为记录这些非原文字段的目标。
// 返回值 无，输入不可读时保留先前已有的范围信息。
func readUsageRuleScope(wire []byte, trace *ModelCallTrace) {
	var request struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(wire, &request) != nil {
		return
	}
	for index := len(request.Messages) - 1; index >= 0; index-- {
		message := request.Messages[index]
		if message.Role != "user" {
			continue
		}
		content := usageTextInput(message.Content)
		if content == "" {
			return
		}
		var scope struct {
			Group  string `json:"ruleGroup"`
			Window struct {
				Number int `json:"number"`
				Total  int `json:"total"`
			} `json:"window"`
			Rules []struct {
				ID string `json:"ruleId"`
			} `json:"rules"`
		}
		if json.Unmarshal([]byte(content), &scope) != nil {
			return
		}
		trace.RuleGroup = usageRequestID(scope.Group)
		trace.Window, trace.WindowCount = scope.Window.Number, scope.Window.Total
		for _, rule := range scope.Rules {
			if HasRule(rule.ID) {
				trace.RuleIDs = append(trace.RuleIDs, rule.ID)
			}
		}
		return
	}
}

// usageTextInput 对照正文输入使用的两种封装读取结构化请求。
// 参数 raw 为 user 消息的 JSON 内容。
// 返回值 文本输入或空字符串，忽略原图及其他内容。
func usageTextInput(raw json.RawMessage) string {
	var content string
	if json.Unmarshal(raw, &content) == nil {
		return content
	}
	var parts []aiContent
	if json.Unmarshal(raw, &parts) == nil {
		for _, part := range parts {
			if part.Type == "text" {
				return part.Text
			}
		}
	}
	return ""
}

// usageRequestID 选取格式可控的供应商请求标识。
// 参数 candidates 为按优先顺序排列的响应 ID 和请求头标识。
// 返回值 第一项格式有效的标识，无有效项时为空。
func usageRequestID(candidates ...string) string {
	for _, candidate := range candidates {
		if len(candidate) == 0 || len(candidate) > 128 {
			continue
		}
		if strings.IndexFunc(candidate, func(char rune) bool {
			return !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' ||
				char >= '0' && char <= '9' || char == '-' || char == '_' || char == '.')
		}) < 0 {
			return candidate
		}
	}
	return ""
}

type deepSeekUsagePayload struct {
	PromptTokens      *int64          `json:"prompt_tokens"`
	CompletionTokens  *int64          `json:"completion_tokens"`
	CacheHitTokens    json.RawMessage `json:"prompt_cache_hit_tokens"`
	CacheMissTokens   json.RawMessage `json:"prompt_cache_miss_tokens"`
	PromptDetails     json.RawMessage `json:"prompt_tokens_details"`
	CompletionDetails json.RawMessage `json:"completion_tokens_details"`
}

// validUsageCount 检查供应商返回的计数是否存在且位于有界范围内。
// 参数 count 是可缺省的计数字段。
// 返回值 计数存在、非负且未超出当前统计上限时为真。
func validUsageCount(count *int64) bool {
	return count != nil && *count >= 0 && *count <= maxUsageTokens
}

// optionalUsageCount 用途 解析一项可选计量，隔离单项类型异常。
// 参数 raw 为单项 JSON。
// 返回值 合法计数或空值。
func optionalUsageCount(raw json.RawMessage) *int64 {
	var count *int64
	if json.Unmarshal(raw, &count) != nil || !validUsageCount(count) {
		return nil
	}
	return count
}

// readCounts 独立解码计量数据，保留可信总量及能够核对的缓存细分。
// 参数 raw 为响应中独立的 usage JSON 字段。
// 返回值 无，无效的计量不改变审核正文。
func (usage *Usage) readCounts(raw json.RawMessage) {
	var value deepSeekUsagePayload
	if json.Unmarshal(raw, &value) != nil ||
		!validUsageCount(value.PromptTokens) || !validUsageCount(value.CompletionTokens) {
		return
	}
	usage.Reported = true
	usage.PromptTokens, usage.CompletionTokens = *value.PromptTokens, *value.CompletionTokens
	var completion struct {
		Reasoning json.RawMessage `json:"reasoning_tokens"`
	}
	if json.Unmarshal(value.CompletionDetails, &completion) == nil {
		if count := optionalUsageCount(completion.Reasoning); count != nil && *count <= usage.CompletionTokens {
			usage.ReasoningTokens = *count
		}
	}
	usage.readCacheCounts(value)
}

// readCacheCounts 用途 读取可与输入总量核对的缓存拆分。
// 参数 value 为已确认总量的供应商计量负载。
// 返回值 无，缺失或无效的拆分继续标记未知。
func (usage *Usage) readCacheCounts(value deepSeekUsagePayload) {
	hit, miss := optionalUsageCount(value.CacheHitTokens), optionalUsageCount(value.CacheMissTokens)
	if hit != nil && miss != nil && *hit+*miss == usage.PromptTokens {
		usage.CacheReported, usage.CacheHitTokens, usage.CacheMissTokens = true, *hit, *miss
		return
	}
	var prompt struct {
		Cached json.RawMessage `json:"cached_tokens"`
	}
	if value.CacheHitTokens == nil && value.CacheMissTokens == nil &&
		json.Unmarshal(value.PromptDetails, &prompt) == nil {
		if hit := optionalUsageCount(prompt.Cached); hit != nil && *hit <= usage.PromptTokens {
			usage.CacheReported, usage.CacheHitTokens, usage.CacheMissTokens = true, *hit, usage.PromptTokens-*hit
		}
	}
}
