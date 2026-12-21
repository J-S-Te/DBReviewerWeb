package filingassistant

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"grade-business/internal/access"
)

type importFilterFixtureItem struct {
	id                             string
	material, extraction, adoption string
	object                         int
	createdAt                      time.Time
}

func newImportFilterFixture(t *testing.T) (*testHarness, string, []importFilterFixtureItem) {
	t.Helper()
	h := newTestHarness(t)
	created := h.create(t, "op-import-filter-create", "导入筛选夹具", generationContent, generationRV)
	baseTime := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	defs := []struct {
		material, extraction, adoption string
		object                         int
	}{
		{"filing_form", "extracted", adoptionNeverApplied, 0},
		{"filing_form", "partial", adoptionApplied, 0},
		{"filing_form", "ambiguous", adoptionUndone, 1},
		{"classification_report", "extracted", adoptionNeverApplied, 1},
		{"classification_report", "failed", adoptionApplied, 0},
		{"filing_form", "unsupported", adoptionApplied, 1}, // 曾有旧undone批次，但最新批次重新applied。
		{"classification_report", "partial", adoptionUndone, 0},
		{"filing_form", "extracted", adoptionUndone, 1},
		{"filing_form", "extracted", adoptionUndone, 1},
	}
	items := make([]importFilterFixtureItem, 0, len(defs))
	for index, def := range defs {
		id := testUUID()
		at := baseTime.Add(time.Duration(index) * time.Minute)
		record := importRecord{ID: id, TaskID: created.TaskID, Revision: 1, ObjectIndex: def.object, MaterialKind: def.material, FileName: fmt.Sprintf("filter-%d.docx", index), FileDigest: strings.Repeat("ab", 32), ExtractionStatus: def.extraction, Counts: json.RawMessage(`{"total":0}`), CreatedAt: at}
		h.store.imports[id] = memoryImport{unitID: unitA, ownerID: ownerA, record: record, original: []byte("not-returned")}
		items = append(items, importFilterFixtureItem{id: id, material: def.material, extraction: def.extraction, adoption: def.adoption, object: def.object, createdAt: at})
		if def.adoption == adoptionApplied {
			h.store.applications = append(h.store.applications, memoryApplication{unitID: unitA, ownerID: ownerA, taskID: created.TaskID, application: importApplication{ID: testUUID(), ImportID: id, ResultRevision: 1}, createdAt: at.Add(10 * time.Minute)})
			if index == 5 { // 注入更早的已撤销批次，最新批次仍必须是applied。
				undoneAt := at.Add(5 * time.Minute)
				rev := int64(2)
				h.store.applications = append([]memoryApplication{{unitID: unitA, ownerID: ownerA, taskID: created.TaskID, application: importApplication{ID: testUUID(), ImportID: id, ResultRevision: 1}, createdAt: at.Add(4 * time.Minute), undone: true, undoneAt: &undoneAt, undoneRevision: &rev}}, h.store.applications...)
			}
		}
		if def.adoption == adoptionUndone {
			undoneAt := at.Add(8 * time.Minute)
			rev := int64(2)
			h.store.applications = append(h.store.applications, memoryApplication{unitID: unitA, ownerID: ownerA, taskID: created.TaskID, application: importApplication{ID: testUUID(), ImportID: id, ResultRevision: 1}, createdAt: at.Add(7 * time.Minute), undone: true, undoneAt: &undoneAt, undoneRevision: &rev})
		}
	}
	return h, "/api/operator/filing-assistant/tasks/" + created.TaskID + "/imports", items
}

func importFilterMatches(item importSummary, itemDef importFilterFixtureItem, query url.Values) bool {
	_ = itemDef
	if v := query.Get("materialKind"); v != "" && item.MaterialKind != v {
		return false
	}
	if v := query.Get("extractionStatus"); v != "" && item.ExtractionStatus != v {
		return false
	}
	if v := query.Get("adoptionStatus"); v != "" && item.AdoptionStatus != v {
		return false
	}
	if v := query.Get("objectIndex"); v != "" && fmt.Sprint(item.ObjectIndex) != v {
		return false
	}
	return true
}

func TestImportHistoryServerFiltersSingleANDAndEmptyMemory(t *testing.T) {
	h, base, fixture := newImportFilterFixture(t)
	baseline := h.do(http.MethodGet, base, "")
	if baseline.Code != http.StatusOK {
		t.Fatalf("默认无筛选失败: %d %s", baseline.Code, baseline.Body.String())
	}
	var all importHistoryPageWire
	if err := json.Unmarshal(baseline.Body.Bytes(), &all); err != nil {
		t.Fatal(err)
	}
	if len(all.Items) != len(fixture) || all.NextCursor != "" {
		t.Fatalf("默认必须返回全部且原分页行为: %d cursor=%q", len(all.Items), all.NextCursor)
	}
	byID := map[string]importFilterFixtureItem{}
	for _, item := range fixture {
		byID[item.id] = item
	}
	for _, got := range all.Items {
		expected := byID[got.ImportID]
		if got.MaterialKind != expected.material || got.ExtractionStatus != expected.extraction || got.AdoptionStatus != expected.adoption || got.ObjectIndex != expected.object {
			t.Fatalf("夹具/响应状态不符 %s: %+v expected=%+v", got.ImportID, got, expected)
		}
	}
	testCases := []struct{ name, query string }{
		{"material filing form", "materialKind=filing_form"}, {"material classification report", "materialKind=classification_report"},
		{"extracted", "extractionStatus=extracted"}, {"partial", "extractionStatus=partial"}, {"ambiguous", "extractionStatus=ambiguous"}, {"unsupported", "extractionStatus=unsupported"}, {"failed", "extractionStatus=failed"},
		{"never applied", "adoptionStatus=never_applied"}, {"applied including re-applied", "adoptionStatus=applied"}, {"undone", "adoptionStatus=undone"},
		{"object zero", "objectIndex=0"}, {"object one", "objectIndex=1"},
		{"material+extraction", "materialKind=filing_form&extractionStatus=extracted"},
		{"material+adoption", "materialKind=filing_form&adoptionStatus=applied"},
		{"extraction+object", "extractionStatus=extracted&objectIndex=1"},
		{"all four match one", "adoptionStatus=never_applied&objectIndex=1&materialKind=classification_report&extractionStatus=extracted"},
		{"all four empty", "materialKind=classification_report&extractionStatus=failed&adoptionStatus=undone&objectIndex=1"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			values, err := url.ParseQuery(tc.query)
			if err != nil {
				t.Fatal(err)
			}
			response := h.do(http.MethodGet, base+"?"+tc.query, "")
			if response.Code != http.StatusOK {
				t.Fatalf("筛选失败: %d %s", response.Code, response.Body.String())
			}
			var page importHistoryPageWire
			if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			expected := make([]string, 0)
			for _, item := range all.Items {
				if importFilterMatches(item, byID[item.ImportID], values) {
					expected = append(expected, item.ImportID)
				}
			}
			got := make([]string, 0, len(page.Items))
			for _, item := range page.Items {
				got = append(got, item.ImportID)
				if !importFilterMatches(item, byID[item.ImportID], values) {
					t.Fatalf("返回不满足AND筛选的项: %+v query=%s", item, tc.query)
				}
				if item.TaskID == "" || len(item.Counts) == 0 {
					t.Fatal("原摘要包装缺失")
				}
			}
			if !reflect.DeepEqual(got, expected) {
				t.Fatalf("筛选结果不符 query=%s got=%v want=%v", tc.query, got, expected)
			}
			if len(expected) == 0 {
				if !strings.Contains(response.Body.String(), `"items":[]`) || strings.Contains(response.Body.String(), "nextCursor") {
					t.Fatalf("空结果必须items:[]且无cursor: %s", response.Body.String())
				}
			} else if strings.Contains(response.Body.String(), "original") || strings.Contains(response.Body.String(), "proposal\":") {
				t.Fatal("筛选响应不得泄漏原件/候选内部内容")
			}
			t.Logf("%s => %d items", tc.query, len(got))
		})
	}
}

func TestImportHistoryFilterPaginationCursorBindingTamperAndNoWrites(t *testing.T) {
	h, base, _ := newImportFilterFixture(t)
	fullResp := h.do(http.MethodGet, base, "")
	var full importHistoryPageWire
	_ = json.Unmarshal(fullResp.Body.Bytes(), &full)
	task := h.store.tasks[full.Items[0].TaskID]
	beforeUpdated := task.updatedAt
	beforeRevisions := len(task.revisions)
	beforeImports := len(h.store.imports)
	beforeApps := len(h.store.applications)
	beforeRequests := len(h.store.requests)
	collectAll := func(values url.Values) ([]string, int) {
		t.Helper()
		seen := []string{}
		idSeen := map[string]bool{}
		cursor := ""
		pages := 0
		for {
			q := url.Values{}
			for k, v := range values {
				q[k] = append([]string(nil), v...)
			}
			q.Set("limit", "2")
			if cursor != "" {
				q.Set("cursor", cursor)
			}
			r := h.do(http.MethodGet, base+"?"+q.Encode(), "")
			if r.Code != http.StatusOK {
				t.Fatalf("分页失败 %v: %d %s", q, r.Code, r.Body.String())
			}
			var page importHistoryPageWire
			if err := json.Unmarshal(r.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			for _, item := range page.Items {
				if idSeen[item.ImportID] {
					t.Fatalf("筛选分页重复 %s", item.ImportID)
				}
				idSeen[item.ImportID] = true
				if !importFilterMatches(item, importFilterFixtureItem{}, q) {
					t.Fatalf("分页项不满足筛选: %+v %v", item, q)
				}
				seen = append(seen, item.ImportID)
			}
			pages++
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
			if pages > 10 {
				t.Fatal("筛选分页不终止")
			}
		}
		return seen, pages
	}
	for _, raw := range []string{"materialKind=filing_form", "adoptionStatus=applied", "materialKind=filing_form&adoptionStatus=applied", "objectIndex=1"} {
		values, _ := url.ParseQuery(raw)
		expected := []string{}
		for _, item := range full.Items {
			if importFilterMatches(item, importFilterFixtureItem{}, values) {
				expected = append(expected, item.ImportID)
			}
		}
		got, pages := collectAll(values)
		if !reflect.DeepEqual(got, expected) {
			t.Fatalf("过滤分页重漏 query=%s got=%v want=%v", raw, got, expected)
		}
		if len(expected) == 0 || pages < 1 {
			t.Fatalf("过滤分页无结果 query=%s", raw)
		}
		t.Logf("%s: %d项/%d页", raw, len(got), pages)
	}
	// 参数顺序/等价编码不影响绑定，limit不属于筛选绑定；同一cursor可继续分页。
	firstFiltered := h.do(http.MethodGet, base+"?limit=2&materialKind=filing_form", "")
	var first importHistoryPageWire
	_ = json.Unmarshal(firstFiltered.Body.Bytes(), &first)
	if first.NextCursor == "" {
		t.Fatal("筛选首页应有cursor")
	}
	expectedFiltered := []string{}
	for _, item := range full.Items {
		if item.MaterialKind == "filing_form" {
			expectedFiltered = append(expectedFiltered, item.ImportID)
		}
	}
	reordered := h.do(http.MethodGet, base+"?materialKind=%66iling_form&limit=1&cursor="+url.QueryEscape(first.NextCursor), "")
	if reordered.Code != http.StatusOK {
		t.Fatalf("等价筛选参数顺序/编码被误拒: %d %s", reordered.Code, reordered.Body.String())
	}
	var next importHistoryPageWire
	_ = json.Unmarshal(reordered.Body.Bytes(), &next)
	if len(next.Items) != 1 || next.Items[0].ImportID != expectedFiltered[2] {
		t.Fatalf("改limit后cursor位置错误: %+v", next.Items)
	}
	for _, q := range []string{"?materialKind=classification_report&cursor=", "?materialKind=filing_form&adoptionStatus=never_applied&cursor=", "?materialKind=filing_form&extractionStatus=extracted&cursor=", "?cursor="} {
		response := h.do(http.MethodGet, base+q+url.QueryEscape(first.NextCursor), "")
		assertCode(t, response, http.StatusBadRequest, "invalid_input")
		if strings.Contains(response.Body.String(), "filter-") {
			t.Fatal("绑定失败错误不得返回任何列表项")
		}
	}
	// 无筛选旧式cursor与带筛选cursor不能交叉；旧无筛选cursor保持兼容。
	unfiltered := h.do(http.MethodGet, base+"?limit=2", "")
	var legacyPage importHistoryPageWire
	_ = json.Unmarshal(unfiltered.Body.Bytes(), &legacyPage)
	if legacyPage.NextCursor == "" {
		t.Fatal("无筛选首页应有cursor")
	}
	assertCode(t, h.do(http.MethodGet, base+"?materialKind=filing_form&cursor="+url.QueryEscape(legacyPage.NextCursor), ""), http.StatusBadRequest, "invalid_input")
	if ok := h.do(http.MethodGet, base+"?limit=2&cursor="+url.QueryEscape(legacyPage.NextCursor), ""); ok.Code != http.StatusOK {
		t.Fatalf("旧无筛选cursor兼容失败: %d %s", ok.Code, ok.Body.String())
	}
	// 解码后改过滤条件/版本/截断均拒绝。
	rawCursor, err := base64.RawURLEncoding.DecodeString(first.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	rawText := string(rawCursor)
	if !strings.Contains(rawText, "import-filters-v1|") || !strings.Contains(rawText, "materialKind=filing_form") {
		t.Fatalf("过滤cursor未包含版本/绑定条件: %s", rawText)
	}
	for _, tampered := range []string{strings.Replace(rawText, "materialKind=filing_form", "materialKind=classification_report", 1), strings.Replace(rawText, "import-filters-v1", "import-filters-v2", 1), rawText[:len(rawText)-2]} {
		encoded := base64.RawURLEncoding.EncodeToString([]byte(tampered))
		assertCode(t, h.do(http.MethodGet, base+"?materialKind=filing_form&cursor="+url.QueryEscape(encoded), ""), http.StatusBadRequest, "invalid_input")
	}
	if h.store.tasks[task.id].updatedAt != beforeUpdated || len(h.store.tasks[task.id].revisions) != beforeRevisions || len(h.store.imports) != beforeImports || len(h.store.applications) != beforeApps || len(h.store.requests) != beforeRequests {
		t.Fatal("筛选/分页只读不得改任务/归档/申请/回执")
	}
}

func TestImportHistoryFilterInvalidQueryPermissionOwnership(t *testing.T) {
	h, base, _ := newImportFilterFixture(t)
	// 处理器自身拒绝未知、重复、空值、大小写/枚举/数值畸形、limit与cursor畸形；不回显输入或列表。
	bad := []string{
		"?materialKind=", "?materialKind=FILING_FORM", "?materialKind=filing%20form", "?materialKind=filing_form,classification_report", "?materialKind=classification_reportx", "?materialKind=filing_form&materialKind=filing_form",
		"?extractionStatus=", "?extractionStatus=Extracted", "?extractionStatus=ready", "?extractionStatus=extracted&extractionStatus=extracted",
		"?adoptionStatus=", "?adoptionStatus=NEVER_APPLIED", "?adoptionStatus=pending", "?adoptionStatus=never&adoptionStatus=never",
		"?objectIndex=", "?objectIndex=-1", "?objectIndex=%2B1", "?objectIndex=01", "?objectIndex=1.0", "?objectIndex=1000001", "?objectIndex=abc", "?objectIndex=0&objectIndex=0",
		"?limit=0", "?limit=101", "?limit=01", "?limit=abc", "?limit=1&limit=1", "?cursor=", "?cursor=not-base64!!", "?cursor=abc",
		"?revision=1", "?owner=other", "?unitId=other", "?status=applied", "?unknown=x", "?materialKind=filing_form&revision=1", "?limit=2&owner=other", "?%zz",
	}
	for _, query := range bad {
		response := h.do(http.MethodGet, base+query, "")
		assertCode(t, response, http.StatusBadRequest, "invalid_input")
		if strings.Contains(response.Body.String(), "filter-") || strings.Contains(response.Body.String(), "filing_form") || strings.Contains(response.Body.String(), "classification_report") {
			t.Fatalf("非法筛选错误不得回显输入/列表 %s: %s", query, response.Body.String())
		}
	}
	// 合法操作者仅同归属同任务；匿名401、非运营者403、跨账号/单位/不存在404，包括筛选与cursor查询。
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		response := h.do(http.MethodGet, base+"?materialKind=filing_form&adoptionStatus=never_applied&limit=1", "")
		assertCode(t, response, http.StatusNotFound, "not_found")
		if strings.Contains(response.Body.String(), "filter-") {
			t.Fatal("越权筛选404不得泄露摘要")
		}
	}
	h.setAnonymous()
	assertCode(t, h.do(http.MethodGet, base+"?adoptionStatus=applied", ""), http.StatusUnauthorized, "authentication_required")
	h.setActor(access.Principal{ID: ownerA, Role: access.Regulator, SubjectID: unitA})
	assertCode(t, h.do(http.MethodGet, base+"?materialKind=filing_form", ""), http.StatusForbidden, "permission_denied")
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/not-a-uuid/imports?materialKind=filing_form", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+testUUID()+"/imports?adoptionStatus=applied", ""), http.StatusNotFound, "not_found")
	// 原详情结构/状态不受筛选实现影响，只读不变。
	if len(h.store.imports) != 9 || len(h.store.applications) < 4 || len(h.store.requests) != 1 {
		t.Fatal("非法/筛选读取不得改归档或回执")
	}
}
