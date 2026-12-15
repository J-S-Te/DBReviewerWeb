package filingaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// TestModelRoutes 用途 验证语义和图像访问独立端点与凭据，共用回执校验且不发送不支持的参数。
// 参数 t 为本地模拟服务测试。
// 返回值 无，路由、协议或计量不符时报错。
func TestModelRoutes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("请求格式错误")
		}
		route := "text"
		if r.URL.Path == "/vision/v1/chat/completions" {
			route = "vision"
		}
		if r.URL.Path != "/"+route+"/v1/chat/completions" || body["model"] != "custom/"+route || r.Header.Get("Authorization") != "Bearer "+route+"-test-key" {
			t.Error("模型或凭据串用")
		}
		if body["thinking"] != nil || body["reasoning_effort"] != nil || body["seed"] != nil || body["response_format"] != nil {
			t.Error("发送了非约定字段")
		}
		if route == "vision" && (!strings.Contains(fmt.Sprint(body["messages"]), "image_url") || body["max_tokens"] != nil || body["max_completion_tokens"] != float64(4096)) {
			t.Error("图像内容或预算不符")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":2,"prompt_tokens_details":{"cached_tokens":8}}}`)
	}))
	defer server.Close()
	t.Setenv("REVIEW_TEXT_API_KEY", "text-test-key")
	t.Setenv("REVIEW_VISION_API_KEY", "vision-test-key")
	t.Setenv("DEEPSEEK_BASE_URL", "https://unused.invalid")
	file := filepath.Join(t.TempDir(), "model.json")
	config := fmt.Sprintf(`{"text":{"provider":"openai-compatible","base_url":"%[1]s/text/v1","model":"custom/text"},"vision":{"provider":"openai-compatible","base_url":"%[1]s/vision/v1/chat/completions","model":"custom/vision","token_field":"max_completion_tokens"},"include_images":true}`, server.URL)
	if err := os.WriteFile(file, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	client, err := LoadModel(file, "unrelated-key")
	if err != nil {
		t.Fatal(err)
	}
	client = client.WithDefaultSemanticBundles()
	if !client.TargetVisionEnabled() {
		t.Fatal(client.VisionDiagnostic())
	}
	for _, stage := range []string{ReviewingMaterials, ObservingImages, SummarizingReview} {
		expected := "custom/text"
		content := `"hello"`
		if stage == ObservingImages {
			expected = "custom/vision"
			content = `[{"type":"image_url","image_url":{"url":"data:image/png;base64,AA=="}}]`
		}
		var got Usage
		ctx := WithUsageObserver(withUsageStage(t.Context(), stage), func(_ context.Context, u Usage) { got = u })
		wire := fmt.Sprintf(`{"model":"old","messages":[{"role":"user","content":%s}],"thinking":{"type":"enabled"},"reasoning_effort":"high","max_tokens":4096,"response_format":{"type":"json_object"}}`, content)
		out, err := client.complete(ctx, []byte(wire), nil)
		if err != nil || string(out) != "{}" || got.Model != expected || got.CacheHitTokens != 8 {
			t.Fatalf("阶段 %s 返回或计量不符 %v %s %d", stage, err, got.Model, got.CacheHitTokens)
		}
	}
	old := client.Profile()
	if err := os.WriteFile(file, []byte(strings.Replace(config, "/vision/v1", "/other/v1", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := LoadModel(file, "")
	if err != nil || changed.WithDefaultSemanticBundles().Profile() == old {
		t.Fatal("端点切换未隔离档案")
	}
	t.Setenv("REVIEW_VISION_API_KEY", "")
	if _, err := LoadModel(file, ""); err == nil {
		t.Fatal("不同端点不得借用文本密钥")
	}
}

// TestModelConfigSafety 用途 拒绝非回环明文地址、凭据混入、未知协议及隐式模型回退。
// 参数 t 为测试上下文。
// 返回值 无，危险配置加载成功则失败。
func TestModelConfigSafety(t *testing.T) {
	t.Setenv("REVIEW_TEXT_API_KEY", "text-test-key")
	file := filepath.Join(t.TempDir(), "model.json")
	for _, text := range []string{
		`{"provider":"other","base_url":"https://example.invalid","model":"llm"}`,
		`{"provider":"openai-compatible","base_url":"http://example.invalid","model":"llm"}`,
		`{"provider":"openai-compatible","base_url":"https://user:pass@example.invalid","model":"llm"}`,
		`{"provider":"openai-compatible","base_url":"https://example.invalid?token=secret","model":"llm"}`,
		`{"provider":"openai-compatible","base_url":"https://example.invalid"}`,
	} {
		if err := os.WriteFile(file, []byte(`{"text":`+text+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadModel(file, ""); err == nil {
			t.Error("未拒绝错误配置")
		}
	}
}

// TestRoutedVisualRedaction 用途 验证真实视觉请求装配中无授权、脱敏失败均不外发，兼容端点只收到处理后的图像。
// 参数 t 为本机回环测试。
// 返回值 无，视觉处理顺序、格式或调用次数错误时失败。
func TestRoutedVisualRedaction(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, err := io.ReadAll(r.Body)
		text := string(raw)
		if err != nil || !strings.Contains(text, "data:image/png;base64,c2FmZQ==") || strings.Contains(text, "Zml4dHVyZQ==") || strings.Contains(text, `"detail":"original"`) || r.Header.Get("Authorization") != "Bearer private-vision-test" {
			t.Error("未正确隔离视觉输入")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"{\"devices\":[{\"name\":\"应用服务器\"}]}"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()
	t.Setenv("REVIEW_TEXT_API_KEY", "private-text-test")
	t.Setenv("REVIEW_VISION_API_KEY", "private-vision-test")
	file := filepath.Join(t.TempDir(), "config.json")
	raw := fmt.Sprintf(`{"text":{"provider":"deepseek","model":"text","base_url":"%[1]s/text"},"vision":{"provider":"openai-compatible","model":"vision","base_url":"%[1]s/vision"},"include_images":true}`, server.URL)
	if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	client, err := LoadModel(file, "")
	if err != nil {
		t.Fatal(err)
	}
	job := topologyReceiptFixture("部署应用服务器。")
	auth := WithTargetImageAuthorization(t.Context())
	client = client.WithDefaultSemanticBundles().WithImageRedaction(func(context.Context, []byte) ([]byte, int, error) { return nil, 0, modelUnavailable })
	if _, err := client.runTargetVision(auth, job, nil); err != nil || calls.Load() != 0 {
		t.Fatal("脱敏失败不应发送")
	}
	client = client.WithImageRedaction(func(context.Context, []byte) ([]byte, int, error) { return []byte("safe"), 1, nil })
	if _, err := client.runTargetVision(t.Context(), job, nil); err != nil || calls.Load() != 0 {
		t.Fatal("未授权不应发送")
	}
	if _, err := client.runTargetVision(auth, job, nil); err != nil || calls.Load() != 1 {
		t.Fatalf("目标图请求异常 %v", err)
	}
}
