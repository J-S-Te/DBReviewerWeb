package filingassistant

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReviewerClientConfigurationAndRedirectBoundary(t *testing.T) {
	for _, cfg := range []struct{ base, token string }{
		{"", "token"}, {"ftp://reviewer", "token"}, {"http://reviewer/path?x=1", "token"},
		{"http://user:pass@reviewer", "token"}, {"http://reviewer", ""}, {"http://reviewer", "bad token"},
	} {
		if newReviewerClient(cfg.base, cfg.token) != nil {
			t.Fatalf("非法审核配置不应启用: %+v", cfg)
		}
	}
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { otherHits.Add(1); w.WriteHeader(200) }))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/stolen", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	client := newReviewerClient(redirect.URL, importReviewerToken)
	if _, err := client.extract(t.Context(), "filing_form", "a.docx", []byte("PK\x03\x04payload"), "object:0", "教务系统"); !errors.Is(err, errExtractionFailed) {
		t.Fatalf("重定向必须拒绝而非跟随，实际 %v", err)
	}
	if otherHits.Load() != 0 {
		t.Fatal("审核服务重定向目标不应收到平台请求")
	}
}

func TestReviewerClientResponseLimitAndConcurrencyBoundary(t *testing.T) {
	entered := make(chan struct{}, maxReviewerConcurrency+1)
	release := make(chan struct{})
	var active, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/extractions" {
			http.NotFound(w, r)
			return
		}
		current := active.Add(1)
		if current > peak.Load() {
			peak.Store(current)
		}
		entered <- struct{}{}
		<-release
		active.Add(-1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Reviewer-Revision", "test-rev")
		_, _ = w.Write([]byte(`{"contractVersion":"extraction.v1","status":"extracted","items":[]}`))
	}))
	defer server.Close()
	client := newReviewerClient(server.URL, importReviewerToken)
	results := make(chan error, maxReviewerConcurrency+1)
	original := []byte("PK\x03\x04payload")
	for range maxReviewerConcurrency + 1 {
		go func() {
			_, err := client.extract(t.Context(), "filing_form", "a.docx", original, "object:0", "")
			results <- err
		}()
	}
	deadline := time.After(3 * time.Second)
	for range maxReviewerConcurrency {
		select {
		case <-entered:
		case <-deadline:
			t.Fatal("并发取证未按预期进入槽位")
		}
	}
	select {
	case err := <-results:
		if !errors.Is(err, errReviewerBusy) {
			t.Fatalf("超过并发上限应明确繁忙，实际 %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("超过并发上限的请求未快速返回繁忙")
	}
	close(release)
	for range maxReviewerConcurrency {
		if err := <-results; err != nil {
			t.Fatalf("槽位内取证应成功: %v", err)
		}
	}
	if peak.Load() != maxReviewerConcurrency {
		t.Fatalf("审核并发峰值应受 %d 限制，实际 %d", maxReviewerConcurrency, peak.Load())
	}
	// 成功响应超过 1 MiB 的助手映射输入上限：明确失败，不截断后转发。
	largeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Reviewer-Revision", "test-rev")
		_, _ = w.Write([]byte(strings.Repeat(" ", maxReviewerExtractionResponseBytes+1)))
	}))
	defer largeServer.Close()
	largeClient := newReviewerClient(largeServer.URL, importReviewerToken)
	if _, err := largeClient.extract(t.Context(), "filing_form", "a.docx", bytes.Repeat([]byte{'a'}, 4), "object:0", ""); !errors.Is(err, errExtractionFailed) {
		t.Fatalf("超限取证响应必须拒绝，实际 %v", err)
	}
}
