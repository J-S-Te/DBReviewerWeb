package precheck

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestStageDetailRoutesRemoved 用途 确保浏览器不能再请求预审节点明细和 AI 调用正文。
// 参数 t 为路由回归测试上下文。
// 返回值 无，接口仍注册时失败。
func TestStageDetailRoutesRemoved(t *testing.T) {
	mux := http.NewServeMux()
	(&Service{}).Register(mux)
	for _, path := range []string{
		"/api/v1/filings/filing/prechecks/latest/stage-detail?stage=deepseek",
		"/api/v1/filings/filing/prechecks/latest/stage-detail/call-1?stage=deepseek",
	} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != http.StatusNotFound {
			t.Fatalf("%s 仍可访问，返回 %d", path, response.Code)
		}
	}
}
