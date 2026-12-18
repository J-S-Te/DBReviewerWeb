package filingassistant

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"
)

type importHistoryPageWire struct {
	Items      []importSummary `json:"items"`
	NextCursor string          `json:"nextCursor"`
}

func TestImportHistorySummaryFieldsAndNoContentLeak(t *testing.T) {
	h, _, _, created, imported, original := createImportedTask(t)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/imports"
	response := h.do(http.MethodGet, base, "")
	if response.Code != http.StatusOK {
		t.Fatalf("导入历史列表失败: %d %s", response.Code, response.Body.String())
	}
	var page importHistoryPageWire
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.NextCursor != "" {
		t.Fatalf("默认列表应返回唯一导入且无下一页: %+v", page)
	}
	item := page.Items[0]
	if item.ImportID != imported.ImportID || item.TaskID != created.TaskID || item.Revision != 1 || item.ObjectIndex != 0 ||
		item.MaterialKind != "filing_form" || item.FileName != "source.docx" || item.FileDigest != digestBytes(original) ||
		item.ExtractionStatus != "extracted" || item.ReviewerRevision != "review-build-test-01" || item.ResourceVersion != generationRV ||
		item.GuideVersion != "2026.2" || item.MappingVersion != "2026.12.1" || item.CreatedAt.IsZero() {
		t.Fatalf("摘要字段不完整: %+v", item)
	}
	var counts extractionProposalCounts
	if err := json.Unmarshal(item.Counts, &counts); err != nil || counts.Total != 10 || counts.Ready != 8 || counts.NeedsReview != 1 || counts.Unsupported != 1 {
		t.Fatalf("摘要 counts 不符合归档: %s %v", item.Counts, err)
	}
	if item.AdoptionStatus != adoptionNeverApplied || item.AppliedRevision != nil || item.AppliedAt != nil || item.UndoneRevision != nil || item.UndoneAt != nil {
		t.Fatalf("未采纳摘要状态错误: %+v", item)
	}
	bodyMap := decodeMap(t, response)
	rawItems := bodyMap["items"].([]any)
	rawSummary := rawItems[0].(map[string]any)
	if rawSummary["adoptionStatus"] != adoptionNeverApplied || len(rawSummary) != 15 {
		t.Fatalf("未采纳摘要不应包含可选状态或遗漏字段: %v", rawSummary)
	}
	for _, forbidden := range []string{"\"proposal\"", "\"proposals\"", "\"extraction\":", "\"mappedFields\"", "\"evidence\"", "\"rawValue\"", "\"normalizedCandidate\"", "\"originalBytes\"", "\"original_bytes\"", "保留的主语", "原件引用", "import-original"} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Fatalf("历史摘要泄漏正文、候选或原件标识: %s", forbidden)
		}
	}
	// 详情保留完整候选，但新增同一状态字段。
	detail := h.do(http.MethodGet, base+"/"+imported.ImportID, "")
	var detailView importView
	if err := json.Unmarshal(detail.Body.Bytes(), &detailView); err != nil || detailView.AdoptionStatus != adoptionNeverApplied || detailView.Proposal == nil {
		t.Fatalf("详情状态或既有候选缺失: %s %v", detail.Body.String(), err)
	}
}

func buildHistoryOrder(items []importSummary) []importSummary {
	ordered := append([]importSummary(nil), items...)
	sort.Slice(ordered, func(left, right int) bool {
		if !ordered[left].CreatedAt.Equal(ordered[right].CreatedAt) {
			return ordered[left].CreatedAt.After(ordered[right].CreatedAt)
		}
		return ordered[left].ImportID > ordered[right].ImportID
	})
	return ordered
}

func TestImportHistoryPaginationOrderCursorAndQueryBoundaries(t *testing.T) {
	h, _, _, created, _, original := createImportSuccessSetup(t)
	createdIDs := make([]string, 0, 5)
	for index := range 5 {
		view := mustImportView(t, uploadImport(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), fmt.Sprintf("history-%d.docx", index), original))
		createdIDs = append(createdIDs, view.ImportID)
	}
	baseTime := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	times := []time.Time{baseTime, baseTime.Add(2 * time.Minute), baseTime.Add(time.Minute), baseTime.Add(2 * time.Minute), baseTime.Add(3 * time.Minute)}
	for index, id := range createdIDs {
		item := h.store.imports[id]
		item.record.CreatedAt = times[index]
		h.store.imports[id] = item
	}
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/imports"
	allResponse := h.do(http.MethodGet, base, "")
	var all importHistoryPageWire
	if err := json.Unmarshal(allResponse.Body.Bytes(), &all); err != nil || allResponse.Code != http.StatusOK {
		t.Fatalf("读取完整历史失败: %d %v", allResponse.Code, err)
	}
	ordered := buildHistoryOrder(all.Items)
	if len(ordered) != 5 {
		t.Fatalf("完整历史条数错误: %d", len(ordered))
	}
	seen := make(map[string]bool)
	cursor := ""
	pageCount := 0
	for {
		path := base + "?limit=2"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		response := h.do(http.MethodGet, path, "")
		if response.Code != http.StatusOK {
			t.Fatalf("第%d页失败: %d %s", pageCount+1, response.Code, response.Body.String())
		}
		var page importHistoryPageWire
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Items) == 0 || len(page.Items) > 2 {
			t.Fatalf("第%d页大小错误: %d", pageCount+1, len(page.Items))
		}
		for _, item := range page.Items {
			if seen[item.ImportID] {
				t.Fatalf("游标分页重复返回 %s", item.ImportID)
			}
			seen[item.ImportID] = true
			if item.ImportID != ordered[len(seen)-1].ImportID {
				t.Fatalf("第%d个摘要顺序错误: got %s want %s", len(seen), item.ImportID, ordered[len(seen)-1].ImportID)
			}
			if item.TaskID != created.TaskID || item.AdoptionStatus != adoptionNeverApplied {
				t.Fatalf("列表项不属于当前任务或摘要状态错误: %+v", item)
			}
		}
		pageCount++
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
		if pageCount > 5 {
			t.Fatal("导入历史分页未终止")
		}
	}
	if len(seen) != 5 || pageCount != 3 {
		t.Fatalf("分页应覆盖5项共3页，实际%d项%d页", len(seen), pageCount)
	}
	// 游标是上一页的位置，不随读取而漂移；重复使用同一游标稳定返回同下一页。
	firstPage := h.do(http.MethodGet, base+"?limit=2", "")
	var first importHistoryPageWire
	_ = json.Unmarshal(firstPage.Body.Bytes(), &first)
	if first.NextCursor == "" {
		t.Fatal("第一页应先于完整遍历取得游标")
	}
	nextOnce := h.do(http.MethodGet, base+"?limit=2&cursor="+url.QueryEscape(first.NextCursor), "")
	nextTwice := h.do(http.MethodGet, base+"?limit=2&cursor="+url.QueryEscape(first.NextCursor), "")
	if nextOnce.Body.String() != nextTwice.Body.String() {
		t.Fatal("同一游标重复读取结果不稳定")
	}
	badQueries := []string{
		"?limit=0", "?limit=101", "?limit=-1", "?limit=01", "?limit=abc", "?limit=",
		"?limit=2&limit=2", "?cursor=not-base64!!", "?cursor=", "?cursor=trailing",
		"?limit=2&limit=3", "?materialKind=invalid", "?materialKind=filing_form&materialKind=filing_form", "?revision=1", "?owner=other", "?cursor=abc&extra=1",
	}
	for _, query := range badQueries {
		response := h.do(http.MethodGet, base+query, "")
		assertCode(t, response, http.StatusBadRequest, "invalid_input")
		if strings.Contains(response.Body.String(), "history-") || strings.Contains(response.Body.String(), "filing_form") {
			t.Fatal("非法列表查询不得回显输入或列表内容")
		}
	}
	// 截断合法游标同样拒绝，不接受部分位置猜测。
	if len(first.NextCursor) > 4 {
		assertCode(t, h.do(http.MethodGet, base+"?cursor="+url.QueryEscape(first.NextCursor[:len(first.NextCursor)-3]), ""), http.StatusBadRequest, "invalid_input")
	}
	// 空查询合法但任务不存在仍是404；合法任务无导入返回 items:[]。
	emptyTask := h.create(t, "op-history-empty-task", "空导入任务", generationContent, generationRV)
	empty := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+emptyTask.TaskID+"/imports?limit=20", "")
	if empty.Code != http.StatusOK || !strings.Contains(empty.Body.String(), `"items":[]`) || strings.Contains(empty.Body.String(), "nextCursor") {
		t.Fatalf("空导入历史响应错误: %d %s", empty.Code, empty.Body.String())
	}
	if detail := h.getTask(t, created.TaskID); detail.CurrentRevision != 1 || len(h.store.applications) != 0 {
		t.Fatal("只读历史列表不得改变任务或采纳批次")
	}
}

func createImportSuccessSetup(t *testing.T) (*testHarness, *fakeReviewer, *fakeAssistant, Receipt, importView, []byte) {
	t.Helper()
	h, reviewer, assistant, original := newImportHarness(t)
	created := h.create(t, "op-history-list-create", "历史列表", generationContent, generationRV)
	return h, reviewer, assistant, created, importView{}, original
}

func TestImportHistoryOwnershipIsolation(t *testing.T) {
	h, _, _, created, imported, original := createImportedTask(t)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/imports"
	missing := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+testUUID()+"/imports", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("不存在任务的列表应404: %d %s", missing.Code, missing.Body.String())
	}
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		response := h.do(http.MethodGet, base, "")
		assertCode(t, response, http.StatusNotFound, "not_found")
		if response.Body.String() != missing.Body.String() {
			t.Fatal("跨账号或跨单位列表泄露任务或导入存在性")
		}
		assertCode(t, h.do(http.MethodGet, base+"/"+imported.ImportID, ""), http.StatusNotFound, "not_found")
	}
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/not-a-uuid/imports", ""), http.StatusNotFound, "not_found")
	h.setAnonymous()
	assertCode(t, h.do(http.MethodGet, base, ""), http.StatusUnauthorized, "authentication_required")
	h.setActor(accessPrincipal(ownerA, unitA))
	second := h.create(t, "op-history-other-task", "另一任务", generationContent, generationRV)
	secondBase := "/api/operator/filing-assistant/tasks/" + second.TaskID + "/imports"
	otherList := h.do(http.MethodGet, secondBase, "")
	if otherList.Code != http.StatusOK || strings.Contains(otherList.Body.String(), imported.ImportID) {
		t.Fatal("同账号另一任务列表不应包含跨任务导入")
	}
	assertCode(t, h.do(http.MethodGet, secondBase+"/"+imported.ImportID, ""), http.StatusNotFound, "not_found")
	// 越权尝试不改动原件、任务或导入归档。
	h.setActor(accessPrincipal(ownerA, unitA))
	if got := h.do(http.MethodGet, base+"/"+imported.ImportID+"/original", ""); got.Code != http.StatusOK || got.Body.String() != string(original) {
		t.Fatal("合法所有者仍应能下载自己的原件")
	}
	if h.getTask(t, created.TaskID).CurrentRevision != 1 || len(h.store.imports) != 1 {
		t.Fatal("只读或越权列表访问不得改变数据")
	}
}
