package precheck

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestPDFConsentInput 用途 校验原件、OCR 和外部模型许可互不隐含，拒绝非法组合。
// 参数 t 为请求测试上下文。
// 返回值 无，错误接收或拒绝请求时失败。
func TestPDFConsentInput(t *testing.T) {
	for _, tc := range []struct {
		body                  string
		valid, text, pdf, ocr bool
	}{
		{"", true, false, false, false},
		{`{"authorizeExternalProcessing":true,"authorizeTargetImages":true}`, true, true, false, false},
		{`{"authorizePDF":true}`, true, false, true, false},
		{`{"authorizePDF":true,"authorizeOCR":true}`, true, false, true, true},
		{`{"authorizeExternalProcessing":true,"authorizePDF":true,"authorizeOCR":true}`, true, true, true, true},
		{`{"authorizeOCR":true}`, false, false, false, false},
		{`{"authorizePDF":false,"authorizeOCR":true}`, false, false, false, false},
		{`{"authorizePDF":null}`, false, false, false, false},
		{`{"authorizePDF":true,"authorizeOCR":"true"}`, false, false, false, false},
		{`{"authorizePDF":true,"pdfAuthorizedBy":"untrusted"}`, false, false, false, false},
	} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		consent, valid := parsePrecheckAuthorization(httptest.NewRecorder(), req)
		if valid != tc.valid || consent.text != tc.text || consent.pdf != tc.pdf || consent.ocr != tc.ocr {
			t.Errorf("请求 %q 解码为 %+v, 合法=%t", tc.body, consent, valid)
		}
	}
}

// TestPDFRequiresSession 用途 确认原件授权缺少可信账号时不会读取或发送材料。
// 参数 t 为无会话请求测试上下文。
// 返回值 无，未拒绝无身份的授权时失败。
func TestPDFRequiresSession(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"authorizePDF":true}`))
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	New(nil, nil).startHTTP(response, req)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("响应状态 %d", response.Code)
	}
}

// TestPDFManifestPermission 用途 检查原件、模型和 OCR 权限只出现在相应材料的主审清单。
// 参数 t 为授权测试上下文。
// 返回值 无，授权扩散到其他入口或材料时失败。
func TestPDFManifestPermission(t *testing.T) {
	for _, tc := range []struct {
		kind, file                                  string
		enabled, pdf, ocr, visual, wantPDF, wantOCR bool
	}{
		{"classification_report", "report.PDF", true, true, true, false, true, true},
		{"filing_form", "form.pdf", true, true, false, false, true, false},
		{"filing_document", "proof.pdf", true, false, true, false, false, false},
		{"filing_package", "form.zip", true, true, true, false, true, true},
		{"filing_form", "form.docx", true, true, true, false, false, false},
		{"supporting", "file.pdf", true, true, true, false, false, false},
		{"expert_opinion", "file.pdf", true, true, true, false, false, false},
		{"filing_form", "form.pdf", false, true, true, false, false, false},
		{"filing_document", "proof.pdf", true, true, true, true, false, false},
	} {
		in := reviewerManifest{Attachments: reviewerFiles([]Material{{ID: "a", Kind: tc.kind, FileName: tc.file}})}
		if tc.visual {
			in.VisualRecheck = &filingcontract.VisualRecheckTarget{}
		}
		in.authorize(&aiExecution{pdf: tc.pdf, ocr: tc.ocr}, reviewerProfile{PDFEnabled: tc.enabled, TextEnabled: true, ImagesEnabled: true})
		data, err := json.Marshal(in)
		if err != nil || strings.Contains(string(data), `"authorizePDF":true`) != tc.wantPDF ||
			strings.Contains(string(data), `"authorizeOCR":true`) != tc.wantOCR || in.AuthorizeText || in.AuthorizeImages {
			t.Errorf("清单越权或缺失 %+v %s %v", tc, data, err)
		}
	}
}

// TestPDFStopReceipt 用途 验证仅接受可归属、带缺口且未产出检查的 PDF 停止回执。
// 参数 t 为回执测试上下文。
// 返回值 无，接受无凭证空结果或拒绝有效回执时失败。
func TestPDFStopReceipt(t *testing.T) {
	m := reviewerManifest{AuthorizePDF: true, Attachments: reviewerFiles([]Material{{ID: "a", Kind: "filing_form", FileName: "form.pdf"}})}
	coverage := &filingcontract.Coverage{Status: "partial", Gaps: []filingcontract.CoverageGap{{Reason: "未解析"}},
		PDFParses: []filingcontract.PDFParseStatus{{AttachmentID: "a", Status: "failed"}}}
	out := reviewerReply{Mode: "partial", previousReview: previousReview{Checks: []filingcontract.Result{}, Coverage: coverage}}
	if _, err := out.validate(m); err != nil {
		t.Fatal(err)
	}
	for _, receipt := range []filingcontract.PDFParseStatus{
		{AttachmentID: "other", Status: "failed"}, {AttachmentID: "a", Status: "rejected"}, {AttachmentID: "a", Status: "unknown"},
	} {
		coverage.PDFParses[0] = receipt
		if _, err := out.validate(m); !errors.Is(err, errReviewStream) {
			t.Fatal(receipt)
		}
	}
	coverage.PDFParses[0] = filingcontract.PDFParseStatus{AttachmentID: "a", Status: "rejected", Code: "ZERO_CHECKBOX", Page: 2, Quote: "checkbox"}
	if _, err := out.validate(m); err != nil {
		t.Fatal(err)
	}
	m.AuthorizePDF = false
	if _, err := out.validate(m); !errors.Is(err, errReviewStream) {
		t.Fatal("接受了未经授权的空结果")
	}
}

// TestPDFDisabledBeforeQueuing 用途 验证服务未声明解析能力时阻止已授权的 PDF 排队。
// 参数 t 为测试上下文。
// 返回值 无，未明确提示能力未启用时失败。
func TestPDFDisabledBeforeQueuing(t *testing.T) {
	s := New(nil, func(ctx context.Context, id string) (Snapshot, error) {
		return Snapshot{Materials: []Material{{ID: id, Kind: "filing_form", FileName: "test.pdf"}}}, nil
	})
	serveTestReviewer(t, s, func(http.ResponseWriter, *http.Request, reviewerManifest) { t.Error("不应上传材料") })
	_, err := s.startAuthorized(t.Context(), "case", false, precheckAuthorization{actor: "actor", pdf: true})
	if !errors.Is(err, errPDFUnavailable) {
		t.Fatal(err)
	}
}

// TestPDFReviewTransport 用途 在真实 multipart 和流式回执之间核对 PDF 独立授权。
// 参数 t 为回环 HTTP 测试上下文。
// 返回值 无，漏传授权、引入模型或丢失停止回执时失败。
func TestPDFReviewTransport(t *testing.T) {
	s := New(nil, nil)
	serveTestReviewerProfile(t, s, func() reviewerProfile {
		return reviewerProfile{Revision: "test", Profile: "pdf", TextEnabled: true, PDFEnabled: true}
	}, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		if r.URL.Path != "/v1/audits" || !m.AuthorizePDF || !m.AuthorizeOCR || m.AuthorizeText || m.AuthorizeImages {
			t.Error("主审清单与独立授权不符")
		}
		if files := r.MultipartForm.File["form"]; len(files) != 1 || files[0].Filename != "form.pdf" {
			t.Error("原件关联丢失")
		}
		w.Write([]byte(`{"version":1,"type":"result","result":{"mode":"partial","checks":[],
          "coverage":{"status":"partial","gaps":[{"reason":"未解析"}],
          "pdfParses":[{"attachmentId":"form","status":"failed"}]}}}`))
	})
	profile, err := s.reviewer.inspect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m := reviewerManifest{ReviewProfile: "comprehensive", Attachments: reviewerFiles([]Material{
		{ID: "form", Kind: "filing_form", FileName: "form.pdf"},
	})}
	m.authorize(&aiExecution{pdf: true, ocr: true}, profile)
	out, err := s.reviewer.audit(t.Context(), "case", profile.Revision, m, nil, func(reviewerEvent) error { return nil })
	if err != nil || out.Mode != "partial" || len(out.Coverage.PDFParses) != 1 {
		t.Fatal("停止回执读取失败", err)
	}
}

// TestPDFQueueAuthorization 用途 用独立数据库验证授权快照、并发冲突、队列执行及只读归档。
// 参数 t 为隔离 PostgreSQL 和回环 HTTP 测试上下文。
// 返回值 无，授权被改写、泄漏到新批次或历史数据缺失时失败。
func TestPDFQueueAuthorization(t *testing.T) {
	s, id := newTestBatch(t)
	ctx := t.Context()
	s.source = func(ctx context.Context, id string) (Snapshot, error) {
		snap, err := testSnapshot(ctx, id)
		snap.Materials[0].FileName = "form.pdf"
		return snap, err
	}
	serveTestReviewerProfile(t, s, func() reviewerProfile {
		return reviewerProfile{Revision: "test", Profile: "pdf", PDFEnabled: true, TextEnabled: true}
	}, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		if !m.AuthorizePDF || !m.AuthorizeOCR || m.AuthorizeText || m.AuthorizeImages {
			t.Error("领取的授权与初始选择不符")
		}
		writeTestResult(w, m, reviewerReply{previousReview: previousReview{Coverage: &filingcontract.Coverage{
			Status: "partial", PDFParses: []filingcontract.PDFParseStatus{{AttachmentID: id, Status: "parsed"}},
		}}})
	})
	consent := precheckAuthorization{actor: "operator", pdf: true, ocr: true}
	job, err := s.startAuthorized(ctx, id, false, consent)
	if err != nil || job.PDFAuthorizedBy != consent.actor || job.PDFAuthorizedAt == nil || !job.OCRAuthorized || job.AuthorizedBy != "" {
		t.Fatal("原件许可保存失败", err)
	}
	for _, changed := range []precheckAuthorization{{}, {actor: "operator", pdf: true}, {actor: "operator", text: true, pdf: true, ocr: true}} {
		if _, err := s.startAuthorized(ctx, id, true, changed); !errors.Is(err, errPDFConsentConflict) {
			t.Fatal("未阻止冲突授权", err)
		}
	}
	if err := s.runOne(ctx, id); err != nil {
		t.Fatal(err)
	}
	next, err := s.Start(ctx, id)
	if err != nil || next.ID == job.ID || next.PDFAuthorizedBy != "" || next.OCRAuthorized {
		t.Fatal("重审错误继承授权", err)
	}
	archived, err := s.Get(ctx, id, job.ID)
	if err != nil || archived.Status != "succeeded" || archived.PDFAuthorizedBy != consent.actor || !archived.OCRAuthorized ||
		archived.PDFAuthorizedAt == nil || !archived.PDFAuthorizedAt.Equal(*job.PDFAuthorizedAt) ||
		archived.Coverage == nil || len(archived.Coverage.PDFParses) != 1 {
		t.Fatal("归档未保留原授权和回执", err, archived.Failure)
	}
}
