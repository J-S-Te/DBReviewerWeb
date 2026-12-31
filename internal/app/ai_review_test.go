package app

import (
	"bytes"
	"compress/gzip"
	"io"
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
		"styles.css":          {Data: []byte("body{}")},
		"secret.env":          {Data: []byte("private")},
	})
	for _, item := range []struct {
		path   string
		status int
	}{{"/review/", 200}, {"/review/review-platform.mjs", 200}, {"/review/styles.css", 200},
		{"/review/review-evidence.mjs", 404}, {"/review/assets/signin-base.webp", 404},
		{"/review/secret.env", 404}, {"/review/AGENTS.md", 404}, {"/review/auth.js", 404}} {
		r := httptest.NewRequest("GET", item.path, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != item.status {
			t.Errorf("%s %d", item.path, w.Code)
		}
		if item.status == 200 && (w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Header().Get("Content-Security-Policy"), "unsafe-inline")) {
			t.Error("静态策略未收紧")
		}
	}
	missingMux := http.NewServeMux()
	RegisterAIReview(missingMux, fstest.MapFS{"integrated.html": {Data: []byte("review-page")}})
	w := httptest.NewRecorder()
	missingMux.ServeHTTP(w, httptest.NewRequest("GET", "/review/styles.css", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("missing allowed asset expected 503, got %d", w.Code)
	}
}

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestAIReviewAssetsGzip 用途：验证审核工作台静态脚本与样式支持预压缩协商，并禁止直接访问 .gz 文件。
// 参数：t 为测试环境。
// 返回值：无，压缩协商、安全头或回退逻辑偏差时失败。
func TestAIReviewAssetsGzip(t *testing.T) {
	cssRaw := []byte(strings.Repeat("body{color:#14283d}\n", 120))
	jsRaw := []byte(strings.Repeat("export const ok=true;\n", 120))
	htmlRaw := []byte(`<body data-page="platform-review">ok</body>`)

	mux := http.NewServeMux()
	RegisterIndependentAIReview(mux, fstest.MapFS{
		"integrated.html":        {Data: htmlRaw},
		"review-platform.mjs":    {Data: jsRaw},
		"review-platform.mjs.gz": {Data: gzipBytes(t, jsRaw)},
		"styles.css":             {Data: cssRaw},
		"styles.css.gz":          {Data: gzipBytes(t, cssRaw)},
	})

	for _, tc := range []struct {
		path string
		raw  []byte
		mime string
	}{
		{"/review/styles.css", cssRaw, "text/css"},
		{"/review/review-platform.mjs", jsRaw, "javascript"},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Header.Set("Accept-Encoding", "br, gzip")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s gzip status=%d", tc.path, w.Code)
		}
		if w.Header().Get("Content-Encoding") != "gzip" {
			t.Errorf("%s expected gzip encoding, got %q", tc.path, w.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(w.Header().Get("Vary"), "Accept-Encoding") {
			t.Errorf("%s missing Vary: Accept-Encoding", tc.path)
		}
		if w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Header().Get("Content-Security-Policy"), "unsafe-inline") {
			t.Errorf("%s security headers weakened", tc.path)
		}
		if !strings.Contains(w.Header().Get("Content-Type"), tc.mime) {
			t.Errorf("%s unexpected Content-Type %q", tc.path, w.Header().Get("Content-Type"))
		}
		zr, err := gzip.NewReader(bytes.NewReader(w.Body.Bytes()))
		if err != nil {
			t.Fatalf("%s invalid gzip payload: %v", tc.path, err)
		}
		plain, err := io.ReadAll(zr)
		_ = zr.Close()
		if err != nil || !bytes.Equal(plain, tc.raw) {
			t.Fatalf("%s gunzip mismatch: err=%v", tc.path, err)
		}

		// 客户端显式拒绝 gzip 时回退原文且保留 Vary。
		noGzipReq := httptest.NewRequest("GET", tc.path, nil)
		noGzipReq.Header.Set("Accept-Encoding", "gzip;q=0")
		wPlain := httptest.NewRecorder()
		mux.ServeHTTP(wPlain, noGzipReq)
		if wPlain.Code != http.StatusOK || wPlain.Header().Get("Content-Encoding") != "" {
			t.Errorf("%s q=0 expected raw response, got code=%d enc=%q", tc.path, wPlain.Code, wPlain.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(wPlain.Header().Get("Vary"), "Accept-Encoding") {
			t.Errorf("%s q=0 missing Vary", tc.path)
		}
		if !bytes.Equal(wPlain.Body.Bytes(), tc.raw) {
			t.Errorf("%s q=0 body mismatch", tc.path)
		}

		// 多区间 Range 请求走完整 gzip 表示，避免分段封装歧义。
		multiRangeReq := httptest.NewRequest("GET", tc.path, nil)
		multiRangeReq.Header.Set("Accept-Encoding", "gzip")
		multiRangeReq.Header.Set("Range", "bytes=0-1, 2-3")
		wRange := httptest.NewRecorder()
		mux.ServeHTTP(wRange, multiRangeReq)
		if wRange.Code != http.StatusOK || wRange.Header().Get("Content-Encoding") != "gzip" {
			t.Errorf("%s multi-range expected 200 gzip, got code=%d enc=%q", tc.path, wRange.Code, wRange.Header().Get("Content-Encoding"))
		}
	}

	// 直接请求 .gz 副产物必须返回 404。
	for _, blocked := range []string{"/review/styles.css.gz", "/review/review-platform.mjs.gz"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", blocked, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s expected 404, got %d", blocked, w.Code)
		}
	}

	// 独立模式 HTML 不受预压缩影响，正常注入只读资料前缀。
	htmlReq := httptest.NewRequest("GET", "/review/", nil)
	htmlReq.Header.Set("Accept-Encoding", "gzip")
	wHTML := httptest.NewRecorder()
	mux.ServeHTTP(wHTML, htmlReq)
	if wHTML.Code != http.StatusOK || wHTML.Header().Get("Content-Encoding") != "" || !strings.Contains(wHTML.Body.String(), `data-review-read-api="/api/v1/ai-review/read"`) {
		t.Errorf("independent html unexpected response: code=%d enc=%q body=%q", wHTML.Code, wHTML.Header().Get("Content-Encoding"), wHTML.Body.String())
	}

	// 仅有孤立 .gz 而无原文件时必须按缺少产物返回 503。
	staleMux := http.NewServeMux()
	RegisterAIReview(staleMux, fstest.MapFS{
		"styles.css.gz": {Data: gzipBytes(t, cssRaw)},
	})
	staleReq := httptest.NewRequest("GET", "/review/styles.css", nil)
	staleReq.Header.Set("Accept-Encoding", "gzip")
	wStale := httptest.NewRecorder()
	staleMux.ServeHTTP(wStale, staleReq)
	if wStale.Code != http.StatusServiceUnavailable {
		t.Errorf("stale .gz without raw file expected 503, got %d", wStale.Code)
	}
}
