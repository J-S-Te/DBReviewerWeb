package app

import (
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// TestAIReviewAssets 用途：审核发布只开放固定产物，不暴露凭据及源码。
// 参数：t 为测试环境。
// 返回值：无，静态路径或浏览器安全策略偏差时失败。
func TestAIReviewAssets(t *testing.T) {
	mux := http.NewServeMux()
	RegisterAIReview(mux, fstest.MapFS{
		"integrated.html":     {Data: []byte("review-page")},
		"review-platform.mjs": {Data: []byte("export const ok=true")},
		"review-evidence.mjs": {Data: []byte("export const evidence=true")},
		"styles.css":          {Data: []byte("body{}")},
		"secret.env":          {Data: []byte("private")},
	})
	for _, item := range []struct {
		path   string
		status int
	}{{"/review/", 200}, {"/review/review-platform.mjs", 200}, {"/review/review-evidence.mjs", 200},
		{"/review/styles.css", 200}, {"/review/secret.env", 404}, {"/review/AGENTS.md", 404},
		{"/review/auth.js", 404}, {"/review/assets/signin-base.webp", 503}} {
		r := httptest.NewRequest("GET", item.path, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != item.status {
			t.Errorf("%s %d", item.path, w.Code)
		}
		if item.status == 200 && (w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Header().Get("Content-Security-Policy"), "unsafe-inline")) {
			t.Error("静态策略未收紧")
		}
		if item.path == "/review/review-evidence.mjs" {
			mediaType, _, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
			if err != nil || (mediaType != "text/javascript" && mediaType != "application/javascript") {
				t.Errorf("证据模块需要以 JavaScript 响应，实际为 %q", w.Header().Get("Content-Type"))
			}
			if w.Body.String() != "export const evidence=true" {
				t.Error("证据模块响应体不是静态文件内容")
			}
		}
	}
}

// TestAIReviewMissingAssets 用途 验证发布包缺少页面依赖时提示服务暂不可用，未开放的路径仍返回找不到。
// 参数 t 为内存文件系统和 HTTP 路由的测试上下文。
// 返回值 无，缺失资源与非白名单路径的状态混淆或错误提示缺失时失败。
func TestAIReviewMissingAssets(t *testing.T) {
	mux := http.NewServeMux()
	RegisterAIReview(mux, fstest.MapFS{
		"integrated.html": {Data: []byte("review-page")},
		"private.css":     {Data: []byte("not public")},
	})
	for _, asset := range []string{"styles.css", "review-platform.mjs", "review-evidence.mjs", "private.css"} {
		req := httptest.NewRequest(http.MethodGet, "/review/"+asset, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if asset == "private.css" {
			if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "not public") {
				t.Errorf("%s 不在发布白名单中，应返回 404，得到 %d", asset, w.Code)
			}
			continue
		}
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "审核前端尚未发布") {
			t.Errorf("缺少 %s 时应提示审核前端尚未发布，得到 %d %q", asset, w.Code, w.Body.String())
		}
	}
}
