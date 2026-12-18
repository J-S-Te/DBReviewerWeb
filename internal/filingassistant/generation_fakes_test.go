package filingassistant

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const (
	generationToken = "platform-generation-test-token"
	generationRV    = "rv1-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	generationRVOld = "rv1-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

var generationGuides = []assistantGuide{
	{FieldID: "form_cover_unit_name", ValidatorRule: guideRule{Type: "text"}},
	{FieldID: "form_t2_01_system_name", ValidatorRule: guideRule{Type: "text"}},
	{FieldID: "form_t6_01_name", ValidatorRule: guideRule{Type: "text"}},
	{FieldID: "form_t6_02_grade", ValidatorRule: guideRule{Type: "select", Options: []string{"第二级", "第三级"}}},
}

const generationContent = `{"schemaVersion":1,"shared":{"form_cover_unit_name":"生成测试大学"},"objects":[{"values":{"form_t2_01_system_name":"教务系统"},"sheets":[{"form_t6_01_name":"学生数据","form_t6_02_grade":"非法甲"},{"form_t6_01_name":"选课数据","form_t6_02_grade":"非法乙"}]}],"selected":0}`

type recordedAssistantRequest struct {
	Method string
	Path   string
	Header http.Header
	Body   []byte
}

type fakeAssistant struct {
	t                     *testing.T
	server                *httptest.Server
	mu                    sync.Mutex
	token                 string
	currentRV             string
	guides                []assistantGuide
	issues                []preflightIssue
	archive               []byte
	requests              []recordedAssistantRequest
	guideStatus           int
	preflightStatus       int
	proposalStatus        int
	exportStatus          int
	problemCode           string
	rawProposal           []byte
	proposalProblemCode   string
	rawPreflight          []byte
	badCheckedCount       bool
	resourceStatus        int
	resourceProblemCode   string
	resourceGuideVersion  string
	rawResources          []byte
	validateStatus        int
	validateProblemCode   string
	invalidValidateFields map[string]bool
	rawValidation         []byte
	guidanceStatus        int
	guidanceProblemCode   string
	rawGuidance           []byte
	guidanceResponse      *guidanceTurnResponse
}

func newFakeAssistant(t *testing.T) *fakeAssistant {
	t.Helper()
	fake := &fakeAssistant{t: t, token: generationToken, currentRV: generationRV, guides: generationGuides,
		archive: []byte("PK\x03\x04fake-export-archive")}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeAssistant) client() assistantGateway {
	return newAssistantClient(fake.server.URL, fake.token)
}

func (fake *fakeAssistant) count(method, path string) int {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	count := 0
	for _, request := range fake.requests {
		if request.Method == method && request.Path == path {
			count++
		}
	}
	return count
}

func (fake *fakeAssistant) recorded(method, path string) []recordedAssistantRequest {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	result := make([]recordedAssistantRequest, 0)
	for _, request := range fake.requests {
		if request.Method == method && request.Path == path {
			result = append(result, request)
		}
	}
	return result
}

func writeFakeAssistantJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (fake *fakeAssistant) fail(w http.ResponseWriter, status int, code string) {
	writeFakeAssistantJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": "fake assistant problem"}})
}

func (fake *fakeAssistant) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 5<<20))
	record := recordedAssistantRequest{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: append([]byte(nil), body...)}
	fake.mu.Lock()
	fake.requests = append(fake.requests, record)
	currentRV, token, issues, guideStatus, preflightStatus, exportStatus, problemCode := fake.currentRV, fake.token, append([]preflightIssue(nil), fake.issues...), fake.guideStatus, fake.preflightStatus, fake.exportStatus, fake.problemCode
	rawPreflight, badCheckedCount, archive, guides := append([]byte(nil), fake.rawPreflight...), fake.badCheckedCount, append([]byte(nil), fake.archive...), append([]assistantGuide(nil), fake.guides...)
	proposalStatus, proposalCode, rawProposal := fake.proposalStatus, fake.proposalProblemCode, append([]byte(nil), fake.rawProposal...)
	resourceStatus, resourceCode, resourceGuideVersion, rawResources := fake.resourceStatus, fake.resourceProblemCode, fake.resourceGuideVersion, append([]byte(nil), fake.rawResources...)
	guidanceStatus, guidanceCode, rawGuidance, guidanceResponse := fake.guidanceStatus, fake.guidanceProblemCode, append([]byte(nil), fake.rawGuidance...), fake.guidanceResponse
	if resourceGuideVersion == "" {
		resourceGuideVersion = "2026.2"
	}
	validateStatus, validateCode, rawValidation := fake.validateStatus, fake.validateProblemCode, append([]byte(nil), fake.rawValidation...)
	invalidValidateFields := make(map[string]bool, len(fake.invalidValidateFields))
	for fieldID, invalid := range fake.invalidValidateFields {
		invalidValidateFields[fieldID] = invalid
	}
	fake.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+token {
		fake.fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if len(r.Header.Values("Cookie")) != 0 {
		fake.t.Errorf("平台出站请求不应携带 Cookie")
	}
	if r.URL.Path != "/v1/resources" && (len(r.Header.Values(assistantResourceVersionHeader)) != 1 || r.Header.Get(assistantResourceVersionHeader) != currentRV) {
		fake.fail(w, http.StatusConflict, "resource_version_mismatch")
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/guidance/turn":
		if guidanceStatus != 0 {
			fake.fail(w, guidanceStatus, guidanceCode)
			return
		}
		if len(rawGuidance) != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(rawGuidance)
			return
		}
		var input guidanceTurnRequest
		if err := json.Unmarshal(body, &input); err != nil {
			fake.fail(w, http.StatusBadRequest, "invalid_json")
			return
		}
		if guidanceResponse != nil {
			writeFakeAssistantJSON(w, http.StatusOK, guidanceResponse)
			return
		}
		writeFakeAssistantJSON(w, http.StatusOK, guidanceTurnResponse{ContractVersion: guidanceTurnContract, GuideVersion: "2026.2", GuidanceVersion: "2026.2-guidance", ResourceVersion: currentRV, ObjectIndex: input.ObjectIndex, Questions: []guidanceQuestion{}, Answered: []guidanceQuestion{}, Deferred: []guidanceQuestion{}})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/resources":
		if resourceStatus != 0 {
			fake.fail(w, resourceStatus, resourceCode)
			return
		}
		if len(rawResources) != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(rawResources)
			return
		}
		writeFakeAssistantJSON(w, http.StatusOK, assistantResourceInfo{GuideVersion: resourceGuideVersion, ResourceVersion: currentRV})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/fields/validate":
		if validateStatus != 0 {
			fake.fail(w, validateStatus, validateCode)
			return
		}
		if len(rawValidation) != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(rawValidation)
			return
		}
		var input assistantValidationRequest
		if err := json.Unmarshal(body, &input); err != nil {
			fake.fail(w, http.StatusBadRequest, "invalid_json")
			return
		}
		found := false
		var selected assistantGuide
		for _, guide := range guides {
			if guide.FieldID == input.FieldID {
				found = true
				selected = guide
				break
			}
		}
		if !found {
			fake.fail(w, http.StatusNotFound, "unknown_field")
			return
		}
		valid := !invalidValidateFields[input.FieldID]
		if valid && len(selected.ValidatorRule.Options) > 0 {
			valid = false
			for _, option := range selected.ValidatorRule.Options {
				if input.Value == option {
					valid = true
					break
				}
			}
		}
		errors := []string{}
		if !valid {
			errors = append(errors, "模拟字段校验失败")
		}
		writeFakeAssistantJSON(w, http.StatusOK, assistantFieldValidation{FieldID: input.FieldID, Valid: valid, Errors: errors, Warnings: []string{}})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/guides":
		if guideStatus != 0 {
			fake.fail(w, guideStatus, problemCode)
			return
		}
		writeFakeAssistantJSON(w, http.StatusOK, guides)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/documents/preflight":
		if preflightStatus != 0 {
			fake.fail(w, preflightStatus, problemCode)
			return
		}
		var packet preflightRequestWire
		if err := json.Unmarshal(body, &packet); err != nil {
			fake.fail(w, http.StatusBadRequest, "invalid_json")
			return
		}
		if len(rawPreflight) != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(rawPreflight)
			return
		}
		t6Count := 0
		for _, guide := range guides {
			if dataFieldRE.MatchString(guide.FieldID) {
				t6Count++
			}
		}
		report := preflightReport{CheckedCount: len(guides) + t6Count*len(packet.AdditionalDataSheets), Issues: issues}
		if report.Issues == nil {
			report.Issues = []preflightIssue{}
		}
		if badCheckedCount {
			report.CheckedCount++
		}
		writeFakeAssistantJSON(w, http.StatusOK, report)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/documents/extraction-proposals":
		if proposalStatus != 0 {
			fake.fail(w, proposalStatus, proposalCode)
			return
		}
		if len(rawProposal) == 0 {
			fake.fail(w, http.StatusBadGateway, "missing_fake_proposal")
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(rawProposal)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/documents/export":
		if exportStatus != 0 {
			fake.fail(w, exportStatus, problemCode)
			return
		}
		var exported exportRequestWire
		if err := json.Unmarshal(body, &exported); err != nil || exported.FormFormat != "doc+docx" {
			fake.fail(w, http.StatusBadRequest, "invalid_json")
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(archive)
	default:
		fake.fail(w, http.StatusNotFound, "not_found")
	}
}

func (fake *fakeAssistant) requestBodyString(method, path string, index int) string {
	fake.t.Helper()
	records := fake.recorded(method, path)
	if index >= len(records) {
		fake.t.Fatalf("缺少 %s %s 请求，实际 %d 条", method, path, len(records))
	}
	return string(records[index].Body)
}

func newGenerationHarness(t *testing.T) (*testHarness, *fakeAssistant) {
	t.Helper()
	h := newTestHarness(t)
	fake := newFakeAssistant(t)
	h.service.assistant = fake.client()
	return h, fake
}

func decodeSentPreflight(t *testing.T, raw string) (map[string]any, preflightRequestWire) {
	t.Helper()
	var generic map[string]any
	if err := json.Unmarshal([]byte(raw), &generic); err != nil {
		t.Fatal(err)
	}
	var typed preflightRequestWire
	if err := json.Unmarshal([]byte(raw), &typed); err != nil {
		t.Fatal(err)
	}
	return generic, typed
}

func containsGenerationMarker(value string) bool {
	for _, marker := range []string{"_pendingChecks", "_wordDetails", "_current", "_chunk_", "formFormat", "proofImages"} {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return false
}
