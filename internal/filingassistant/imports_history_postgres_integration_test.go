package filingassistant

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestImportHistoryPostgresStatusesAndPagination 核对真实 PostgreSQL 下的安全摘要、稳定分页、采纳状态及跨归属隔离。
// 参数 t 需要隔离 PostgreSQL 测试上下文；未配置 DSN 时跳过。
// 返回值 无，摘要字段、排序、游标、最新批次状态或权限不符时失败。
func TestImportHistoryPostgresStatusesAndPagination(t *testing.T) {
	h, pool := newPostgresHarness(t)
	reviewer := newFakeReviewer(t)
	assistant := newFakeAssistant(t)
	assistant.rawProposal = importTestProposals(t, generationRV)
	h.service.reviewer = reviewer.client()
	h.service.assistant = assistant.client()
	original := testDOCX(t, "pg-history-secret-original")
	primary := h.create(t, "op-pg-history-primary", "历史分页任务", generationContent, generationRV)
	primaryBase := "/api/operator/filing-assistant/tasks/" + primary.TaskID + "/imports"
	ids := make([]string, 0, 5)
	for index := range 5 {
		view := mustImportView(t, uploadImport(t, h, primary.TaskID, importRequestJSON(1, "filing_form", nil), fmt.Sprintf("pg-history-%d.docx", index), original))
		ids = append(ids, view.ImportID)
	}
	baseTime := time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)
	times := []time.Time{baseTime, baseTime.Add(2 * time.Minute), baseTime.Add(time.Minute), baseTime.Add(2 * time.Minute), baseTime.Add(3 * time.Minute)}
	for index, id := range ids {
		if _, err := pool.Exec(t.Context(), `UPDATE filing_task_imports SET created_at=$2 WHERE id=$1`, id, times[index]); err != nil {
			t.Fatal(err)
		}
	}
	full := h.do(http.MethodGet, primaryBase, "")
	if full.Code != http.StatusOK {
		t.Fatalf("真实历史列表失败: %d %s", full.Code, full.Body.String())
	}
	var fullPage importHistoryPageWire
	if err := json.Unmarshal(full.Body.Bytes(), &fullPage); err != nil || len(fullPage.Items) != 5 || fullPage.NextCursor != "" {
		t.Fatalf("真实完整历史数量或尾页标记错误: %d %s %v", len(fullPage.Items), full.Body.String(), err)
	}
	expected := buildHistoryOrder(fullPage.Items)
	for index, item := range fullPage.Items {
		if item.ImportID != expected[index].ImportID || item.TaskID != primary.TaskID || item.Revision != 1 || item.ObjectIndex != 0 ||
			item.MaterialKind != "filing_form" || item.FileDigest != digestBytes(original) || item.ExtractionStatus != "extracted" ||
			item.ReviewerRevision != "review-build-test-01" || item.ResourceVersion != generationRV || item.GuideVersion != "2026.2" ||
			item.MappingVersion != "2026.12.1" {
			t.Fatalf("真实摘要通用字段不符: %+v", item)
		}
		if item.AdoptionStatus != adoptionNeverApplied || item.AppliedRevision != nil || item.AppliedAt != nil || item.UndoneRevision != nil || item.UndoneAt != nil {
			t.Fatalf("真实未采纳摘要状态错误: %+v", item)
		}
		var counts extractionProposalCounts
		if err := json.Unmarshal(item.Counts, &counts); err != nil || counts.Total != 10 || counts.Ready != 8 || counts.NeedsReview != 1 || counts.Unsupported != 1 {
			t.Fatalf("真实 counts 摘要错误: %s %v", item.Counts, err)
		}
	}
	timeByID := make(map[string]time.Time, 5)
	nameByID := make(map[string]string, 5)
	for index, id := range ids {
		timeByID[id] = times[index]
		nameByID[id] = fmt.Sprintf("pg-history-%d.docx", index)
	}
	previousTime := time.Time{}
	previousID := ""
	for index, item := range fullPage.Items {
		if item.TaskID != primary.TaskID || !item.CreatedAt.Equal(timeByID[item.ImportID]) || item.FileName != nameByID[item.ImportID] {
			t.Fatalf("真实摘要归属或归档时间不符: %+v", item)
		}
		if index > 0 && (item.CreatedAt.After(previousTime) || (item.CreatedAt.Equal(previousTime) && item.ImportID > previousID)) {
			t.Fatalf("真实摘要未按 createdAt+id 稳定降序: %s(%s) 在 %s(%s) 后", item.ImportID, item.CreatedAt, previousID, previousTime)
		}
		previousTime, previousID = item.CreatedAt, item.ImportID
	}
	for _, forbidden := range []string{"\"proposal\"", "\"proposals\"", "\"extraction\":", "\"mappedFields\"", "\"evidence\"", "\"rawValue\"", "\"originalBytes\"", "\"original_bytes\"", "保留的主语", "原件引用", "pg-history-secret-original"} {
		if strings.Contains(full.Body.String(), forbidden) {
			t.Fatalf("真实历史摘要泄漏正文或原件: %s", forbidden)
		}
	}
	// 不透明游标逐页严格等于稳定排序，不重不漏。
	seen := make(map[string]bool)
	cursor := ""
	pages := 0
	for {
		path := primaryBase + "?limit=2"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		response := h.do(http.MethodGet, path, "")
		if response.Code != http.StatusOK {
			t.Fatalf("真实第%d页失败: %d %s", pages+1, response.Code, response.Body.String())
		}
		var page importHistoryPageWire
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			if seen[item.ImportID] || item.ImportID != expected[len(seen)].ImportID {
				t.Fatalf("真实分页顺序或重复错误，位置%d: %s", len(seen), item.ImportID)
			}
			seen[item.ImportID] = true
		}
		pages++
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
		if pages > 5 {
			t.Fatal("真实分页未终止")
		}
	}
	if len(seen) != 5 || pages != 3 {
		t.Fatalf("真实分页应5项3页: %d/%d", len(seen), pages)
	}
	// 未采纳、已采纳且后续无关编辑、已撤销三种真实状态，列表与详情一致。
	appliedTask := h.create(t, "op-pg-history-applied", "已采纳历史", generationContent, generationRV)
	appliedBase := "/api/operator/filing-assistant/tasks/" + appliedTask.TaskID + "/imports"
	appliedImport := mustImportView(t, uploadImport(t, h, appliedTask.TaskID, importRequestJSON(1, "filing_form", nil), "applied.docx", original))
	if response := postImportAction(t, h, appliedTask.TaskID, appliedImport.ImportID, "apply", applyRequestBody(t, 1, "op-pg-history-apply", "p-object")); response.Code != http.StatusOK {
		t.Fatalf("历史状态准备采纳失败: %d %s", response.Code, response.Body.String())
	}
	// 后续无关修改推进到第三版，列表仍发现该历史且采纳批状态保持 applied。
	_, modified := decodeTaskContent(t, h, appliedTask.TaskID)
	modified.Objects[0].Values["form_t2_04_business_description"] = "后续无关编辑"
	saveModifiedContent(t, h, appliedTask.TaskID, 2, "op-pg-history-unrelated-save", modified)
	checkApplied := func(label string, summary importSummary) {
		t.Helper()
		if summary.ImportID != appliedImport.ImportID || summary.TaskID != appliedTask.TaskID || summary.Revision != 1 || summary.AdoptionStatus != adoptionApplied ||
			summary.AppliedRevision == nil || *summary.AppliedRevision != 2 || summary.AppliedAt == nil || summary.UndoneRevision != nil || summary.UndoneAt != nil {
			t.Fatalf("%s 的 applied 状态错误: %+v", label, summary)
		}
	}
	appliedList := h.do(http.MethodGet, appliedBase, "")
	var appliedPage importHistoryPageWire
	if err := json.Unmarshal(appliedList.Body.Bytes(), &appliedPage); err != nil || len(appliedPage.Items) != 1 {
		t.Fatalf("已采纳历史列表异常: %s %v", appliedList.Body.String(), err)
	}
	checkApplied("列表", appliedPage.Items[0])
	appliedDetail := h.do(http.MethodGet, appliedBase+"/"+appliedImport.ImportID, "")
	var appliedView importView
	if err := json.Unmarshal(appliedDetail.Body.Bytes(), &appliedView); err != nil {
		t.Fatal(err)
	}
	if appliedView.AdoptionStatus != adoptionApplied || appliedView.AppliedRevision == nil || *appliedView.AppliedRevision != 2 || appliedView.AppliedAt == nil || appliedView.UndoneRevision != nil || appliedView.UndoneAt != nil || appliedView.Proposal == nil {
		t.Fatalf("详情 applied 状态错误或丢失候选: %+v", appliedView)
	}
	if !reflect.DeepEqual(appliedView.AppliedRevision, appliedPage.Items[0].AppliedRevision) || !appliedView.AppliedAt.Equal(*appliedPage.Items[0].AppliedAt) {
		t.Fatal("列表与详情的已采纳批次不一致")
	}
	undoneTask := h.create(t, "op-pg-history-undone", "已撤销历史", generationContent, generationRV)
	undoneBase := "/api/operator/filing-assistant/tasks/" + undoneTask.TaskID + "/imports"
	undoneImport := mustImportView(t, uploadImport(t, h, undoneTask.TaskID, importRequestJSON(1, "filing_form", nil), "undone.docx", original))
	if response := postImportAction(t, h, undoneTask.TaskID, undoneImport.ImportID, "apply", applyRequestBody(t, 1, "op-pg-history-undo-apply", "p-object")); response.Code != http.StatusOK {
		t.Fatalf("撤销状态准备采纳失败: %d %s", response.Code, response.Body.String())
	}
	if response := postImportAction(t, h, undoneTask.TaskID, undoneImport.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 2, "operationId": "op-pg-history-undo"})); response.Code != http.StatusOK {
		t.Fatalf("撤销状态准备撤销失败: %d %s", response.Code, response.Body.String())
	}
	undoneList := h.do(http.MethodGet, undoneBase, "")
	var undonePage importHistoryPageWire
	if err := json.Unmarshal(undoneList.Body.Bytes(), &undonePage); err != nil || len(undonePage.Items) != 1 {
		t.Fatalf("已撤销历史列表异常: %s %v", undoneList.Body.String(), err)
	}
	undoneSummary := undonePage.Items[0]
	if undoneSummary.ImportID != undoneImport.ImportID || undoneSummary.AdoptionStatus != adoptionUndone ||
		undoneSummary.AppliedRevision == nil || *undoneSummary.AppliedRevision != 2 || undoneSummary.AppliedAt == nil ||
		undoneSummary.UndoneRevision == nil || *undoneSummary.UndoneRevision != 3 || undoneSummary.UndoneAt == nil ||
		undoneSummary.UndoneAt.Before(*undoneSummary.AppliedAt) {
		t.Fatalf("列表 undone 状态错误: %+v", undoneSummary)
	}
	undoneDetail := h.do(http.MethodGet, undoneBase+"/"+undoneImport.ImportID, "")
	var undoneView importView
	if err := json.Unmarshal(undoneDetail.Body.Bytes(), &undoneView); err != nil {
		t.Fatal(err)
	}
	if undoneView.AdoptionStatus != adoptionUndone || undoneView.UndoneRevision == nil || *undoneView.UndoneRevision != 3 || undoneView.UndoneAt == nil || undoneView.AppliedRevision == nil || *undoneView.AppliedRevision != 2 {
		t.Fatalf("详情 undone 状态错误: %+v", undoneView)
	}
	// 空任务列表是合法空集合而非404；跨账号、跨单位、跨任务才404。
	emptyTask := h.create(t, "op-pg-history-empty", "空历史", generationContent, generationRV)
	empty := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+emptyTask.TaskID+"/imports", "")
	if empty.Code != http.StatusOK || !strings.Contains(empty.Body.String(), `"items":[]`) {
		t.Fatalf("真实空历史响应错误: %d %s", empty.Code, empty.Body.String())
	}
	missing := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+testUUID()+"/imports", "")
	h.setActor(accessPrincipal(ownerB, unitA))
	candidate := h.do(http.MethodGet, primaryBase, "")
	assertCode(t, candidate, http.StatusNotFound, "not_found")
	if candidate.Body.String() != missing.Body.String() {
		t.Fatal("跨账号历史列表泄露存在性")
	}
	h.setActor(accessPrincipal(ownerA, unitB))
	assertCode(t, h.do(http.MethodGet, appliedBase, ""), http.StatusNotFound, "not_found")
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodGet, appliedBase+"/"+undoneImport.ImportID, ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, appliedBase+"/"+ids[0], ""), http.StatusNotFound, "not_found")
	// 真实数据库测试创建的导入集合不受只读列表影响。
	var primaryCount int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_imports WHERE task_id=$1`, primary.TaskID).Scan(&primaryCount); err != nil || primaryCount != 5 {
		t.Fatalf("真实只读列表改变了导入归档: %d %v", primaryCount, err)
	}
}
