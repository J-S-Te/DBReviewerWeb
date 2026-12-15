package filingaudit

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestFilingModelSmoke 用途 验证合成探针只发两次请求、检查图内编号且不因失败重试。
// 参数 t 为纯内存模型回执及调用计数的测试环境。
// 返回值 无。
func TestFilingModelSmoke(t *testing.T) {
	for _, tc := range []struct {
		answer  string
		status  int
		success bool
	}{
		{"FW-8264", 200, true}, {"FW-1234", 200, false}, {"", 429, false},
	} {
		cfg := defaultDeepSeekConfig()
		cfg.VisionModel = cfg.Model
		d := newDeepSeek(cfg, "test").WithDefaultSemanticBundles()
		var posts int
		d.client.Transport = catalogTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method == "GET" {
				return catalogResponse(200, `{"data":[{"name":"DeepSeek-V4.1-Flash","id":"current"}]}`), nil
			}
			posts++
			var payload struct {
				Model    string
				Messages json.RawMessage
			}
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Model != "current" {
				t.Fatal("探针没有使用动态解析的模型 ID")
			}
			answer := "41"
			if posts == 2 {
				msgs := string(payload.Messages)
				if strings.Contains(msgs, "FW-8264") || !strings.Contains(msgs, "data:image/png;base64,") {
					t.Error("设备编号必须仅存在于图内")
				}
				answer = tc.answer
				if tc.status != 200 {
					return catalogResponse(tc.status, ""), nil
				}
			}
			return catalogResponse(200, `{"choices":[{"finish_reason":"stop","message":{"content":"`+answer+`"}}]}`), nil
		})
		err := d.VerifyFilingModelChannels(t.Context())
		if posts != 2 || tc.success != (err == nil) {
			t.Errorf("合成核验不符 %d %v", posts, err)
		}
	}
}
