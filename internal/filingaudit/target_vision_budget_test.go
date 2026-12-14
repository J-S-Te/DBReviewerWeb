package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// topologyBudgetServer 用途 用回环服务逐次核对模型请求的实际输出额度。
// 参数 t 为测试上下文，want 为依次预期的额度，first 和 second 为两次响应的结束原因。
// 返回值 仅在本测试中使用的回环服务地址。
func topologyBudgetServer(t *testing.T, want []int, first, second string) string {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index := int(calls.Add(1)) - 1
		var request struct {
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil ||
			index >= len(want) || request.MaxTokens != want[index] {
			t.Errorf("第 %d 次输出预算为 %d，预期 %v，错误 %v", index+1, request.MaxTokens, want, err)
		}
		finish := first
		if index > 0 {
			finish = second
		}
		// 即使截断的正文恰好是合法 JSON，也必须等完整响应再验收。
		body := `{"devices":[{"name":"工单接口服务器","count":0,"explicit_count":false}]}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": finish, "message": map[string]string{"content": body},
		}}})
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() {
		if int(calls.Load()) != len(want) {
			t.Errorf("实际请求 %d 次，预期额度 %v", calls.Load(), want)
		}
	})
	return server.URL
}

// TestTopologyVisionOutputRecovery 用途 验证拓扑图截断后仅扩大一次预算，仍须取得可信图文依据。
// 参数 t 为合成图文及本地回环服务的测试上下文。
// 返回值 无，错误接受截断正文、丢失有效回执或重试越界时失败。
func TestTopologyVisionOutputRecovery(t *testing.T) {
	for _, test := range []struct {
		name, config, first, second string
		want                        []int
		recovered, cloud, denyRetry bool
	}{
		{name: "默认预算恢复", config: "{}", first: "length",
			second: "stop", want: []int{4096, 8192}, recovered: true},
		{name: "自定义预算再次截断", config: `{"topology_max_tokens":3000}`,
			first: "length", second: "length", want: []int{3000, 6000}},
		{name: "重试不超过上限", config: `{"topology_max_tokens":6000}`,
			first: "length", second: "stop", want: []int{6000, 8192}, recovered: true},
		{name: "遵守重试额度", config: `{"retry_max_tokens":5000}`,
			first: "length", second: "stop", want: []int{4096, 5000}, recovered: true},
		{name: "重试额度无法提高", config: `{"retry_max_tokens":4096}`,
			first: "length", want: []int{4096}},
		{name: "已达上限", config: `{"topology_max_tokens":8192}`, first: "length", want: []int{8192}},
		{name: "过滤不重试", config: "{}", first: "content_filter", want: []int{4096}},
		{name: "云证明保持原额度", config: "{}", first: "length", want: []int{256}, cloud: true},
		{name: "无剩余名额", config: "{}", first: "length", want: []int{4096}, denyRetry: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			config, err := readDeepSeekConfig(strings.NewReader(test.config))
			if err != nil {
				t.Fatal(err)
			}
			model := newDeepSeek(config.DeepSeekConfig, "fixture").WithDefaultSemanticBundles()
			job := topologyReceiptFixture("业务应用区部署工单接口服务器。")
			if test.cloud {
				job.image = Image{RuleID: "filing_certificate", CertificateTechnology: "cloud",
					MIME: "image/png", Data: []byte("fixture")}
			}
			model.endpoint = topologyBudgetServer(t, test.want, test.first, test.second)
			ctx := WithTargetImageAuthorization(t.Context())
			var reservations int
			ctx = WithModelRequestGate(ctx, func(context.Context, int64) error {
				reservations++
				if test.denyRetry && reservations > 1 {
					return ErrModelBatchBudget
				}
				return nil
			})
			var usage []Usage
			ctx = WithUsageObserver(ctx, func(_ context.Context, u Usage) { usage = append(usage, u) })
			out, err := model.runTargetVision(ctx, job, nil)
			if err != nil || len(usage) != len(test.want) {
				t.Fatalf("记账 %d 次，预期 %v，错误 %v", len(usage), test.want, err)
			}
			if test.denyRetry && reservations != 2 {
				t.Fatalf("重试未重新申请额度，预留 %d 次", reservations)
			}
			if len(usage) == 2 && (usage[1].Trace.Attempt != 2 || usage[1].Trace.RetryReason != "output_limit" ||
				usage[1].Trace.ScopeKey != usage[0].Trace.ScopeKey || usage[1].Content != nil) {
				t.Fatal("重试须关联同图并隐藏内容")
			}
			checked := slices.ContainsFunc(out.details, func(c AuditSubcheck) bool {
				return c.Key == topologyAssetIdentityField && c.Status == "checked" && len(c.Evidence) == 2
			})
			if checked != test.recovered || !checked && (out.failure == "" || out.Status != "" || len(out.details) > 0) {
				t.Fatalf("回执与完整响应不符，已核=%t，失败原因=%q", checked, out.failure)
			}
		})
	}
}

// TestTopologyVisionBudgetBounds 用途 防止拓扑输出配置超出支持的预算范围。
// 参数 t 为本地配置解析测试上下文。
// 返回值 无，非法预算被接受时失败。
func TestTopologyVisionBudgetBounds(t *testing.T) {
	for _, raw := range []string{`{"topology_max_tokens":2047}`, `{"topology_max_tokens":8193}`} {
		if _, err := readDeepSeekConfig(strings.NewReader(raw)); err == nil {
			t.Errorf("接受非法预算 %s", raw)
		}
	}
}
