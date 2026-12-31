package precheck

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"grade-business/internal/filingcontract"
)

type syntheticReviewerFiles struct{}

// OpenReviewAttachment 用途 为独立审核的合成请求提供不含实际案件信息的字节。
// 参数 ctx 为请求上下文，id 为合成案件号，item 为材料快照。
// 返回值 独立文件流和读取错误。
func (syntheticReviewerFiles) OpenReviewAttachment(ctx context.Context, id string, item Material) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(item.ID)), nil
}

// FilingAuditDirectory 用途 为合成审核提供范围限定的名录。
// 参数 ctx 为请求上下文，id 为合成案件号。
// 返回值 样例单位记录和查询错误。
func (syntheticReviewerFiles) FilingAuditDirectory(ctx context.Context, id string) (map[string]filingcontract.DirectoryAuditRecord, error) {
	return map[string]filingcontract.DirectoryAuditRecord{"abc": {Name: "测试单位"}}, nil
}

// TestReviewerHTTP 用途 验证按原件和授权清单发送且校验版本、返回模式和重定向。
// 参数 t 为回环 HTTP 测试上下文。
// 返回值 无，泄漏授权、错误接受回执或重发时测试失败。
func TestReviewerHTTP(t *testing.T) {
	token := strings.Repeat("k", 32)
	rev := strings.Repeat("a", 40)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.Header.Get("X-Reviewer-Platform") != "v1" || r.Method != "POST" || r.URL.Path != "/v1/audits" || r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-Reviewer-Revision") != rev {
			t.Error("请求契约错误")
		}
		var in reviewerManifest
		if err := json.Unmarshal([]byte(r.FormValue("manifest")), &in); err != nil || in.ReviewProfile != "comprehensive" || in.AuthorizeText || in.AuthorizeImages || in.Directory["abc"].Name != "测试单位" || len(in.Attachments) != 1 {
			t.Error("授权或附件清单不符", err)
		}
		file, header, err := r.FormFile("report")
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		if string(data) != "report" || header.Filename != "报告.docx" {
			t.Error("误传附件")
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("X-Reviewer-Revision", rev)
		if n == 2 {
			w.Header().Set("X-Reviewer-Revision", strings.Repeat("b", 40))
		}
		if n == 3 {
			http.Redirect(w, r, "/secret", http.StatusFound)
			return
		}
		mode := "local"
		if n == 4 {
			mode = "model"
		}
		writeTestResult(w, in, reviewerReply{Mode: mode})
	}))
	defer srv.Close()
	s := New(nil, nil)
	if err := s.WithReviewer(srv.URL, token, syntheticReviewerFiles{}); err != nil {
		t.Fatal(err)
	}
	in := reviewerManifest{ReviewProfile: "comprehensive", Attachments: reviewerFiles([]Material{{ID: "report", Kind: "classification_report", FileName: "报告.docx"}})}
	in.Directory, _ = s.reviewer.files.FilingAuditDirectory(t.Context(), "case")
	for i := range 4 {
		reply, err := s.reviewer.audit(t.Context(), "case", rev, in, nil, func(reviewerEvent) error { return nil })
		if (err == nil) != (i == 0) {
			t.Fatalf("request %d unexpected err=%v", i, err)
		}
		if i == 0 && len(reply.Checks) != len(filingcontract.Rules()) {
			t.Fatal("丢失原始结论")
		}
	}
	if calls.Load() != 4 {
		t.Fatal("请求发生重发")
	}
}

// TestReviewerQueuedJobs 用途 验证走真实预审队列时同版复用、强制重审、切换版本及故障不回退。
// 参数 t 为隔离 PostgreSQL 和回环测试上下文。
// 返回值 无，误发调用或错误发布旧回执时失败。
func TestReviewerQueuedJobs(t *testing.T) {
	s, id := newTestBatch(t)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "current")
	if err := s.WithReviewer(path, strings.Repeat("k", 32), syntheticReviewerFiles{}); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rev := r.Header.Get("X-Reviewer-Revision")
		w.Header().Set("X-Reviewer-Revision", rev)
		if r.URL.Path == "/v1/profile" {
			json.NewEncoder(w).Encode(reviewerProfile{Revision: rev, Profile: "config", TextEnabled: true, ImagesEnabled: true})
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		n := requests.Add(1)
		var in reviewerManifest
		if err := json.Unmarshal([]byte(r.FormValue("manifest")), &in); err != nil || !in.AuthorizeText || in.AuthorizeImages != (n >= 3) || in.Level != 2 {
			t.Error("授权、等级与材料未透传", err)
		}
		w.Header().Set("X-Reviewer-Revision", r.Header.Get("X-Reviewer-Revision"))
		if n == 3 {
			// 请求执行过程中切换，必须把正在返回的旧回执标记为过期。
			if err := os.WriteFile(path, []byte(strings.Repeat("c", 40)+" 18447\n"), 0600); err != nil {
				t.Error(err)
			}
		}
		if n >= 4 {
			w.WriteHeader(503)
			return
		}
		out := reviewerReply{Comprehensive: &filingcontract.ComprehensiveReview{Status: "complete"}, Mode: "model"}
		out.Coverage = &filingcontract.Coverage{Status: "partial"}
		for _, rule := range filingcontract.Rules() {
			out.Checks = append(out.Checks, filingcontract.Result{RuleID: rule.ID, Status: "manual", Message: "待核验"})
			out.Coverage.RuleExecutions = append(out.Coverage.RuleExecutions, filingcontract.RuleExecution{
				RuleID: rule.ID, Title: rule.Title, Status: "insufficient_evidence",
			})
		}
		writeTestResult(w, in, out)
	}))
	defer srv.Close()
	s.reviewer.client.Transport = &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, srv.Listener.Addr().String())
	}}
	for i, want := range []int32{1, 1, 2, 3, 4} {
		rev := strings.Repeat("a", 40)
		if i >= 3 {
			rev = strings.Repeat("b", 40)
		}
		if err := os.WriteFile(path, []byte(rev+" 18446\n"), 0600); err != nil {
			t.Fatal(err)
		}
		jobCtx := ctx
		if i >= 3 {
			jobCtx = filingcontract.WithTargetImageAuthorization(ctx)
		}
		job, err := s.startWithAuthorization(jobCtx, id, i == 2 || i == 4, "test-actor")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.runOne(ctx, id); err != nil {
			t.Fatal(err)
		}
		if i == 4 {
			for attempt := 1; attempt < maxPrecheckAttempts; attempt++ {
				if _, err := s.pool.Exec(ctx, "UPDATE filing_prechecks SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1", job.ID); err != nil {
					t.Fatal(err)
				}
				if err := s.runOne(ctx, id); err != nil {
					t.Fatal(err)
				}
				want++
			}
		}
		job, err = s.Get(ctx, id, job.ID)
		if err != nil || requests.Load() != want || job.Stale != (i == 3) || i < 4 && (job.Status != "succeeded" || job.Source != "deepseek") || i == 4 && job.Status != "failed" {
			t.Fatalf("round %d status=%s source=%s calls=%d err=%v", i, job.Status, job.Source, requests.Load(), err)
		}
	}
}

// TestReviewerLocalFailureRetainsEvidence 用途 本地规则异常时保留已验材料，禁止误标成功或占用模型续审额度。
// 参数 t 为回环审核服务和隔离数据库的测试上下文。
// 返回值 无，丢失已核规则、写入行业或出现未授权的模型行为时失败。
func TestReviewerLocalFailureRetainsEvidence(t *testing.T) {
	s, id := newTestBatch(t)
	serveTestReviewer(t, s, func(w http.ResponseWriter, r *http.Request, in reviewerManifest) {
		if in.AuthorizeText || in.AuthorizeImages || in.ResumeKey != "" {
			t.Error("本地审核不应申请模型处理或续审")
		}
		out := reviewerReply{Mode: "partial"}
		out.Coverage = &filingcontract.Coverage{Status: "partial"}
		for _, rule := range filingcontract.Rules() {
			out.Checks = append(out.Checks, filingcontract.Result{RuleID: rule.ID, Status: "manual", Message: "已核验的本地证据"})
		}
		json.NewEncoder(w).Encode(reviewerEvent{Version: 1, Type: "error", Retained: &out})
	})
	ctx := t.Context()
	job, err := s.Start(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.runOne(ctx, id); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, id, job.ID)
	if err != nil || got.Status != "failed" || got.Coverage == nil || got.Coverage.Status != "partial" || len(got.Checks) != len(filingcontract.Rules()) || got.Checks[0].Message != "已核验的本地证据" {
		t.Fatalf("本地异常回读失真，状态 %s，已核 %d，错误 %v", got.Status, len(got.Checks), err)
	}
}
