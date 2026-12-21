package filingassistant

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const importReviewerToken = "platform-import-reviewer-token"

type recordedReviewerRequest struct {
	Header   http.Header
	Request  reviewerRequest
	FileName string
	Original []byte
}

type fakeReviewer struct {
	t        *testing.T
	server   *httptest.Server
	mu       sync.Mutex
	token    string
	raw      []byte
	revision string
	status   int
	delay    time.Duration
	requests []recordedReviewerRequest
}

func newFakeReviewer(t *testing.T) *fakeReviewer {
	t.Helper()
	fake := &fakeReviewer{t: t, token: importReviewerToken, revision: "review-build-test-01",
		raw: []byte(`{"contractVersion":"extraction.v1","materialKind":"filing_form","formatScope":"docx_2025","status":"extracted","items":[]}`)}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeReviewer) client() reviewerGateway {
	return newReviewerClient(fake.server.URL, fake.token)
}

func (fake *fakeReviewer) count() int {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return len(fake.requests)
}

func (fake *fakeReviewer) recorded() []recordedReviewerRequest {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]recordedReviewerRequest(nil), fake.requests...)
}

func (fake *fakeReviewer) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/extractions" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+fake.token {
		http.Error(w, "服务凭据无效", http.StatusUnauthorized)
		return
	}
	if len(r.Header.Values("Cookie")) != 0 {
		fake.t.Errorf("平台到审核服务的出站请求不应携带 Cookie")
	}
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		http.Error(w, "取证表单无效", http.StatusBadRequest)
		return
	}
	defer r.MultipartForm.RemoveAll()
	if len(r.MultipartForm.Value["request"]) != 1 || len(r.MultipartForm.File["original"]) != 1 {
		http.Error(w, "缺少受控字段", http.StatusBadRequest)
		return
	}
	var request reviewerRequest
	if err := json.Unmarshal([]byte(r.MultipartForm.Value["request"][0]), &request); err != nil {
		http.Error(w, "请求参数不是 JSON", http.StatusBadRequest)
		return
	}
	file := r.MultipartForm.File["original"][0]
	stream, _ := file.Open()
	original, _ := io.ReadAll(stream)
	_ = stream.Close()
	fake.mu.Lock()
	fake.requests = append(fake.requests, recordedReviewerRequest{Header: r.Header.Clone(), Request: request, FileName: file.Filename, Original: append([]byte(nil), original...)})
	status, raw, revision, delay := fake.status, append([]byte(nil), fake.raw...), fake.revision, fake.delay
	fake.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	if status != 0 {
		w.Header().Set("Retry-After", "3")
		http.Error(w, "模拟审核取证故障", status)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Reviewer-Revision", revision)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

// testDOCX 构造带标准 OPC 部件的真实 ZIP/DOCX 容器，足以通过平台容器校验及测试下载/摘要。
func testDOCX(t *testing.T, marker string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, file := range []struct{ name, body string }{
		{"[Content_Types].xml", `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`},
		{"word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + marker + `</w:t></w:r></w:p></w:body></w:document>`},
	} {
		part, err := writer.Create(file.name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte(file.body))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func importMultipartRequest(t *testing.T, request string, fileName string, original []byte) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("request", request); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("original", fileName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(original); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, writer.FormDataContentType()
}

func (h *testHarness) doMultipart(path string, body *bytes.Buffer, contentType string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, body)
	request.Header.Set("Content-Type", contentType)
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	return response
}

// importProposalSkeleton 返回结构完整、计数字段自洽的助手候选响应。
func importProposalSkeleton(t *testing.T, resourceVersion, extractionStatus string, proposals []extractionProposalItem) []byte {
	t.Helper()
	counts := extractionProposalCounts{Total: len(proposals)}
	for _, proposal := range proposals {
		switch proposal.Status {
		case "ready":
			counts.Ready++
		case "needs_review":
			counts.NeedsReview++
		case "unsupported":
			counts.Unsupported++
		}
	}
	response := extractionProposalResponse{ContractVersion: importProposalContract, ExtractionContractVersion: importExtractionContract,
		GuideVersion: "2026.2", MappingVersion: "2026.12.1", ResourceVersion: resourceVersion,
		ExtractionStatus: extractionStatus, Counts: counts, Proposals: proposals}
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mapped(fieldID, docType, relation, factKey, value string) extractionProposalField {
	return extractionProposalField{FieldID: fieldID, DocType: docType, Section: fieldID, Relation: relation, FactKey: factKey, Value: value}
}

func proposalFixture(itemID, status, scope, targetRef, objectHint string, fields ...extractionProposalField) extractionProposalItem {
	if fields == nil {
		fields = []extractionProposalField{}
	}
	item := extractionProposalItem{ItemID: itemID, SourceStatus: "extracted", RawValue: "保留的主语", NormalizedCandidate: "规范化",
		Status: status, TargetScope: scope, TargetRef: targetRef, MappedFields: fields, AffectedFieldIDs: []string{},
		Evidence:      []json.RawMessage{json.RawMessage(`{"precision":"paragraph","paragraph":1,"quote":"原件引用"}`)},
		SourceReasons: []string{}, Reasons: []json.RawMessage{json.RawMessage(`{"code":"test_reason","message":"测试"}`)}}
	item.Ownership.Scope = scope
	item.Ownership.ObjectHintRef = objectHint
	for _, field := range fields {
		item.AffectedFieldIDs = append(item.AffectedFieldIDs, field.FieldID)
	}
	return item
}

const importTaskContent = `{"schemaVersion":1,"shared":{"form_cover_unit_name":"旧大学名称","form_t1_01_unit_name":"旧大学名称"},"objects":[{"values":{"form_t2_01_system_name":"教务系统","report_title_name":"教务系统原报告","report_sign_unit":"旧大学名称"},"sheets":[{"form_t6_01_name":"旧学生数据","form_t6_02_grade":"第二级"},{"form_t6_01_name":"旧选课数据"}]},{"values":{"form_t2_01_system_name":"图书系统","report_title_name":"图书系统原报告","report_sign_unit":"旧大学名称"},"sheets":[{"form_t6_01_name":"旧图书数据"}]}],"selected":0}`

func importTestProposals(t *testing.T, resourceVersion string) []byte {
	t.Helper()
	return importProposalSkeleton(t, resourceVersion, "extracted", []extractionProposalItem{
		proposalFixture("p-unit", "ready", "unit", "", "",
			mapped("form_cover_unit_name", "filing_form", "same_fact", "unit", "新大学名称"),
			mapped("form_t1_01_unit_name", "filing_form", "same_fact", "unit", "新大学名称"),
			mapped("report_sign_unit", "grading_report", "same_fact", "unit", "新大学名称")),
		proposalFixture("p-object", "ready", "object", "object:0", "object:0",
			mapped("form_t2_01_system_name", "filing_form", "same_fact", "object", "智慧教务系统"),
			mapped("report_title_name", "grading_report", "same_fact", "object", "智慧教务系统定级报告")),
		proposalFixture("p-data-category", "ready", "data_item", "object:0/table/2", "object:0",
			mapped("form_t6_03_category", "filing_form", "independent", "", "重要数据")),
		proposalFixture("p-data-name", "ready", "data_item", "object:0/table/1", "object:0",
			mapped("form_t6_01_name", "filing_form", "independent", "", "教务学生数据")),
		proposalFixture("p-needs-review", "needs_review", "object", "object:0", "object:0",
			mapped("form_t2_04_business_description", "filing_form", "independent", "", "待核描述")),
		proposalFixture("p-unsupported", "unsupported", "object", "", "", mapped("form_t2_04_business_description", "filing_form", "independent", "", "不支持")),
		proposalFixture("p-cross-object", "ready", "data_item", "object:1/table/1", "object:1",
			mapped("form_t6_01_name", "filing_form", "independent", "", "他对象数据")),
		proposalFixture("p-conflict-a", "ready", "object", "object:0", "object:0",
			mapped("form_t2_04_business_description", "filing_form", "independent", "", "描述甲")),
		proposalFixture("p-conflict-b", "ready", "object", "object:0", "object:0",
			mapped("form_t2_04_business_description", "filing_form", "independent", "", "描述乙")),
		proposalFixture("p-wrong-scope", "ready", "object", "object:0", "object:0",
			mapped("form_t6_01_name", "filing_form", "independent", "", "错误作用域")),
	})
}

func newImportHarness(t *testing.T) (*testHarness, *fakeReviewer, *fakeAssistant, []byte) {
	t.Helper()
	h, assistant := newGenerationHarness(t)
	reviewer := newFakeReviewer(t)
	h.service.reviewer = reviewer.client()
	assistant.rawProposal = importTestProposals(t, generationRV)
	return h, reviewer, assistant, testDOCX(t, "import-original")
}

func importRequestJSON(expectedRevision int64, materialKind string, objectIndex *int) string {
	values := map[string]any{"expectedRevision": expectedRevision, "materialKind": materialKind}
	if objectIndex != nil {
		values["objectIndex"] = *objectIndex
	}
	data, _ := json.Marshal(values)
	return string(data)
}

func hasImportError(body string, markers ...string) bool {
	for _, marker := range markers {
		if strings.Contains(body, marker) {
			return true
		}
	}
	return false
}
