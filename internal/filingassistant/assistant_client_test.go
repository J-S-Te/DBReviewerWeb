package filingassistant

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAssistantClientNeverFollowsRedirectOrRelaysHTML(t *testing.T) {
	var secondaryHits atomic.Int32
	secondary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondaryHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer secondary.Close()
	var primaryHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		if r.URL.Path == "/v1/guides" {
			http.Redirect(w, r, secondary.URL+"/stolen", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>upstream error page</html>"))
	}))
	defer primary.Close()
	client := newAssistantClient(primary.URL, generationToken)
	if _, err := client.getGuides(t.Context(), generationRV); !errors.Is(err, errAssistantProtocol) {
		t.Fatalf("重定向必须拒绝而非跟随，实际 %v", err)
	}
	if secondaryHits.Load() != 0 || primaryHits.Load() != 1 {
		t.Fatalf("只应请求固定源一次，secondary=%d primary=%d", secondaryHits.Load(), primaryHits.Load())
	}
	if _, err := client.runPreflight(t.Context(), generationRV, []byte(`{"fieldValues":{}}`)); !errors.Is(err, errAssistantProtocol) {
		t.Fatalf("非 JSON 内容类型必须拒绝，实际 %v", err)
	}
}

func TestAssistantClientBoundsResponsesAndDoesNotRetryUnavailable(t *testing.T) {
	var hits atomic.Int32
	oversize := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/v1/guides" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(strings.Repeat(" ", maxGuideResponseBytes+1)))
			return
		}
		if r.URL.Path == "/v1/documents/export" {
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Length", strconv.Itoa(maxAssistantArchiveBytes+1))
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"resources_unavailable","message":"暂不可用"}}`))
	}))
	defer oversize.Close()
	client := newAssistantClient(oversize.URL, generationToken)
	if _, err := client.getGuides(t.Context(), generationRV); !errors.Is(err, errAssistantProtocol) {
		t.Fatalf("超限目录响应应拒绝，实际 %v", err)
	}
	if _, err := client.runExport(t.Context(), generationRV, []byte(`{"fieldValues":{}}`)); !errors.Is(err, errAssistantProtocol) {
		t.Fatalf("声明超限的 ZIP 应拒绝，实际 %v", err)
	}
	if _, err := client.runPreflight(t.Context(), generationRV, []byte(`{"fieldValues":{}}`)); !errors.Is(err, errAssistantUnavailable) {
		t.Fatalf("助手 503 应映射为不可用，实际 %v", err)
	}
	if hits.Load() != 3 {
		t.Fatalf("失败请求不得自动重试，实际请求 %d 次", hits.Load())
	}
}
