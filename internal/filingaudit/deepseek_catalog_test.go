package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type catalogTransport func(*http.Request) (*http.Response, error)

// RoundTrip 用途 在内存中模拟官方目录及推理端点，避免向外发送测试数据。
// 参数 req 为客户端实际生成的 HTTP 请求。
// 返回值 合成 HTTP 回执或测试指定的传输错误。
func (f catalogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// catalogResponse 用途 生成供模型客户端读取的模拟响应。
// 参数 status 为 HTTP 状态码，data 为响应正文。
// 返回值 具有可关闭响应体的 HTTP 响应。
func catalogResponse(status int, data string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(data))}
}

// TestFlashNameResolution 用途 验证同账号的文本与图像共享一次精确查名，且不会改写消息或用量名称。
// 参数 t 提供并发断言及隔离的模拟传输。
// 返回值 无。
func TestFlashNameResolution(t *testing.T) {
	t.Setenv("DEEPSEEK_BASE_URL", "")
	t.Setenv("DEEPSEEK_VISION_MODEL", "")
	t.Chdir("../..")
	d, err := LoadModel("config/filing-audit.deepseek.example.json", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	const name = "DeepSeek-V4.1-Flash"
	if d.config.Model != name || d.config.VisionModel != name || defaultDeepSeekConfig().Model != name {
		t.Fatal("默认模型及示例配置必须使用完整名称")
	}
	var gets, posts, images atomic.Int32
	d.client.Transport = catalogTransport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("请求未使用本通道凭据")
		}
		if req.Method == "GET" && req.URL.String() == "https://api.deepseek.com/models" {
			gets.Add(1)
			return catalogResponse(200, `{"data":[{"name":"DeepSeek-V4.1-Flash-Other","id":"different"},{"name":"DeepSeek-V4.1-Flash","id":"catalog-id"}]}`), nil
		}
		posts.Add(1)
		var payload completionInput
		if req.Method != "POST" || req.URL.String() != deepSeekEndpoint ||
			json.NewDecoder(req.Body).Decode(&payload) != nil || payload.Model != "catalog-id" {
			t.Error("未使用唯一匹配名称的动态 ID")
		}
		if len(payload.Messages) == 2 {
			raw, _ := json.Marshal(payload.Messages)
			if strings.Contains(string(raw), "data:image/png;base64,AQID") {
				images.Add(1)
			}
		} else if len(payload.Messages) != 1 || payload.Messages[0].Content != name {
			t.Error("正文中与模型同名的文本被改写")
		}
		return catalogResponse(200, `{"choices":[{"finish_reason":"stop","message":{"content":"{}"}}]}`), nil
	})
	checkFlashCalls(t, d)
	if gets.Load() != 1 || posts.Load() != 8 || images.Load() != 4 {
		t.Fatalf("目录、推理、图片请求计数异常 %d/%d/%d", gets.Load(), posts.Load(), images.Load())
	}
}

// checkFlashCalls 用途 模拟同一个客户端并发执行多次文本与图像核验。
// 参数 t 提供测试上下文，d 为使用内存传输的审核客户端。
// 返回值 无。
func checkFlashCalls(t *testing.T, d *ModelClient) {
	visual, err := d.targetVisionWire(targetVisionJob{image: Image{Data: []byte{1, 2, 3}, MIME: "image/png"}})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			stage := ReviewingMaterials
			body := []byte(`{"model":"DeepSeek-V4.1-Flash","messages":[{"role":"user","content":"DeepSeek-V4.1-Flash"}]}`)
			if i%2 == 1 {
				stage, body = ObservingImages, visual
			}
			var got Usage
			ctx := WithUsageObserver(withUsageStage(t.Context(), stage), func(_ context.Context, u Usage) { got = u })
			client := *d
			out, err := client.complete(ctx, body, nil)
			if err != nil || string(out) != "{}" || got.Model != "DeepSeek-V4.1-Flash" {
				t.Errorf("计量名称或回执错误 %s %v", got.Model, err)
			}
		})
	}
	wg.Wait()
}

// TestFlashCatalogRejectsInvalidResults 用途 目录查询失败或结果不唯一时停止推理，不回退且不泄露敏感内容。
// 参数 t 为模拟故障与请求计数的测试上下文。
// 返回值 无。
func TestFlashCatalogRejectsInvalidResults(t *testing.T) {
	for _, data := range []string{
		`{"data":[{"name":"other","id":"other"}]}`,
		`{"data":[{"name":"DeepSeek-V4.1-Flash","id":""}]}`,
		`{"data":[{"name":"DeepSeek-V4.1-Flash","id":"one"},{"name":"DeepSeek-V4.1-Flash","id":"two"}]}`,
		`not-json`, "unauthorized", "offline",
	} {
		d := newDeepSeek(defaultDeepSeekConfig(), "fixture")
		d.client.Transport = catalogTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodGet {
				t.Fatal("目录无有效匹配仍发起推理")
			}
			switch data {
			case "unauthorized":
				return catalogResponse(401, "secret-fixture"), nil
			case "offline":
				return nil, errors.New("secret-fixture")
			}
			return catalogResponse(200, data), nil
		})
		_, err := d.complete(t.Context(), []byte(`{"model":"DeepSeek-V4.1-Flash","messages":[]}`), nil)
		if err == nil || ModelFailureMessage(err) == "" || strings.Contains(err.Error(), "fixture") {
			t.Fatalf("未返回安全的目录错误 %v", err)
		}
	}
}

// TestFlashRoutes 用途 核对独立路由的鉴权及模型目录缓存隔离。
// 参数 t 提供模拟的双通道密钥和模型回执。
// 返回值 无。
func TestFlashRoutes(t *testing.T) {
	t.Setenv("REVIEW_TEXT_API_KEY", "alpha")
	t.Setenv("REVIEW_VISION_API_KEY", "beta")
	text := ModelEndpoint{Provider: "deepseek", BaseURL: "https://api.deepseek.com/v1", Model: "DeepSeek-V4.1-Flash"}
	vision := text
	cfg := defaultDeepSeekConfig()
	cfg.Text, cfg.Vision = &text, &vision
	d, err := routedModel(deepSeekFile{DeepSeekConfig: cfg})
	if err != nil {
		t.Fatal(err)
	}
	var gets int
	d.client.Transport = catalogTransport(func(r *http.Request) (*http.Response, error) {
		id := "id-" + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if r.Method == "GET" {
			gets++
			return catalogResponse(200, `{"data":[{"name":"DeepSeek-V4.1-Flash","id":"`+id+`"}]}`), nil
		}
		var payload completionInput
		if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Model != id {
			t.Error("通道混用了目录 ID")
		}
		return catalogResponse(200, `{"choices":[{"finish_reason":"stop","message":{"content":"{}"}}]}`), nil
	})
	for _, stage := range []string{ReviewingMaterials, ObservingImages, SummarizingReview} {
		if _, err := d.complete(withUsageStage(t.Context(), stage), []byte(`{"messages":[]}`), nil); err != nil {
			t.Fatal(err)
		}
	}
	if gets != 2 {
		t.Fatalf("双通道查询了 %d 次目录", gets)
	}
}

// TestFlashEndpointScope 用途 验证官方通道只接受指定全名，第三方网关不查询官方目录。
// 参数 t 提供隔离环境变量和本地配置文件。
// 返回值 无。
func TestFlashEndpointScope(t *testing.T) {
	t.Chdir("../..")
	const path = "config/filing-audit.deepseek.example.json"
	t.Setenv("DEEPSEEK_BASE_URL", "https://api.deepseek.com:443/v1")
	t.Setenv("DEEPSEEK_VISION_MODEL", "other-vision")
	if _, err := LoadModel(path, "fixture"); err == nil {
		t.Fatal("官方单通道未拦截错误的视觉模型覆盖")
	}
	t.Setenv("DEEPSEEK_VISION_MODEL", "off")
	d, err := LoadModel(path, "fixture")
	if err != nil || d.VisionDiagnostic() == "" {
		t.Fatal("未保留视觉关闭设置")
	}
	t.Setenv("DEEPSEEK_BASE_URL", "https://api.deepseek.com.example.invalid/v1")
	t.Setenv("DEEPSEEK_VISION_MODEL", "other-vision")
	d, err = LoadModel(path, "fixture")
	if err != nil || d.config.VisionModel != "other-vision" {
		t.Fatal("兼容网关应允许独立模型配置")
	}
	d.client.Transport = catalogTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.Host != "api.deepseek.com.example.invalid" {
			t.Fatal("第三方网关密钥不得向官方端点发送")
		}
		var input completionInput
		if json.NewDecoder(r.Body).Decode(&input) != nil || input.Model != "DeepSeek-V4.1-Flash" {
			t.Fatal("兼容网关模型名未原样发送")
		}
		return catalogResponse(200, `{"choices":[{"finish_reason":"stop","message":{"content":"{}"}}]}`), nil
	})
	if _, err := d.complete(t.Context(), []byte(`{"model":"DeepSeek-V4.1-Flash","messages":[]}`), nil); err != nil {
		t.Fatal(err)
	}
}

// TestFlashBudgetDenied 用途 验证请求预算耗尽时不查询模型列表，避免未授权出网。
// 参数 t 为模拟预算拒绝和网络请求的测试上下文。
// 返回值 无。
func TestFlashBudgetDenied(t *testing.T) {
	d := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	d.client.Transport = catalogTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("请求预算用尽仍然出网")
		return nil, nil
	})
	ctx := WithModelRequestGate(t.Context(), func(context.Context, int64) error { return ErrModelBatchBudget })
	if _, err := d.complete(ctx, []byte(`{"model":"DeepSeek-V4.1-Flash","messages":[]}`), nil); !errors.Is(err, ErrModelBatchBudget) {
		t.Fatalf("预算拒绝未生效 %v", err)
	}
}
