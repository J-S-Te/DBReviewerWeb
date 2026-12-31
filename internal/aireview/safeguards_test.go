package aireview

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPaddleAdmission 验证探活只接受鉴权成功的明确就绪回执。
func TestPaddleAdmission(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		ready  bool
	}{
		{"ready", 200, `{"status":"READY"}`, true},
		{"degraded", 200, `{"status":"DEGRADED"}`, false},
		{"bad", 200, "not json", false},
		{"unavailable", 503, `{"status":"READY"}`, false},
		{"redirect", 307, "", false},
		{"oversized", 200, `{"status":"READY"}` + strings.Repeat(" ", 65536), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/health" || r.Header.Get("Authorization") != "Bearer synthetic" || r.ContentLength != 0 {
					t.Error("探活请求错误")
				}
				w.Header().Set("Location", "/predict")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			path := filepath.Join(dir, "route.json")
			data := []byte(`{"url":"` + srv.URL + `","token_file":"token"}`)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "token"), []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
			e := CLIEngine{config: CLIConfig{ParserContract: v2ParserContract, PaddleConfig: path}, files: map[string]string{path: hashBytes(data)}}
			if err := e.checkPaddle(t.Context()); (err == nil) != tc.ready {
				t.Fatalf("探活结果 %v", err)
			}
			e.files[path] = "changed"
			if !errors.Is(e.checkPaddle(t.Context()), errRouteChanged) {
				t.Fatal("未拒绝路由变更")
			}
		})
	}
}

// TestReviewFocusBounds 验证筛选页不能扩大整报范围，也不影响原来的任务。
func TestReviewFocusBounds(t *testing.T) {
	dir := t.TempDir()
	if focus, err := readFocus(dir, "1-10"); err != nil || focus != nil {
		t.Fatal(focus, err)
	}
	for _, bad := range []string{"0", "2-4,3", "11", "7-12", "6-2"} {
		if !errors.Is(freezeFocus(dir, bad, 10), ErrInput) {
			t.Fatal(bad)
		}
	}
	if err := freezeFocus(dir, "9,3-4", 10); err != nil {
		t.Fatal(err)
	}
	if _, err := readFocus(dir, "1-8"); err == nil {
		t.Fatal("拒绝越界筛选页")
	}
	if pages, err := readFocus(dir, "1-10"); err != nil || len(pages) != 3 || pages[0] != 3 || pages[2] != 9 {
		t.Fatal(pages, err)
	}
}
