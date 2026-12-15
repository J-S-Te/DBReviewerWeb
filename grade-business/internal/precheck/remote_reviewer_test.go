package precheck

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"grade-business/internal/filingaudit"
)

type syntheticReviewerFiles struct{}

// OpenReviewFile 用途 为独立审核的合成请求提供不含实际案件信息的字节。
// 参数 ctx 为请求上下文，id 为合成案件号，item 为材料快照。
// 返回值 独立文件流和读取错误。
func (syntheticReviewerFiles) OpenReviewFile(ctx context.Context, id string, item Material) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(item.ID)), nil
}

// FilingAuditDirectory 用途 为合成审核提供范围限定的名录。
// 参数 ctx 为请求上下文，id 为合成案件号，docs 为原件。
// 返回值 样例单位记录和查询错误。
func (syntheticReviewerFiles) FilingAuditDirectory(ctx context.Context, id string, docs []filingaudit.Document) (map[string]filingaudit.DirectoryAuditRecord, error) {
	return map[string]filingaudit.DirectoryAuditRecord{"abc": {Name: "测试单位"}}, nil
}

// TestReviewerRelease 用途 验证启用前后切换只允许受信回环端口，已生效路由损坏时不能静默回退。
// 参数 t 为独立路由目录的测试上下文。
// 返回值 无，路由或版本校验失效时测试失败。
func TestReviewerRelease(t *testing.T) {
	s := New(nil, nil)
	path := filepath.Join(t.TempDir(), "current")
	if err := s.WithReviewer(path, strings.Repeat("k", 32), syntheticReviewerFiles{}); err != nil {
		t.Fatal(err)
	}
	if route, err := s.reviewer.route(); err != nil || route.revision != "" {
		t.Fatal("首次发布前应沿用内置")
	}
	rev := strings.Repeat("a", 40)
	if err := os.WriteFile(path, []byte(rev+" 18446\n"), 0600); err != nil {
		t.Fatal(err)
	}
	route, err := s.reviewer.route()
	if err != nil || route.base != "http://127.0.0.1:18446" || route.revision != rev {
		t.Fatal(route, err)
	}
	first := s.auditProfile()
	for _, port := range []string{"19446", "19447"} {
		if err := os.WriteFile(path, []byte(rev+" "+port+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := s.reviewer.route()
		if err != nil || got.base != "http://127.0.0.1:"+port || got.revision != rev {
			t.Fatal("备用端口路由不匹配", got, err)
		}
	}
	for _, body := range []string{
		rev + " 18448\n", rev + " 19448\n", rev + " 19445\n",
		rev + " 18447\nextra", "abcd 18446\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.reviewer.route(); err == nil {
			t.Fatal("放行了无效路由")
		}
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("b", 40)+" 18447\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.auditProfile() == first {
		t.Fatal("跨版本命中同一缓存")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.reviewer.route(); err == nil {
		t.Fatal("已启用后路由丢失不应回退内置")
	}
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
		if r.Method != "POST" || r.URL.Path != "/v1/audits" || r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-Reviewer-Revision") != rev {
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
		var checks []filingaudit.Result
		for _, rule := range filingaudit.Rules() {
			checks = append(checks, filingaudit.Result{RuleID: rule.ID, Status: "manual"})
		}
		json.NewEncoder(w).Encode(map[string]any{"comprehensive": map[string]string{"status": "partial"}, "mode": mode, "checks": checks, "coverage": map[string]any{"status": "partial"}})
	}))
	defer srv.Close()
	s := New(nil, nil)
	if err := s.WithReviewer(filepath.Join(t.TempDir(), "current"), token, syntheticReviewerFiles{}); err != nil {
		t.Fatal(err)
	}
	route := reviewerRoute{base: srv.URL, revision: rev}
	in := reviewerManifest{Attachments: []reviewerFile{{ID: "report", Kind: "classification_report", Name: "报告.docx"}}}
	in.Directory, _ = s.reviewer.files.FilingAuditDirectory(t.Context(), "case", nil)
	for i := range 4 {
		reply, err := s.reviewer.audit(t.Context(), route, "case", in)
		if (err == nil) != (i == 0) {
			t.Fatalf("request %d unexpected err=%v", i, err)
		}
		if i == 0 && len(reply.Checks) != len(filingaudit.Rules()) {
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
	pool := isolatedPool(t)
	ctx := t.Context()
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases(kind,number,system_name,organization_name,assessment_org,level)
 VALUES('filing','REVIEWER','测试系统','样例单位','评测单位','2') RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	item := Material{ID: "report", Kind: "classification_report", FileName: "报告.docx", Digest: strings.Repeat("a", 64)}
	s := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1, Materials: []Material{item}}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{{AttachmentID: item.ID, Kind: item.Kind, FileName: item.FileName}}, filingaudit.Unit{}, nil
	})
	path := filepath.Join(t.TempDir(), "current")
	if err := s.WithReviewer(path, strings.Repeat("k", 32), syntheticReviewerFiles{}); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		if n == 4 {
			w.WriteHeader(503)
			return
		}
		out := reviewerReply{Comprehensive: &reviewerDetail{Status: "complete"}, Mode: "model", Coverage: &filingaudit.Coverage{Status: "partial"}}
		for _, rule := range filingaudit.Rules() {
			out.Checks = append(out.Checks, filingaudit.Result{RuleID: rule.ID, Status: "manual", Message: "待核验"})
			out.Coverage.RuleExecutions = append(out.Coverage.RuleExecutions, filingaudit.RuleExecution{
				RuleID: rule.ID, Title: rule.Title, Status: "insufficient_evidence",
			})
		}
		json.NewEncoder(w).Encode(out)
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
			jobCtx = filingaudit.WithTargetImageAuthorization(ctx)
		}
		job, err := s.startWithAuthorization(jobCtx, id, i == 2 || i == 4, "test-actor")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.runOne(ctx, id); err != nil {
			t.Fatal(err)
		}
		job, err = s.Get(ctx, id, job.ID)
		if err != nil || requests.Load() != want || job.Stale != (i == 3) || i < 4 && (job.Status != "succeeded" || job.Source != "deepseek") || i == 4 && job.Status != "failed" {
			t.Fatalf("round %d status=%s source=%s calls=%d err=%v", i, job.Status, job.Source, requests.Load(), err)
		}
	}
}

type syntheticWordFiles struct{ syntheticReviewerFiles }

// OpenReviewFile 用途 生成含日期倒挂的合成 Word 及对照报告，不读取本机真实材料。
// 参数 ctx 为测试上下文，id 为合成备案号，item 选择文档类型。
// 返回值 仅在内存构建的 DOCX 流或打包错误。
func (syntheticWordFiles) OpenReviewFile(ctx context.Context, id string, item Material) (io.ReadCloser, error) {
	xml := "<w:p><w:r><w:t>示例系统网络安全等级保护定级报告</w:t></w:r></w:p>"
	if item.ID == "form" {
		xml = `<w:p><w:r><w:t>表三（1/1）定级对象定级情况</w:t></w:r></w:p>
  <w:tbl><w:tr><w:tc><w:p><w:r><w:t>定级时间</w:t></w:r></w:p></w:tc>
  <w:tc><w:p><w:r><w:t>2025年11月4日</w:t></w:r></w:p></w:tc></w:tr>
  <w:tr><w:tc><w:p><w:r><w:t>填表日期</w:t></w:r></w:p></w:tc>
  <w:tc><w:p><w:r><w:t>2025年11月3日</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`
	}
	var data bytes.Buffer
	zipWriter := zip.NewWriter(&data)
	part, err := zipWriter.Create("word/document.xml")
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(part, `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`+xml+`</w:body></w:document>`); err != nil {
		return nil, err
	}
	if err := zipWriter.Close(); err != nil {
		return nil, err
	}
	return io.NopCloser(&data), nil
}

// TestReviewerOfflinePair 用途 验证真实独立服务可返回平台可读的合成缺陷和原件坐标，不授权外部调用。
// 参数 t 为显式指定的本地临时审核进程测试上下文。
// 返回值 无，未指定测试端口时跳过，版本或业务断言不符时失败。
func TestReviewerOfflinePair(t *testing.T) {
	port := os.Getenv("REVIEWER_TEST_PORT")
	if port == "" {
		t.Skip("未指定独立审核回环进程")
	}
	n, err := strconv.ParseUint(port, 10, 16)
	rev := os.Getenv("REVIEWER_TEST_REVISION")
	if err != nil || n < 1024 || !routeLine.MatchString(rev+" 18446") {
		t.Fatal("无效的测试端口或审核版本")
	}
	s := New(nil, nil)
	if err := s.WithReviewer(filepath.Join(t.TempDir(), "current"), os.Getenv("REVIEWER_TEST_TOKEN"), syntheticWordFiles{}); err != nil {
		t.Fatal(err)
	}
	route := reviewerRoute{base: "http://127.0.0.1:" + port, revision: rev}
	in := reviewerManifest{Attachments: []reviewerFile{
		{ID: "form", Kind: "filing_form", Name: "备案表.docx"},
		{ID: "report", Kind: "classification_report", Name: "定级报告.docx"},
	}}
	out, err := s.reviewer.audit(t.Context(), route, "case", in)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range out.Coverage.Conclusions {
		for _, ref := range item.Evidence {
			if item.Conclusion == "defect" && ref.AttachmentID == "form" && ref.WordAnchor.Paragraph > 0 {
				return
			}
		}
	}
	t.Fatal("未收到合成备案表日期缺陷和原件锚点")
}

// TestReviewerFileSelection 用途 确认一份 ZIP 只传一次，辅助材料的适用性由独立服务决定，其他无关附件不发送。
// 参数 t 为合成清单测试上下文。
// 返回值 无，漏传、重复或越界时失败。
func TestReviewerFileSelection(t *testing.T) {
	files := reviewerFiles([]Material{{ID: "pkg", Kind: "filing_package"}, {ID: "letter", Kind: "authorization_letter"}, {ID: "opinion", Kind: "supporting"}, {ID: "note", Kind: "supporting"}},
		[]filingaudit.Document{{AttachmentID: "pkg", Kind: "filing_form"}, {AttachmentID: "pkg", Kind: "classification_report"}, {AttachmentID: "opinion", Kind: "expert_opinion"}})
	if len(files) != 3 || files[0].Kind != "filing_package" || files[1].Kind != "authorization_letter" || files[2].Kind != "expert_opinion" {
		t.Fatal(files)
	}
}
