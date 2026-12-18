package filingassistant

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestImportHistoryPostgresServerFiltersPaginationAndReadOnly(t *testing.T) {
	h, pool := newPostgresHarness(t)
	reviewer := newFakeReviewer(t)
	assistant := newFakeAssistant(t)
	assistant.rawProposal = importTestProposals(t, generationRV)
	h.service.reviewer = reviewer.client()
	h.service.assistant = assistant.client()
	original := testDOCX(t, "pg-filter-original")
	created := h.create(t, "op-pg-filter-create", "真实导入筛选", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/imports"
	currentRevision := func() int64 {
		t.Helper()
		var rev int64
		if err := pool.QueryRow(t.Context(), `SELECT current_revision FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&rev); err != nil {
			t.Fatal(err)
		}
		return rev
	}
	uploadAtCurrent := func(name string) string {
		view := mustImportView(t, uploadImport(t, h, created.TaskID, importRequestJSON(currentRevision(), "filing_form", nil), name, original))
		if view.FileName != name {
			t.Fatalf("上传文件名回读不符: %s/%s", view.FileName, name)
		}
		return view.ImportID
	}
	a := uploadAtCurrent("never-a.docx")
	c := uploadAtCurrent("undone-c.docx")
	d := uploadAtCurrent("never-d.docx")
	f := uploadAtCurrent("never-f.docx")
	apply := func(id, op, proposal string, expected int64, selection ...any) {
		t.Helper()
		args := append([]any{proposal}, selection...)
		if r := postImportAction(t, h, created.TaskID, id, "apply", applyRequestBody(t, expected, op, args...)); r.Code != http.StatusOK {
			t.Fatalf("真实采纳%s失败: %d %s", op, r.Code, r.Body.String())
		}
	}
	apply(c, "op-pg-filter-apply-c", "p-data-name", 1, 0)
	if r := postImportAction(t, h, created.TaskID, c, "undo", mustEncode(t, map[string]any{"expectedRevision": 2, "operationId": "op-pg-filter-undo-c"})); r.Code != http.StatusOK {
		t.Fatalf("真实撤销c失败: %d %s", r.Code, r.Body.String())
	}
	b := uploadAtCurrent("applied-b.docx")
	apply(b, "op-pg-filter-apply-b", "p-object", 3)
	e := uploadAtCurrent("applied-e.docx")
	apply(e, "op-pg-filter-apply-e", "p-unit", 4)
	// 归档元数据（材料/提取状态/对象）由夹具确定；采纳状态全部来自真实apply/undo事务。
	meta := []struct {
		id, material, extraction string
		object                   int
	}{{a, "filing_form", "extracted", 0}, {b, "filing_form", "partial", 0}, {c, "filing_form", "ambiguous", 1}, {d, "classification_report", "extracted", 1}, {e, "classification_report", "failed", 0}, {f, "filing_form", "unsupported", 1}}
	for _, m := range meta {
		if _, err := pool.Exec(t.Context(), `UPDATE filing_task_imports SET material_kind=$2,extraction_status=$3,object_index=$4 WHERE id=$1`, m.id, m.material, m.extraction, m.object); err != nil {
			t.Fatal(err)
		}
	}
	fullResp := h.do(http.MethodGet, base, "")
	if fullResp.Code != http.StatusOK {
		t.Fatalf("真实默认列表失败: %d %s", fullResp.Code, fullResp.Body.String())
	}
	var full importHistoryPageWire
	if err := json.Unmarshal(fullResp.Body.Bytes(), &full); err != nil || len(full.Items) != 6 || full.NextCursor != "" {
		t.Fatalf("真实默认无筛选必须返回全部6项且保持响应: %d %s", len(full.Items), fullResp.Body.String())
	}
	wantAdoption := map[string]string{a: adoptionNeverApplied, b: adoptionApplied, c: adoptionUndone, d: adoptionNeverApplied, e: adoptionApplied, f: adoptionNeverApplied}
	for _, item := range full.Items {
		if item.AdoptionStatus != wantAdoption[item.ImportID] {
			t.Fatalf("真实最新application采纳状态错误 %s: %s want %s", item.ImportID, item.AdoptionStatus, wantAdoption[item.ImportID])
		}
	}
	queries := []string{"materialKind=filing_form", "materialKind=classification_report", "extractionStatus=extracted", "extractionStatus=partial", "extractionStatus=ambiguous", "extractionStatus=unsupported", "extractionStatus=failed", "adoptionStatus=never_applied", "adoptionStatus=applied", "adoptionStatus=undone", "objectIndex=0", "objectIndex=1", "materialKind=classification_report&extractionStatus=failed&adoptionStatus=applied&objectIndex=0", "materialKind=filing_form&adoptionStatus=applied&extractionStatus=partial&objectIndex=0", "materialKind=filing_form&adoptionStatus=applied&objectIndex=1", "materialKind=classification_report&adoptionStatus=undone"}
	for _, raw := range queries {
		t.Run(raw, func(t *testing.T) {
			values, _ := url.ParseQuery(raw)
			expected := []string{}
			for _, item := range full.Items {
				if importFilterMatches(item, importFilterFixtureItem{}, values) {
					expected = append(expected, item.ImportID)
				}
			}
			resp := h.do(http.MethodGet, base+"?"+raw, "")
			if resp.Code != http.StatusOK {
				t.Fatalf("真实筛选失败: %d %s", resp.Code, resp.Body.String())
			}
			var page importHistoryPageWire
			if err := json.Unmarshal(resp.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			got := []string{}
			for _, item := range page.Items {
				if !importFilterMatches(item, importFilterFixtureItem{}, values) {
					t.Fatalf("真实SQL返回不满足AND筛选: %+v", item)
				}
				got = append(got, item.ImportID)
			}
			if !reflect.DeepEqual(got, expected) {
				t.Fatalf("真实SQL筛选结果不符 %s: got%v want%v", raw, got, expected)
			}
			if strings.Contains(resp.Body.String(), "proposal\":") || strings.Contains(resp.Body.String(), "pg-filter-original") {
				t.Fatal("筛选摘要响应不得泄漏候选/原件")
			}
			if len(expected) == 0 && !strings.Contains(resp.Body.String(), `"items":[]`) {
				t.Fatal("真实空结果必须items:[]")
			}
		})
	}
	// 真实过滤keyset逐页无重漏，cursor绑定过滤条件。
	for _, raw := range []string{"materialKind=filing_form", "adoptionStatus=applied", "objectIndex=1", "materialKind=filing_form&adoptionStatus=never_applied"} {
		values, _ := url.ParseQuery(raw)
		expected := []string{}
		for _, item := range full.Items {
			if importFilterMatches(item, importFilterFixtureItem{}, values) {
				expected = append(expected, item.ImportID)
			}
		}
		cursor := ""
		got := []string{}
		seen := map[string]bool{}
		pages := 0
		for {
			custom := url.Values{}
			for k, v := range values {
				custom[k] = append([]string(nil), v...)
			}
			custom.Set("limit", "1")
			if cursor != "" {
				custom.Set("cursor", cursor)
			}
			resp := h.do(http.MethodGet, base+"?"+custom.Encode(), "")
			if resp.Code != http.StatusOK {
				t.Fatalf("真实筛选分页失败: %d %s", resp.Code, resp.Body.String())
			}
			var page importHistoryPageWire
			_ = json.Unmarshal(resp.Body.Bytes(), &page)
			for _, item := range page.Items {
				if seen[item.ImportID] {
					t.Fatalf("真实过滤分页重复%s", item.ImportID)
				}
				seen[item.ImportID] = true
				got = append(got, item.ImportID)
			}
			pages++
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
			if pages > 10 {
				t.Fatal("真实筛选分页不终止")
			}
		}
		if !reflect.DeepEqual(got, expected) || pages != len(expected) {
			t.Fatalf("真实过滤分页漏/重 %s: got%v want%v pages%d", raw, got, expected, pages)
		}
	}
	filteredFirst := h.do(http.MethodGet, base+"?limit=1&adoptionStatus=applied", "")
	var ff importHistoryPageWire
	_ = json.Unmarshal(filteredFirst.Body.Bytes(), &ff)
	if ff.NextCursor == "" {
		t.Fatal("真实筛选首页应产生cursor")
	}
	assertCode(t, h.do(http.MethodGet, base+"?adoptionStatus=undone&cursor="+url.QueryEscape(ff.NextCursor), ""), http.StatusBadRequest, "invalid_input")
	assertCode(t, h.do(http.MethodGet, base+"?cursor="+url.QueryEscape(ff.NextCursor), ""), http.StatusBadRequest, "invalid_input")
	if same := h.do(http.MethodGet, base+"?limit=1&adoptionStatus=applied&cursor="+url.QueryEscape(ff.NextCursor), ""); same.Code != http.StatusOK {
		t.Fatalf("真实同筛选cursor应可用: %d %s", same.Code, same.Body.String())
	}
	// 只读：任务修订/导入/申请/回执/审计计数与当前修订不变；跨归属带筛选仍404。
	counts := map[string]int64{"imports": retentionCount(t, pool, `SELECT count(*) FROM filing_task_imports WHERE task_id=$1`, created.TaskID), "apps": retentionCount(t, pool, `SELECT count(*) FROM filing_task_import_applications WHERE task_id=$1`, created.TaskID), "requests": retentionCount(t, pool, `SELECT count(*) FROM filing_task_requests WHERE task_id=$1`, created.TaskID), "audits": retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit WHERE task_id=$1`, created.TaskID), "revisions": retentionCount(t, pool, `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID)}
	if counts["imports"] != 6 || counts["apps"] != 3 || counts["revisions"] != 5 || counts["requests"] != 5 || counts["audits"] != 5 || currentRevision() != 5 {
		t.Fatalf("准备夹具/只读前计数不符: %v rev=%d", counts, currentRevision())
	}
	h.setActor(accessPrincipal(ownerB, unitA))
	assertCode(t, h.do(http.MethodGet, base+"?adoptionStatus=applied", ""), http.StatusNotFound, "not_found")
	h.setActor(accessPrincipal(ownerA, unitA))
	if counts["imports"] != 6 || counts["apps"] != 3 || counts["revisions"] != 5 || counts["requests"] != 5 || counts["audits"] != 5 || currentRevision() != 5 {
		t.Fatal("真实筛选/分页/越权读取不得写任何数据")
	}
}
