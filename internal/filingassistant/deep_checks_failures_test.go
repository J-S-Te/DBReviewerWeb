package filingassistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDeepCheckProviderFailuresNeverArchive(t *testing.T) {
	h, assistant, reviewer, _, _ := newDeepHarness(t, true)
	created := h.create(t, "op-deep-provider-errors", "故障边界", generationContent, generationRV)
	path := deepCheckPath(created.TaskID)
	for _, tc := range []struct {
		name, code, message, field string
		status, upstream           int
	}{
		{"assistant unavailable", "assistant_unavailable", "导出服务暂不可用", "assistant", http.StatusServiceUnavailable, http.StatusServiceUnavailable},
		{"assistant timeout", "assistant_timeout", "导出服务超时", "assistant", http.StatusGatewayTimeout, http.StatusGatewayTimeout},
		{"assistant failed", "assistant_failed", "导出服务异常", "assistant", http.StatusBadGateway, http.StatusBadGateway},
		{"reviewer forbidden status", "reviewer_unavailable", "审核服务暂不可用", "reviewer", http.StatusServiceUnavailable, http.StatusForbidden},
		{"reviewer rate limited", "reviewer_unavailable", "审核服务暂不可用", "reviewer", http.StatusServiceUnavailable, http.StatusTooManyRequests},
		{"reviewer 500", "reviewer_unavailable", "审核服务暂不可用", "reviewer", http.StatusServiceUnavailable, http.StatusInternalServerError},
		{"reviewer 503", "reviewer_unavailable", "审核服务暂不可用", "reviewer", http.StatusServiceUnavailable, http.StatusServiceUnavailable},
		{"reviewer 504", "reviewer_timeout", "审核服务超时", "reviewer", http.StatusGatewayTimeout, http.StatusGatewayTimeout},
		{"reviewer 400", "reviewer_failed", "审核服务异常", "reviewer", http.StatusBadGateway, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assistant.exportStatus = 0
			reviewer.set(deepSuccessEvents(t, true), 0, "application/x-ndjson")
			if tc.field == "assistant" {
				assistant.exportStatus = tc.upstream
			} else {
				reviewer.set(nil, tc.upstream, "")
			}
			beforeReviewer, beforeExports := reviewer.count(), assistant.count(http.MethodPost, "/v1/documents/export")
			response := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
			assertCode(t, response, tc.status, tc.code)
			if tc.field == "assistant" && reviewer.count() != beforeReviewer {
				t.Fatal("导出失败不得调用审核")
			}
			if tc.field == "reviewer" && assistant.count(http.MethodPost, "/v1/documents/export") != beforeExports+1 {
				t.Fatal("审核失败前的导出调用计数应恰增一次")
			}
			if len(h.store.deepChecks) != 0 || len(h.store.tasks) != 1 || len(h.getTask(t, created.TaskID).Content) == 0 {
				t.Fatal("提供方失败不得归档伪检查、伪成功或改动草稿")
			}
		})
	}
	assistant.exportStatus = 0
	// HTTP200但非NDJSON或压缩包格式损坏，均为502且不落库。
	reviewer.set(deepSuccessEvents(t, true), 0, "application/json")
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusBadGateway, "reviewer_failed")
	assistant.archive = []byte("not-a-zip")
	reviewer.set(deepSuccessEvents(t, true), 0, "application/x-ndjson")
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusBadGateway, "assistant_failed")
	if len(h.store.deepChecks) != 0 {
		t.Fatal("异常协议不得生成检查记录")
	}
}

func TestDeepCheckInvalidNDJSONEventsNeverArchive(t *testing.T) {
	h, _, reviewer, _, _ := newDeepHarness(t, false)
	created := h.create(t, "op-deep-invalid-events", "非法事件", generationContent, generationRV)
	path := deepCheckPath(created.TaskID)
	valid := deepSuccessEvents(t, false)
	progress := json.RawMessage(`{"version":1,"type":"progress","stage":"local_rules","total":0}`)
	cases := []struct {
		name string
		raw  []byte
	}{
		{"malformed json", []byte(`{"version":1,"type":`)},
		{"empty stream", []byte{}},
		{"wrong version", []byte(`{"version":2,"type":"progress","stage":"local_rules","total":0}` + "\n")},
		{"error event", []byte(`{"version":1,"type":"error"}` + "\n")},
		{"usage event without model authorization", []byte(`{"version":1,"type":"usage","usage":{"stage":"deepseek"}}` + "\n")},
		{"unknown model delta event", []byte(`{"version":1,"type":"delta","text":"INTERNAL_MODEL_DELTA_MARKER"}` + "\n")},
		{"no final result", append(append([]byte(nil), progress...), '\n')},
		{"null result", []byte(`{"version":1,"type":"result","result":null}` + "\n")},
		{"event after final result", append(append([]byte(nil), valid...), append(progress, '\n')...)},
		{"duplicate final result", append(append([]byte(nil), valid...), valid...)},
	}
	makeTerminal := func(mutate func(map[string]any)) []byte {
		terminal := deepTerminalFixture("complete", "complete", false)
		mutate(terminal)
		return deepRawEvents(t, terminal)
	}
	cases = append(cases,
		struct {
			name string
			raw  []byte
		}{"model mode despite flags", makeTerminal(func(term map[string]any) { term["mode"] = "model" })},
		struct {
			name string
			raw  []byte
		}{"model calls despite flags", makeTerminal(func(term map[string]any) { term["calls"] = 1 })},
		struct {
			name string
			raw  []byte
		}{"unknown coverage status", makeTerminal(func(term map[string]any) { term["coverage"].(map[string]any)["status"] = "unknown" })},
		struct {
			name string
			raw  []byte
		}{"unknown comprehensive status", makeTerminal(func(term map[string]any) { term["comprehensive"].(map[string]any)["status"] = "failed" })},
		struct {
			name string
			raw  []byte
		}{"negative reviewed count", makeTerminal(func(term map[string]any) { term["comprehensive"].(map[string]any)["reviewed"] = -1 })},
		struct {
			name string
			raw  []byte
		}{"unresolved over reviewed", makeTerminal(func(term map[string]any) { term["comprehensive"].(map[string]any)["unresolved"] = 99 })},
		struct {
			name string
			raw  []byte
		}{"issue missing id", makeTerminal(func(term map[string]any) {
			term["issues"] = []any{map[string]any{"message": "缺少标识", "kind": "defect", "status": "open"}}
		})},
		struct {
			name string
			raw  []byte
		}{"conclusion missing id", makeTerminal(func(term map[string]any) {
			term["coverage"].(map[string]any)["conclusions"] = []any{map[string]any{"title": "缺少标识", "conclusion": "defect"}}
		})},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reviewer.set(tc.raw, 0, "application/x-ndjson")
			response := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
			assertCode(t, response, http.StatusBadGateway, "reviewer_failed")
			if strings.Contains(response.Body.String(), "INTERNAL_MODEL_DELTA_MARKER") {
				t.Fatal("拒绝的模型流不得回显到响应")
			}
			if len(h.store.deepChecks) != 0 {
				t.Fatal("不合法事件不得保存检查或伪通过")
			}
		})
	}
	if reviewer.count() != len(cases) || len(h.getTask(t, created.TaskID).Content) == 0 || h.getTask(t, created.TaskID).CurrentRevision != 1 {
		t.Fatal("非法事件应逐次真正调用审核，且不得改变任务")
	}
}

func TestDeepReviewerClientTimeoutIsClassified(t *testing.T) {
	fake := newFakeDeepReviewer(t)
	archive, form, report := deepArchive(t, "timeout-form", "timeout-report", false)
	_ = archive
	fake.set(deepSuccessEvents(t, false), 0, "application/x-ndjson")
	fake.mu.Lock()
	fake.delay = 250 * time.Millisecond
	fake.mu.Unlock()
	gateway := newReviewerClient(fake.server.URL, fake.token).(deepReviewerGateway)
	manifest := deepAuditManifest{ReviewProfile: deepReviewProfile, Level: 0, AuthorizeText: false, AuthorizeImages: false, Attachments: []deepAuditAttachment{{ID: deepFormAttachment, Kind: "filing_form"}, {ID: deepReportAttachment, Kind: "classification_report"}}}
	attachments := []deepAuditAttachment{{ID: deepFormAttachment, Kind: "filing_form", FileName: deepFormDOCXName, Data: form}, {ID: deepReportAttachment, Kind: "classification_report", FileName: deepReportDOCXName, Data: report}}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	_, err := gateway.auditComprehensive(ctx, manifest, attachments)
	if !errors.Is(err, errDeepReviewerTimeout) {
		t.Fatalf("真实HTTP超时必须分类为深度审核超时: %v", err)
	}
}

func TestDeepCheckUnavailableConfigurationsAndQuota(t *testing.T) {
	// 无审核适配器时只返回503，不调用导出。
	h, assistant, reviewer, _, _ := newDeepHarness(t, true)
	created := h.create(t, "op-deep-config", "配置边界", generationContent, generationRV)
	path := deepCheckPath(created.TaskID)
	h.service.deepReviewer = nil
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusServiceUnavailable, "reviewer_unavailable")
	if assistant.count(http.MethodPost, "/v1/documents/export") != 0 || reviewer.count() != 0 || len(h.store.deepChecks) != 0 {
		t.Fatal("未配置审核不得导出或归档伪成功")
	}
	// 无助手资源时明确503，不调用审核。
	h.service.deepReviewer = reviewer.gateway()
	h.service.assistant = nil
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusServiceUnavailable, "assistant_unavailable")
	if reviewer.count() != 0 || len(h.store.deepChecks) != 0 {
		t.Fatal("未配置助手不得调用审核或归档")
	}
	// 每任务100条：满额早期门禁不调用导出/审核；另一任务独立；权威存储检查同样拒绝。
	h2, assistant2, reviewer2, _, _ := newDeepHarness(t, true)
	full := h2.create(t, "op-deep-quota", "配额满", generationContent, generationRV)
	for range maxDeepChecksPerTask {
		id := testUUID()
		h2.store.deepChecks[id] = memoryDeepCheck{unitID: unitA, ownerID: ownerA, record: storedDeepCheck{ID: id, TaskID: full.TaskID}}
	}
	assertQuotaResponse(t, h2.do(http.MethodPost, deepCheckPath(full.TaskID), deepRequestBody(t, 1, nil)), quotaDimensionDeepChecks, maxDeepChecksPerTask)
	if assistant2.count(http.MethodPost, "/v1/documents/export") != 0 || reviewer2.count() != 0 || len(h2.store.deepChecks) != maxDeepChecksPerTask {
		t.Fatal("记录已满应在上传导出与审核前拒绝且不新增记录")
	}
	_, err := h2.store.createDeepCheck(t.Context(), unitA, ownerA, storedDeepCheck{TaskID: full.TaskID, Revision: 1})
	var exceeded *quotaExceeded
	if !errors.As(err, &exceeded) || exceeded.Dimension != quotaDimensionDeepChecks || exceeded.Limit != maxDeepChecksPerTask || len(h2.store.deepChecks) != maxDeepChecksPerTask {
		t.Fatalf("权威归档配额必须拒绝且不改数量: %v", err)
	}
	independent := h2.create(t, "op-deep-quota-other", "独立任务", generationContent, generationRV)
	if response := h2.do(http.MethodPost, deepCheckPath(independent.TaskID), deepRequestBody(t, 1, nil)); response.Code != http.StatusCreated {
		t.Fatalf("另一任务不应被其任务配额误拒: %d %s", response.Code, response.Body.String())
	}
	if reviewer2.count() != 1 || len(h2.store.deepChecks) != maxDeepChecksPerTask+1 {
		t.Fatal("另一任务应形成独立记录")
	}
}
