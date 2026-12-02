package filingaudit

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestIncompleteComparisonContinuesToSummary 用途 验证跨材料漏项能补齐并继续终审。
// 参数 t 提供合成材料、模型替身和检查点。
// 返回值 无。
func TestIncompleteComparisonContinuesToSummary(t *testing.T) {
	var fallback, summaryCalls atomic.Int32
	var comparedSeparately atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if !bytes.Contains(raw, []byte(`\"stage\":\"cross_check\"`)) {
			if bytes.Contains(raw, []byte(`\"fileReviews\"`)) {
				summaryCalls.Add(1)
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
			if err := writeCheckpointFixture(w, r, &fallback); err != nil {
				t.Error(err)
			}
			return
		}
		var request completionInput
		var payload reviewFollowup
		if err := json.Unmarshal(raw, &request); err != nil || len(request.Messages) != 4 {
			t.Error("跨材料请求缺少续审历史", err)
			return
		}
		body, _ := request.Messages[3].Content.(string)
		if err := json.Unmarshal([]byte(body), &payload); err != nil {
			t.Error(err)
			return
		}
		switch {
		case payload.RuleGroup == "":
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`)
		case payload.RuleGroup == "identity" && len(payload.Rules) > 1:
			provided := slices.DeleteFunc(payload.Rules, func(rule Rule) bool {
				return rule.ID != "object_number"
			})
			writeScopedFixture(w, provided, true)
		default:
			if len(payload.Rules) == 1 && payload.Rules[0].ID == "system_and_unit" {
				comparedSeparately.Store(true)
			}
			writeScopedFixture(w, payload.Rules, true)
		}
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	batch, err := model.AssessWithCheckpoints(t.Context(), checkpointDocuments()[:2], Unit{}, nil, store)
	if err != nil || len(batch.Checks) != 11 || !comparedSeparately.Load() || summaryCalls.Load() == 0 {
		t.Fatalf("跨材料漏项后应补审并完成终审，独立补审 %t，终审请求 %d，结果 %d，错误 %v",
			comparedSeparately.Load(), summaryCalls.Load(), len(batch.Checks), err)
	}
}

// TestIncompleteSummaryGroupRetriesOnlyMissingRules 用途 验证合法但漏项的终审结果可经单项补齐。
// 参数 t 提供终审模型替身、两份材料元数据及原文依据。
// 返回值 无。
func TestIncompleteSummaryGroupRetriesOnlyMissingRules(t *testing.T) {
	var numberCalls, separateCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		var input summaryInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
			t.Error("终审请求格式错误", err)
			return
		}
		body, _ := request.Messages[1].Content.(string)
		if err := json.Unmarshal([]byte(body), &input); err != nil {
			t.Error(err)
			return
		}
		if input.Group == "identity" {
			if len(input.Rules) == 1 {
				separateCalls.Add(1)
			} else {
				input.Rules = slices.DeleteFunc(input.Rules, func(rule Rule) bool {
					return rule.ID != "object_number"
				})
			}
		}
		for _, rule := range input.Rules {
			if rule.ID == "object_number" {
				numberCalls.Add(1)
			}
		}
		writeScopedFixture(w, input.Rules, false)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	store := memoryReviewCheckpoints{results: make(map[string]BatchResult)}
	files := []summaryFile{{Name: "合成备案表.doc", Category: form}, {Name: "合成定级报告.docx", Category: report}}
	results, err := model.requestSummary(t.Context(), files, nil, Rules(), nil, Unit{}, store)
	if err != nil || len(results) != 11 || numberCalls.Load() != 1 || separateCalls.Load() != 4 {
		t.Fatalf("应保留已审编号并只补审其余四项，结果 %d，编号返回次数 %d，补审 %d，错误 %v",
			len(results), numberCalls.Load(), separateCalls.Load(), err)
	}
	for _, result := range results {
		if strings.Contains(result.Message, incompleteSummaryMessage) {
			t.Fatalf("完成的规则仍显示未完成：%s", result.RuleID)
		}
	}
}

// TestTruncatedSingleRuleSummaryRetriesWithMoreOutput 用途 验证终审已拆到单项时仍可恢复截断。
// 参数 t 提供本地模型替身及独立的无证据人工复核结果。
// 返回值 无。
func TestTruncatedSingleRuleSummaryRetriesWithMoreOutput(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request completionInput
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		if requests.Add(1) == 1 {
			if request.MaxTokens != 16384 {
				t.Errorf("首次单项终审额度为 %d", request.MaxTokens)
			}
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`)
			return
		}
		if request.MaxTokens <= 16384 {
			t.Errorf("截断后未提高输出额度：%d", request.MaxTokens)
		}
		writeScopedFixture(w, []Rule{{ID: "business_description"}}, false)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	group := auditRuleGroups[1]
	results, err := model.summarizeBoundedGroup(t.Context(), boundedSummaryGroup{group: group},
		group.selectedRules(), make(map[string]Result))
	if err != nil || requests.Load() != 2 || len(results) != 1 || results[0].RuleID != "business_description" {
		t.Fatalf("单项截断应重试并保留结果，请求 %d，结果 %+v，错误 %v", requests.Load(), results, err)
	}
}

// TestCoverageDistinguishesSummaryAndUnapprovedTopology 用途 验证终审及原图缺口各有实际原因。
// 参数 t 提供已定位的拓扑图、本机 OCR 结果及待核验状态。
// 返回值 无。
func TestCoverageDistinguishesSummaryAndUnapprovedTopology(t *testing.T) {
	const location = "第 11 段 · 内嵌图像 image1.png"
	doc := Document{Kind: report, FileName: "合成报告.docx", AttachmentID: "report",
		Lines:             []Line{{Text: "网络拓扑图", Location: "第 11 段"}},
		LocalTopologyText: []TopologyText{{Location: location, Text: "交换机 接入区"}}}
	batch := BatchResult{comparisonFinished: true,
		Materials: []MaterialReview{{AttachmentID: "report", FileName: doc.FileName, Status: "reviewed"}}}
	checks := make([]Result, 0, len(catalog))
	for _, rule := range catalog {
		checks = append(checks, Result{RuleID: rule.ID, Status: "manual", Message: "原件需核对"})
	}
	for i := range checks {
		if checks[i].RuleID == "assets" {
			ref := doc.evidenceAt(location, "R02 网络拓扑图（内嵌图像）")
			ref.Kind = "image_location"
			checks[i].TopologyStatus, checks[i].Evidence = topologyPending, []Evidence{ref}
		}
	}
	coverage := AuditCoverage([]Document{doc}, batch, checks, false)
	if coverage.Status != "partial" || len(coverage.Gaps) != 2 || coverage.Gaps[0].Location != "汇总终审" ||
		coverage.Gaps[1].Location != location || !strings.Contains(coverage.Gaps[1].Reason, "本机已提取") ||
		!strings.Contains(coverage.Gaps[1].Reason, "缺少已批准的视觉核验区域") {
		t.Fatalf("应分别记录终审缺项和原图未获视觉核验：%+v", coverage.Gaps)
	}
}
