package filingassistant

import (
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"
)

type deepHistoryPageWire struct {
	Items      []deepCheckSummary `json:"items"`
	NextCursor string             `json:"nextCursor"`
}

func seedMemoryDeepHistoryCheck(t *testing.T, h *testHarness, taskID string, revision int64, objectIndex int, rv string, status string, reviewed, unresolved, gaps, limitations int, marker string, createdAt time.Time) string {
	t.Helper()
	id := testUUID()
	result := deepCheckResult{Status: status, Coverage: deepCheckCoverage{Status: status, Gaps: make([]deepCheckGap, gaps), Limitations: make([]string, limitations), Reviewed: reviewed, Unresolved: unresolved},
		Conclusions: []deepCheckConclusion{{ID: "conclusion-secret", Title: "TITLE_SECRET_" + marker, Conclusion: "defect", Reason: "REASON_SECRET_" + marker, Evidence: []deepCheckEvidence{{Quote: "QUOTE_SECRET_" + marker}}}}, Issues: []deepCheckIssue{{IssueID: "issue-secret", Kind: "defect", Status: "open", Message: "MESSAGE_SECRET_" + marker, Source: "local_rules", Evidence: []deepCheckEvidence{{Quote: "QUOTE_SECRET_" + marker}}}}}
	for index := range result.Coverage.Gaps {
		result.Coverage.Gaps[index] = deepCheckGap{Kind: "visual_unverified", Reason: "GAP_REASON_SECRET_" + marker}
	}
	for index := range result.Coverage.Limitations {
		result.Coverage.Limitations[index] = "LIMITATION_SECRET_" + marker
	}
	h.store.deepChecks[id] = memoryDeepCheck{unitID: unitA, ownerID: ownerA, record: storedDeepCheck{ID: id, TaskID: taskID, Revision: revision, ObjectIndex: objectIndex, ResourceVersion: rv, InputDigest: digestBytes([]byte("input" + id)), ResultDigest: digestBytes([]byte("result" + id)), Result: result, CreatedAt: createdAt}}
	return id
}

func TestDeepCheckHistorySummaryFieldsNoPayloadAndPagination(t *testing.T) {
	h := newTestHarness(t)
	if h.service.deepReviewer != nil || h.service.assistant != nil {
		t.Fatal("历史只读列表不应依赖或调用任何提供方")
	}
	created := h.create(t, "op-deep-history-list", "深度历史", generationContent, generationRV)
	base := deepCheckPath(created.TaskID)
	baseTime := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	ids := []string{
		seedMemoryDeepHistoryCheck(t, h, created.TaskID, 1, 0, generationRV, deepCheckComplete, 4, 0, 0, 0, "A", baseTime),
		seedMemoryDeepHistoryCheck(t, h, created.TaskID, 1, 1, generationRV, deepCheckPartial, 4, 1, 1, 1, "B", baseTime.Add(2*time.Minute)),
		seedMemoryDeepHistoryCheck(t, h, created.TaskID, 2, 0, generationRV, deepCheckPartial, 7, 2, 2, 3, "C", baseTime.Add(time.Minute)),
		seedMemoryDeepHistoryCheck(t, h, created.TaskID, 1, 1, generationRV, deepCheckComplete, 3, 0, 0, 0, "D", baseTime.Add(2*time.Minute)),
		seedMemoryDeepHistoryCheck(t, h, created.TaskID, 2, 0, generationRV, deepCheckComplete, 9, 0, 0, 0, "E", baseTime.Add(3*time.Minute)),
	}
	expectedIDs := append([]string(nil), ids...)
	sort.Slice(expectedIDs, func(i, j int) bool {
		left, right := h.store.deepChecks[expectedIDs[i]].record, h.store.deepChecks[expectedIDs[j]].record
		if !left.CreatedAt.Equal(right.CreatedAt) {
			return left.CreatedAt.After(right.CreatedAt)
		}
		return left.ID > right.ID
	})
	allResp := h.do(http.MethodGet, base, "")
	if allResp.Code != http.StatusOK || allResp.Header().Get("Cache-Control") != "no-store" || allResp.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("摘要列表响应错误: %d %s", allResp.Code, allResp.Body.String())
	}
	var all deepHistoryPageWire
	if err := json.Unmarshal(allResp.Body.Bytes(), &all); err != nil || len(all.Items) != 5 || all.NextCursor != "" {
		t.Fatalf("默认列表应5项无下一页: %s %v", allResp.Body.String(), err)
	}
	for index, item := range all.Items {
		if item.CheckID != expectedIDs[index] || item.Kind != deepCheckKind || item.CreatedAt.IsZero() || item.ResourceVersion != generationRV {
			t.Fatalf("摘要排序或通用字段错误: %+v", item)
		}
	}
	// 摘要是公开白名单：结论/问题/证据/原因/limitations正文及taskId均不出现。
	rawText := allResp.Body.String()
	for _, forbidden := range []string{"TITLE_SECRET", "REASON_SECRET", "QUOTE_SECRET", "MESSAGE_SECRET", "GAP_REASON_SECRET", "LIMITATION_SECRET", "conclusion-secret", "issue-secret", "taskId", "resultDigest", "inputDigest", "passed", "approved"} {
		if strings.Contains(rawText, forbidden) {
			t.Fatalf("摘要泄漏正文、内部或禁止字段 %s: %s", forbidden, rawText)
		}
	}
	bodyMap := decodeMap(t, allResp)
	if len(bodyMap) != 1 {
		t.Fatalf("无下一页时顶层仅items: %v", bodyMap)
	}
	first := bodyMap["items"].([]any)[0].(map[string]any)
	if len(first) != 8 {
		t.Fatalf("摘要必须恰8字段: %v", first)
	}
	for _, key := range []string{"checkId", "kind", "revision", "objectIndex", "resourceVersion", "status", "coverage", "createdAt"} {
		if _, ok := first[key]; !ok {
			t.Fatalf("缺摘要字段%s", key)
		}
	}
	for _, item := range all.Items {
		cov := item.Coverage
		if cov.Status != item.Status || cov.Reviewed == nil || cov.Unresolved == nil || cov.GapCount == nil || cov.LimitationCount == nil {
			t.Fatalf("明文字段摘要计数应完整: %+v", item)
		}
		switch item.CheckID {
		case ids[1]:
			if item.Revision != 1 || item.ObjectIndex != 1 || item.Status != deepCheckPartial || *cov.Reviewed != 4 || *cov.Unresolved != 1 || *cov.GapCount != 1 || *cov.LimitationCount != 1 {
				t.Fatalf("partial摘要不符: %+v", item)
			}
		case ids[2]:
			if item.Revision != 2 || item.ObjectIndex != 0 || item.Status != deepCheckPartial || *cov.Reviewed != 7 || *cov.Unresolved != 2 || *cov.GapCount != 2 || *cov.LimitationCount != 3 {
				t.Fatalf("旧修订partial摘要不符: %+v", item)
			}
		}
	}
	// 分页 limit=2 严格按 createdAt DESC,checkId DESC，稳定不重不漏；旧修订/对象归档均保留并标明原快照。
	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		path := base + "?limit=2"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		resp := h.do(http.MethodGet, path, "")
		if resp.Code != http.StatusOK {
			t.Fatalf("第%d页失败: %d %s", pages+1, resp.Code, resp.Body.String())
		}
		var page deepHistoryPageWire
		if err := json.Unmarshal(resp.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			if seen[item.CheckID] || item.CheckID != expectedIDs[len(seen)] {
				t.Fatalf("分页重复或顺序错误 at %d: %s", len(seen), item.CheckID)
			}
			seen[item.CheckID] = true
		}
		pages++
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
		if pages > 5 {
			t.Fatal("分页未终止")
		}
	}
	if len(seen) != 5 || pages != 3 {
		t.Fatalf("分页应5项3页: %d/%d", len(seen), pages)
	}
	// 同游标重复读取稳定。
	firstPage := h.do(http.MethodGet, base+"?limit=2", "")
	var firstWire deepHistoryPageWire
	_ = json.Unmarshal(firstPage.Body.Bytes(), &firstWire)
	nextA := h.do(http.MethodGet, base+"?limit=2&cursor="+url.QueryEscape(firstWire.NextCursor), "")
	nextB := h.do(http.MethodGet, base+"?limit=2&cursor="+url.QueryEscape(firstWire.NextCursor), "")
	if nextA.Code != http.StatusOK || nextA.Body.String() != nextB.Body.String() {
		t.Fatal("同一游标重复读取结果不稳定")
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?limit=-1", "?limit=01", "?limit=abc", "?limit=", "?limit=2&limit=2", "?cursor=not-base64!!", "?cursor=", "?revision=1", "?status=complete", "?objectIndex=0", "?owner=other", "?limit=2&extra=1"} {
		bad := h.do(http.MethodGet, base+query, "")
		assertCode(t, bad, http.StatusBadRequest, "invalid_input")
		if strings.Contains(bad.Body.String(), "TITLE_SECRET") || strings.Contains(bad.Body.String(), "deep_check") {
			t.Fatal("非法查询不得回显摘要或正文")
		}
	}
	if len(firstWire.NextCursor) > 4 {
		assertCode(t, h.do(http.MethodGet, base+"?cursor="+url.QueryEscape(firstWire.NextCursor[:len(firstWire.NextCursor)-3]), ""), http.StatusBadRequest, "invalid_input")
	}
	if detail := h.do(http.MethodGet, base+"/"+ids[1], ""); detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), "TITLE_SECRET_B") || !strings.Contains(detail.Body.String(), "GAP_REASON_SECRET_B") {
		t.Fatal("GET详情必须保持完整且不因新增列表改变")
	}
}

func TestDeepCheckHistoryOwnershipEmptyAndAuth(t *testing.T) {
	h := newTestHarness(t)
	created := h.create(t, "op-deep-history-owner", "归属", generationContent, generationRV)
	base := deepCheckPath(created.TaskID)
	empty := h.do(http.MethodGet, base+"?limit=20", "")
	if empty.Code != http.StatusOK || !strings.Contains(empty.Body.String(), `"items":[]`) || strings.Contains(empty.Body.String(), "nextCursor") {
		t.Fatalf("合法任务空历史应items数组且无cursor: %d %s", empty.Code, empty.Body.String())
	}
	missing := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+testUUID()+"/deep-checks", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("不存在任务应404: %d %s", missing.Code, missing.Body.String())
	}
	seedMemoryDeepHistoryCheck(t, h, created.TaskID, 1, 0, generationRV, deepCheckComplete, 1, 0, 0, 0, "OWN", time.Now().UTC())
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		response := h.do(http.MethodGet, base, "")
		assertCode(t, response, http.StatusNotFound, "not_found")
		if response.Body.String() != missing.Body.String() {
			t.Fatal("跨归属列表泄露任务或数量")
		}
	}
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/not-a-uuid/deep-checks", ""), http.StatusNotFound, "not_found")
	other := h.create(t, "op-deep-history-other", "另一任务", generationContent, generationRV)
	otherResp := h.do(http.MethodGet, deepCheckPath(other.TaskID), "")
	if otherResp.Code != http.StatusOK || !strings.Contains(otherResp.Body.String(), `"items":[]`) || strings.Contains(otherResp.Body.String(), "OWN") {
		t.Fatal("另一任务历史必须隔离为空")
	}
	h.setAnonymous()
	assertCode(t, h.do(http.MethodGet, base, ""), http.StatusUnauthorized, "authentication_required")
	h.setActor(accessPrincipal(ownerA, unitA))
	if len(h.store.deepChecks) != 1 || h.getTask(t, created.TaskID).CurrentRevision != 1 {
		t.Fatal("历史列表只读不得改变归档或任务")
	}
}
