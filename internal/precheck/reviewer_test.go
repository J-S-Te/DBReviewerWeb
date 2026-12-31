package precheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"grade-business/internal/filingcontract"
)

type reviewFilesTest struct{}

// OpenReviewAttachment 用途 提供测试专用附件流。
// 参数 ctx 为请求上下文，id 为办件编号，m 为冻结附件。
// 返回值 测试原件或读取错误。
func (reviewFilesTest) OpenReviewAttachment(ctx context.Context, id string, m Material) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("sample")), nil
}

// FilingAuditDirectory 用途 提供无名录的办件。
// 参数 ctx 为请求上下文，id 为办件编号。
// 返回值 空名录，无错误。
func (reviewFilesTest) FilingAuditDirectory(ctx context.Context, id string) (map[string]filingcontract.DirectoryAuditRecord, error) {
	return nil, nil
}

// TestReviewerTransport 用途 禁止把原件传给非受控端点，验证权限、进度、历史及终态完整性。
// 参数 t 为测试上下文。
// 返回值 无，发生未授权外送或接受缺失终态时失败。
func TestReviewerTransport(t *testing.T) {
	s := New(nil, nil)
	key := strings.Repeat("a", 32)
	for _, address := range []string{"http://unsafe.invalid", "http://localhost:9000/path", "https://u:p@example.invalid", "https://example.invalid?token=1"} {
		if s.WithReviewer(address, key, reviewFilesTest{}) == nil {
			t.Fatalf("unsafe: %s", address)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key || r.URL.Path != "/v1/audits" || r.Header.Get("Accept") != "application/x-ndjson" {
			t.Error("request")
		}
		var m reviewerManifest
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			return
		}
		defer r.MultipartForm.RemoveAll()
		if json.Unmarshal([]byte(r.FormValue("manifest")), &m) != nil || m.AuthorizeImages || m.AuthorizeText || m.ReviewProfile != "comprehensive" || len(m.Attachments) != 1 {
			t.Error("manifest")
		}
		f, _, err := r.FormFile("doc")
		if err != nil {
			t.Error(err)
			return
		}
		defer f.Close()
		if b, _ := io.ReadAll(f); string(b) != "sample" {
			t.Error("file")
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("X-Reviewer-Revision", "test")
		io.WriteString(w, "{\"version\":1,\"type\":\"progress\",\"stage\":\"deepseek\",\"total\":1}\n")
	}))
	defer srv.Close()
	if err := s.WithReviewer(srv.URL, key, reviewFilesTest{}); err != nil {
		t.Fatal(err)
	}
	progress := 0
	req := reviewerManifest{ReviewProfile: "comprehensive", Attachments: reviewerFiles([]Material{{ID: "doc", Kind: "filing_form", FileName: "test.docx"}})}
	_, err := s.reviewer.audit(t.Context(), "case", "test", req, nil, func(e reviewerEvent) error { progress++; return nil })
	if err == nil || progress != 1 {
		t.Fatalf("incomplete stream %v progress %d", err, progress)
	}
}

// serveTestReviewer 用途 用回环 HTTP 提供可控制的独立服务边界，不接触真实模型。
// 参数 t、s 为测试上下文和平台实例，handler 仅处理已认证并完整读取的原件请求。
// 返回值 无，测试结束关闭服务器。
func serveTestReviewer(t *testing.T, s *Service, handler func(http.ResponseWriter, *http.Request, reviewerManifest)) {
	t.Helper()
	serveTestReviewerProfile(t, s, func() reviewerProfile {
		return reviewerProfile{Revision: "test", Profile: "fixture", TextEnabled: true, ImagesEnabled: true}
	}, handler)
}

// serveTestReviewerProfile 用途 提供可变能力档案，验证同一平台切换审核服务后的复用和授权边界。
// 参数 t、s 为隔离测试与平台，profile 返回当前服务档案，handler 负责已鉴权的真实 HTTP 材料请求。
// 返回值 无，注册测试结束时的服务关闭操作。
func serveTestReviewerProfile(t *testing.T, s *Service, profile func() reviewerProfile, handler func(http.ResponseWriter, *http.Request, reviewerManifest)) {
	t.Helper()
	key := strings.Repeat("x", 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("服务鉴权缺失")
			w.WriteHeader(401)
			return
		}
		current := profile()
		w.Header().Set("X-Reviewer-Revision", current.Revision)
		if r.URL.Path == "/v1/profile" {
			json.NewEncoder(w).Encode(current)
			return
		}
		if r.URL.Path == "/v1/audits" {
			w.Header().Set("Content-Type", "application/x-ndjson")
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			return
		}
		defer r.MultipartForm.RemoveAll()
		var m reviewerManifest
		if err := json.Unmarshal([]byte(r.FormValue("manifest")), &m); err != nil {
			t.Error(err)
			return
		}
		handler(w, r, m)
	}))
	t.Cleanup(srv.Close)
	if err := s.WithReviewer(srv.URL, key, reviewFilesTest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.reviewer.inspect(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// writeTestResult 用途 构造齐全的测试回执，未指定的规则一律保留待核。
// 参数 w 为测试连接，m 为授权清单，out 为本用例的显式结论。
// 返回值 无，输出一条协议终态。
func writeTestResult(w http.ResponseWriter, m reviewerManifest, out reviewerReply) {
	if out.Mode == "" {
		out.Mode = "local"
		if m.AuthorizeText {
			out.Mode = "model"
		}
	}
	if out.Coverage == nil {
		out.Coverage = &filingcontract.Coverage{Status: "partial"}
	}
	if out.Comprehensive == nil {
		out.Comprehensive = &filingcontract.ComprehensiveReview{Status: "partial"}
	}
	if out.Coverage.Comprehensive == nil {
		out.Coverage.Comprehensive = out.Comprehensive
	}
	if m.VisualRecheck != nil {
		json.NewEncoder(w).Encode(reviewerEvent{Version: 1, Type: "result", Result: &out})
		return
	}
	seen := map[string]bool{}
	for _, check := range out.Checks {
		seen[check.RuleID] = true
	}
	for _, rule := range filingcontract.Rules() {
		if !seen[rule.ID] {
			out.Checks = append(out.Checks, filingcontract.Result{RuleID: rule.ID, Status: "manual", Message: "模拟服务未提供此项材料"})
		}
	}
	json.NewEncoder(w).Encode(reviewerEvent{Version: 1, Type: "result", Result: &out})
}

// legacyReply 用途 读取迁移前合成用例的真实发布片段，验证新平台能无损保存及读回。
// 参数 t 为测试上下文，name 标识回执，filing 替换隔离测试生成的随机编号。
// 返回值 仅含场景相关字段的历史回执。
func legacyReply(t *testing.T, name, filing string) reviewerReply {
	t.Helper()
	raw, err := os.ReadFile("testdata/legacy_receipts.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures map[string]reviewerReply
	if err = json.Unmarshal([]byte(strings.ReplaceAll(string(raw), "fixture-filing", filing)), &fixtures); err != nil {
		t.Fatal(err)
	}
	out, ok := fixtures[name]
	if !ok {
		t.Fatalf("缺少测试回执 %q", name)
	}
	return out
}

// testSnapshot 用途 为合成审核提供具有稳定身份和内容摘要的独立附件。
// 参数 ctx 为请求上下文，id 为测试办件。
// 返回值 同版材料快照及取消状态。
func testSnapshot(ctx context.Context, id string) (Snapshot, error) {
	digest := sha256.Sum256([]byte("sample"))
	return Snapshot{Revision: 1, Materials: []Material{{ID: id, Kind: "filing_form", FileName: "合成备案表.docx", Digest: hex.EncodeToString(digest[:])}}}, ctx.Err()
}

// replayReview 用途 在隔离 HTTP 边界重放已录制的合成结论。
// 参数 t 为测试上下文，s 为待接入服务，name 为回执名，filing 是本测试的随机办件号。
// 返回值 无，传输仍须经过原件清单、授权和终态校验。
func replayReview(t *testing.T, s *Service, name, filing string) {
	t.Helper()
	out := legacyReply(t, name, filing)
	serveTestReviewer(t, s, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) { writeTestResult(w, m, out) })
}

// sendTestProgress 用途 持久队列观察到当前阶段后才发送下个阶段。
// 参数 t、s 为测试及平台，filing 为办件，w 为连接，stage、items、total 为节点与逐件记录。
// 返回值 无，进度未在时限内入库则报告失败。
func sendTestProgress(t *testing.T, s *Service, filing string, w http.ResponseWriter, stage string, items []filingcontract.MaterialReview, total int) {
	t.Helper()
	json.NewEncoder(w).Encode(reviewerEvent{Version: 1, Type: "progress", Stage: stage, Total: total, Materials: items})
	w.(http.Flusher).Flush()
	end := time.Now().Add(2 * time.Second)
	for time.Now().Before(end) {
		job, err := s.Get(t.Context(), filing, "")
		if err == nil && job.Stage == stage && len(job.MaterialReviews) == len(items) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("未收到 %s 阶段", stage)
}
