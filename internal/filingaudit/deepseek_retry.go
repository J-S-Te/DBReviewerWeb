package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
)

const (
	maxDeepSeekCompletionTokens      = 393216
	deepSeekInvalidCompletionMessage = "DeepSeek 返回未完整结论或响应格式无效"
)

var errDeepSeekCompletionLength = errors.New(deepSeekInvalidCompletionMessage)

type reviewRequestGuardKey struct{}

// withReviewRequestGuard 用途 注册再次调用模型前的审核任务检查。
// 参数 ctx 为审核任务上下文，guard 在发送重试请求前检查任务状态。
// 返回值 携带重试检查的审核上下文。
func withReviewRequestGuard(ctx context.Context, guard func(context.Context) error) context.Context {
	return context.WithValue(ctx, reviewRequestGuardKey{}, guard)
}

// completeReview 用途 在模型因达到输出上限截断时调整推理预算并重试一次。
// 参数 ctx 为审核上下文，body 为保持原样的首次调用 JSON 请求。
// 返回值 模型完整正文，或调用、取消及重试检查错误。
func (d *DeepSeek) completeReview(ctx context.Context, body []byte) ([]byte, error) {
	result, err := d.complete(ctx, body)
	if !errors.Is(err, errDeepSeekCompletionLength) {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	retryBody := retryReviewBody(body)
	if retryBody == nil {
		return nil, err
	}
	if guard, _ := ctx.Value(reviewRequestGuardKey{}).(func(context.Context) error); guard != nil {
		if err := guard(ctx); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return d.complete(ctx, retryBody)
}

// retryReviewBody 用途 在可用范围内降低推理档位并增加一次输出预算。
// 参数 body 为已发送的 JSON 请求，材料证据和其余选项保持原语义。
// 返回值 调整后的请求，原请求无法解析或参数无可调整时返回空。
func retryReviewBody(body []byte) []byte {
	var fields map[string]json.RawMessage
	var tokens int
	var effort string
	if json.Unmarshal(body, &fields) != nil ||
		json.Unmarshal(fields["max_tokens"], &tokens) != nil ||
		json.Unmarshal(fields["reasoning_effort"], &effort) != nil ||
		tokens <= 0 || tokens > maxDeepSeekCompletionTokens {
		return nil
	}
	switch effort {
	case "max":
		fields["reasoning_effort"] = json.RawMessage(`"high"`)
	case "high":
		fields["reasoning_effort"] = json.RawMessage(`"low"`)
	}
	// 兼顾小预算与大预算，至多增加原预算的一半和 8192 个 token。
	adjusted := min(tokens+min(tokens/2, 8192), maxDeepSeekCompletionTokens)
	if adjusted == tokens && effort != "max" && effort != "high" {
		return nil
	}
	fields["max_tokens"] = json.RawMessage(strconv.Itoa(adjusted))
	retryBody, _ := json.Marshal(fields)
	return retryBody
}
