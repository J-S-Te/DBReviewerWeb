package filingaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
)

// TestDeepSeekReviewRetriesTruncatedCompletion 验证截断重试仅调整两个模型参数。
// 参数 t 提供隔离的模型端点和逐次用量断言。
// 返回值 无。
func TestDeepSeekReviewRetriesTruncatedCompletion(t *testing.T) {
	const initial = `{"model":"deepseek-flash","reasoning_effort":"max","max_tokens":16384,` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"材料证据"}]}],` +
		`"response_format":{"type":"json_object"},"extra":9007199254740993}`
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := attempts.Add(1)
		var got, want map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := json.Unmarshal([]byte(initial), &want); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		finish, content := "length", "截断的内容"
		if attempt == 2 {
			want["reasoning_effort"], want["max_tokens"] = []byte(`"high"`), []byte("24576")
			finish, content = "stop", "完整的结论"
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("第 %d 次请求内容 = %s，期望 %s", attempt, got, want)
		}
		fmt.Fprintf(w, `{"id":"attempt-%d","choices":[{"finish_reason":%q,`+
			`"message":{"content":%q}}],"usage":{"prompt_tokens":8,"completion_tokens":%d}}`,
			attempt, finish, content, attempt)
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.ReasoningEffort = "max"
	model := newDeepSeek(config, "synthetic-key")
	model.endpoint = server.URL
	var usage []Usage
	ctx := WithUsageObserver(t.Context(), func(_ context.Context, value Usage) {
		usage = append(usage, value)
	})
	var guardCalls int
	ctx = withReviewRequestGuard(ctx, func(context.Context) error {
		guardCalls++
		if len(usage) != 1 || attempts.Load() != 1 {
			t.Errorf("重试检查的调用时机异常，HTTP 次数 %d，用量记录数 %d", attempts.Load(), len(usage))
		}
		return nil
	})
	body := []byte(initial)
	got, err := model.completeReview(withUsageStage(ctx, ReviewingMaterials), body)
	if err != nil || string(got) != "完整的结论" || attempts.Load() != 2 {
		t.Fatalf("调用次数 = %d，结果 = %q，错误 = %v", attempts.Load(), got, err)
	}
	if !bytes.Equal(body, []byte(initial)) || model.config != config {
		t.Fatal("重试修改了原始请求或共享配置")
	}
	if guardCalls != 1 {
		t.Fatalf("重试检查调用次数 = %d，期望 1", guardCalls)
	}
	want := []Usage{
		{Model: "deepseek-flash", RequestID: "attempt-1", Stage: ReviewingMaterials,
			Outcome: "incomplete_response", Reported: true, PromptTokens: 8, CompletionTokens: 1},
		{Model: "deepseek-flash", RequestID: "attempt-2", Stage: ReviewingMaterials,
			Outcome: "success", Reported: true, PromptTokens: 8, CompletionTokens: 2},
	}
	if !reflect.DeepEqual(usage, want) {
		t.Fatalf("逐次用量 = %+v，期望 %+v", usage, want)
	}
}

// TestDeepSeekReviewRetryStops 验证重试次数、任务检查和其他响应错误的边界。
// 参数 t 提供独立模拟端点和调用计数断言。
// 返回值 无。
func TestDeepSeekReviewRetryStops(t *testing.T) {
	guardErr := errors.New("审核任务已失效")
	for _, row := range []struct {
		name, finish     string
		status           int
		guardErr         error
		wantErr          error
		attempts, guards int32
	}{
		{"再次截断", "length", http.StatusOK, nil, errDeepSeekCompletionLength, 2, 1},
		{"任务检查中断", "length", http.StatusOK, guardErr, guardErr, 1, 1},
		{"内容过滤", "content_filter", http.StatusOK, nil, nil, 1, 0},
		{"接口错误", "length", http.StatusBadGateway, nil, nil, 1, 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				attempts.Add(1)
				w.WriteHeader(row.status)
				fmt.Fprintf(w, `{"choices":[{"finish_reason":%q,"message":{"content":"{"}}]}`, row.finish)
			}))
			defer server.Close()
			model := newDeepSeek(defaultDeepSeekConfig(), "synthetic-key")
			model.endpoint = server.URL
			var guards int32
			ctx := withReviewRequestGuard(t.Context(), func(context.Context) error {
				guards++
				return row.guardErr
			})
			body := []byte(`{"reasoning_effort":"high","max_tokens":16384}`)
			got, err := model.completeReview(ctx, body)
			if got != nil || err == nil || row.wantErr != nil && !errors.Is(err, row.wantErr) {
				t.Fatalf("返回值 = %q, %v，期望错误 %v", got, err, row.wantErr)
			}
			if attempts.Load() != row.attempts || guards != row.guards {
				t.Fatalf("HTTP/检查次数 = %d/%d，期望 %d/%d", attempts.Load(), guards, row.attempts, row.guards)
			}
		})
	}
}

// TestDeepSeekReviewRetryRespectsCancellation 验证首次返回后取消能够阻止重试。
// 参数 t 提供可取消上下文和隔离的模型端点。
// 返回值 无。
func TestDeepSeekReviewRetryRespectsCancellation(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":"截断"}}]}`)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "synthetic-key")
	model.endpoint = server.URL
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx = WithUsageObserver(ctx, func(context.Context, Usage) { cancel() })
	ctx = withReviewRequestGuard(ctx, func(context.Context) error {
		t.Error("任务取消后进入了重试检查")
		return nil
	})
	body := []byte(`{"reasoning_effort":"high","max_tokens":16384}`)
	if got, err := model.completeReview(ctx, body); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("返回值 = %q, %v，期望取消错误", got, err)
	}
	if attempts.Load() != 1 {
		t.Fatalf("HTTP 次数 = %d，期望 1", attempts.Load())
	}
}

// TestDeepSeekReviewRetryCapsTokenBudget 验证重试预算遵守配置支持的长度上限。
// 参数 t 提供接近上限及已经到达上限的请求。
// 返回值 无。
func TestDeepSeekReviewRetryCapsTokenBudget(t *testing.T) {
	for _, row := range []struct{ initial, want string }{
		{`{"max_tokens":391000,"reasoning_effort":"high"}`, `{"max_tokens":393216,"reasoning_effort":"low"}`},
		{`{"max_tokens":4096,"reasoning_effort":"low"}`, `{"max_tokens":6144,"reasoning_effort":"low"}`},
		{`{"max_tokens":393216,"reasoning_effort":"none"}`, ""},
	} {
		if got := string(retryReviewBody([]byte(row.initial))); got != row.want {
			t.Errorf("初始参数 %s 得到 %s，期望 %s", row.initial, got, row.want)
		}
	}
}
