package filingassistant

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

const deepReviewerToken = "platform-deep-reviewer-test-token"

type recordedDeepAudit struct {
	Header      http.Header
	Path        string
	Method      string
	ManifestRaw []byte
	Manifest    deepAuditManifest
	Files       map[string][]byte
	FileNames   map[string]string
}

type fakeDeepReviewer struct {
	t           *testing.T
	server      *httptest.Server
	mu          sync.Mutex
	token       string
	status      int
	contentType string
	raw         []byte
	delay       time.Duration
	requests    []recordedDeepAudit
}

func newFakeDeepReviewer(t *testing.T) *fakeDeepReviewer {
	t.Helper()
	fake := &fakeDeepReviewer{t: t, token: deepReviewerToken, contentType: "application/x-ndjson"}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeDeepReviewer) set(raw []byte, status int, contentType string) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.raw, fake.status, fake.contentType = append([]byte(nil), raw...), status, contentType
}

func (fake *fakeDeepReviewer) count() int {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return len(fake.requests)
}

func (fake *fakeDeepReviewer) recorded() []recordedDeepAudit {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	result := make([]recordedDeepAudit, 0, len(fake.requests))
	for _, item := range fake.requests {
		copyItem := item
		copyItem.ManifestRaw = append([]byte(nil), item.ManifestRaw...)
		copyItem.Files = make(map[string][]byte, len(item.Files))
		for name, data := range item.Files {
			copyItem.Files[name] = append([]byte(nil), data...)
		}
		result = append(result, copyItem)
	}
	return result
}

func (fake *fakeDeepReviewer) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/audits" {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+fake.token {
		http.Error(w, "服务凭据无效", http.StatusUnauthorized)
		return
	}
	if len(r.Header.Values("Cookie")) != 0 {
		fake.t.Errorf("综合审核出站不应携带 Cookie")
	}
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		http.Error(w, "multipart无效", http.StatusBadRequest)
		return
	}
	defer r.MultipartForm.RemoveAll()
	if len(r.MultipartForm.Value["manifest"]) != 1 {
		http.Error(w, "缺少manifest", http.StatusBadRequest)
		return
	}
	rawManifest := []byte(r.MultipartForm.Value["manifest"][0])
	var manifest deepAuditManifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		http.Error(w, "manifest无效", http.StatusBadRequest)
		return
	}
	record := recordedDeepAudit{Header: r.Header.Clone(), Path: r.URL.Path, Method: r.Method, ManifestRaw: rawManifest, Manifest: manifest, Files: make(map[string][]byte), FileNames: make(map[string]string)}
	for _, id := range []string{deepFormAttachment, deepReportAttachment} {
		files := r.MultipartForm.File[id]
		if len(files) != 1 {
			http.Error(w, "缺少附件", http.StatusBadRequest)
			return
		}
		stream, err := files[0].Open()
		if err != nil {
			http.Error(w, "附件不可读", http.StatusBadRequest)
			return
		}
		data, _ := io.ReadAll(stream)
		_ = stream.Close()
		record.Files[id] = data
		record.FileNames[id] = files[0].Filename
	}
	fake.mu.Lock()
	fake.requests = append(fake.requests, record)
	raw, status, contentType, delay := append([]byte(nil), fake.raw...), fake.status, fake.contentType, fake.delay
	fake.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	if status != 0 {
		w.WriteHeader(status)
		_, _ = w.Write([]byte("模拟综合审核故障"))
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (fake *fakeDeepReviewer) gateway() deepReviewerGateway {
	return newReviewerClient(fake.server.URL, fake.token).(deepReviewerGateway)
}

func deepArchive(t *testing.T, formMarker, reportMarker string, legacy bool) ([]byte, []byte, []byte) {
	t.Helper()
	form, report := testDOCX(t, formMarker), testDOCX(t, reportMarker)
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, item := range []struct {
		name string
		data []byte
	}{{deepFormDOCXName, form}, {deepReportDOCXName, report}} {
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: item.name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(item.data); err != nil {
			t.Fatal(err)
		}
	}
	if legacy {
		entry, err := writer.Create(deepLegacyDOCName)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = entry.Write([]byte("legacy-doc-ignored"))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes(), form, report
}

func ndjsonLine(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return append(raw, '\n')
}

func deepEvidenceFixture(fileName string) map[string]any {
	return map[string]any{"attachmentId": deepFormAttachment, "fileName": fileName, "scopeId": "scope-1", "location": "表二 01 系统名称", "quote": "示例系统", "kind": "text", "highlightSnippet": "示例系统", "anchorRole": "primary", "visualRegionId": "region-1", "verificationStatus": "INTERNAL_VERIFY_MARKER", "previewText": "INTERNAL_PREVIEW_MARKER", "pdfAnchor": map[string]any{"raw": "INTERNAL_PDF_ANCHOR_MARKER"}, "wordAnchor": map[string]any{"paragraph": 3, "table": 2, "row": 1, "column": 2}}
}

func deepConclusionFixture() map[string]any {
	return map[string]any{"id": "conclusion-1", "domain": "system_information", "domainLabel": "系统信息", "title": "系统名称核对", "conclusion": "defect", "reason": "两份材料填写名称不一致。", "change": "请核对统一名称。", "ruleIds": []string{"R01"}, "sources": []string{"全面审核"}, "evidence": []any{deepEvidenceFixture(deepFormDOCXName)}, "internalConclusion": "INTERNAL_CONCLUSION_MARKER", "blockedChecks": []string{"INTERNAL_BLOCKED_CHECK_MARKER"}}
}

func deepIssueFixture() map[string]any {
	return map[string]any{"issueId": "issue-1", "ruleId": "R01", "code": "conflict", "field": "form_t2_01_system_name", "subject": "系统名称", "place": "表二", "kind": "defect", "status": "open", "message": "两份材料填写名称不一致。", "source": "local_rules", "expected": "示例系统", "actual": "另一系统", "wrong": "另一系统", "correct": "示例系统", "evidence": []any{deepEvidenceFixture(deepFormDOCXName)}, "publicationKey": "INTERNAL_PUBLICATION_KEY_MARKER", "occurrenceKey": "INTERNAL_OCCURRENCE_KEY_MARKER", "terminalFinding": true, "reviewLocations": []any{map[string]any{"internal": "INTERNAL_REVIEW_LOCATION_MARKER"}}}
}

func deepTerminalFixture(coverageStatus, comprehensiveStatus string, withFindings bool) map[string]any {
	conclusions, issues := []any{}, []any{}
	if withFindings {
		conclusions, issues = []any{deepConclusionFixture()}, []any{deepIssueFixture()}
	}
	limitations, unresolved := []string{}, 0
	if coverageStatus != "complete" || comprehensiveStatus != "complete" {
		limitations, unresolved = []string{"本次未授权模型外发，仅执行本地核对与已有规则汇总。"}, 1
	}
	return map[string]any{
		"mode": "local", "calls": 0, "promptTokens": 0, "completionTokens": 0,
		"coverage":      map[string]any{"status": coverageStatus, "gaps": []any{}, "conclusions": conclusions, "ruleExecutions": []any{map[string]any{"title": "INTERNAL_RULE_EXECUTION_MARKER"}}, "comprehensive": map[string]any{"items": []any{map[string]any{"status": "pending", "message": "INTERNAL_COVERAGE_ITEM_MARKER"}}}, "executiveSummary": map[string]any{"headline": "INTERNAL_EXEC_SUMMARY_MARKER"}},
		"comprehensive": map[string]any{"status": comprehensiveStatus, "reviewed": 4, "unresolved": unresolved, "limitations": limitations, "items": []any{map[string]any{"status": "pending", "message": "INTERNAL_COMPREHENSIVE_ITEM_MARKER"}}, "relationWindows": map[string]any{"raw": "INTERNAL_RELATION_WINDOW_MARKER"}},
		"issues":        issues, "checks": []any{map[string]any{"raw": "INTERNAL_CHECKS_MARKER"}}, "usage": []any{map[string]any{"raw": "INTERNAL_USAGE_MARKER"}}, "catalogFailures": []any{map[string]any{"raw": "INTERNAL_CATALOG_FAILURE_MARKER"}}, "rawModel": "INTERNAL_MODEL_PROCESS_MARKER",
	}
}

func deepRawEvents(t *testing.T, terminal map[string]any) []byte {
	t.Helper()
	var out []byte
	out = append(out, ndjsonLine(t, map[string]any{"version": 1, "type": "initial", "coverage": map[string]any{"status": "complete", "conclusions": []any{}}})...)
	out = append(out, ndjsonLine(t, map[string]any{"version": 1, "type": "progress", "stage": "local_rules", "total": 0})...)
	out = append(out, ndjsonLine(t, map[string]any{"version": 1, "type": "result", "result": terminal})...)
	return out
}

func deepSuccessEvents(t *testing.T, withFindings bool) []byte {
	return deepRawEvents(t, deepTerminalFixture("complete", "complete", withFindings))
}

func deepPartialEvents(t *testing.T) []byte {
	terminal := deepTerminalFixture("partial", "partial", false)
	terminal["coverage"].(map[string]any)["gaps"] = []any{map[string]any{"kind": "visual_unverified", "reason": "未授权图像模型，本页图像区域未核验。", "attachmentId": deepFormAttachment, "fileName": deepFormDOCXName, "location": "表六", "publicationKey": "INTERNAL_GAP_KEY_MARKER", "subcheckScopeKey": "INTERNAL_SCOPE_MARKER"}}
	return deepRawEvents(t, terminal)
}

func newDeepHarness(t *testing.T, withFindings bool) (*testHarness, *fakeAssistant, *fakeDeepReviewer, []byte, []byte) {
	t.Helper()
	h := newTestHarness(t)
	archive, form, report := deepArchive(t, "deep-form-original", "deep-report-original", true)
	assistant := newFakeAssistant(t)
	assistant.archive = archive
	reviewer := newFakeDeepReviewer(t)
	reviewer.set(deepSuccessEvents(t, withFindings), 0, "application/x-ndjson")
	h.service.assistant = assistant.client()
	h.service.deepReviewer = reviewer.gateway()
	return h, assistant, reviewer, form, report
}

func deepRequestBody(t *testing.T, expected int64, objectIndex *int) string {
	t.Helper()
	input := map[string]any{"expectedRevision": expected}
	if objectIndex != nil {
		input["objectIndex"] = *objectIndex
	}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func deepCheckPath(taskID string) string {
	return "/api/operator/filing-assistant/tasks/" + taskID + "/deep-checks"
}
