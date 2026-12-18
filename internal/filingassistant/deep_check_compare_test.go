package filingassistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"grade-business/internal/access"
)

func compareTestIssue(id, message, status string) deepCheckIssue {
	return deepCheckIssue{IssueID: id, RuleID: "rule-" + id, Code: "code-" + id, Field: "form_t2_01_system_name", Subject: "测试对象", Place: "定级报告", Kind: "negative", Status: status, Message: message, Source: "comprehensive", Expected: "应有值", Actual: "归档实际值", Wrong: "原表述", Correct: "建议表述", Evidence: []deepCheckEvidence{{AttachmentID: "att-1", FileName: "定级报告.docx", ScopeID: "scope-1", Location: "正文段1", Quote: "证据原文", Kind: "text", HighlightSnippet: "证据摘要", AnchorRole: "primary", VisualRegionID: "vr-1", WordAnchor: &deepCheckWordAnchor{Paragraph: 2, Table: 1, Row: 3, Column: 4, TableIndex: 0, RawRow: 2, RawCol: 3}}}}
}

func seedCompareCheck(h *testHarness, t *testing.T, taskID, checkID string, revision int64, objectIndex int, resourceVersion, digest, status string, issues []deepCheckIssue) storedDeepCheck {
	t.Helper()
	if issues == nil {
		issues = []deepCheckIssue{}
	}
	gaps := []deepCheckGap{}
	limitations := []string{}
	if status == deepCheckPartial {
		gaps = []deepCheckGap{{Kind: "material", Reason: "归档覆盖缺口", AttachmentID: "att-1", FileName: "定级报告.docx", ScopeID: "scope-1", Location: "附件一"}}
		limitations = []string{"只核验归档导出内容"}
	}
	record := storedDeepCheck{ID: checkID, TaskID: taskID, Revision: revision, ObjectIndex: objectIndex, ResourceVersion: resourceVersion, InputDigest: strings.Repeat("11", 32), ResultDigest: digest,
		Result: deepCheckResult{Status: status, Coverage: deepCheckCoverage{Status: status, Gaps: gaps, Limitations: limitations, Reviewed: 8, Unresolved: 2, MaterialNotice: "以公开归档为准"}, Conclusions: []deepCheckConclusion{}, Issues: issues}, CreatedAt: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)}
	h.store.mu.Lock()
	h.store.deepChecks[checkID] = memoryDeepCheck{unitID: unitA, ownerID: ownerA, record: record}
	h.store.mu.Unlock()
	return record
}

func comparePath(taskID string) string {
	return "/api/operator/filing-assistant/tasks/" + taskID + "/deep-checks/compare"
}

func compareBody(t *testing.T, base, current string) string {
	t.Helper()
	return mustEncode(t, map[string]any{"baseCheckId": base, "currentCheckId": current})
}

func decodeCompareResponse(t *testing.T, response *httptest.ResponseRecorder) deepCheckCompareView {
	t.Helper()
	if response.Code != http.StatusOK {
		t.Fatalf("对比期望200，实际%d: %s", response.Code, response.Body.String())
	}
	var view deepCheckCompareView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestDeepCheckCompareExactIDsFullPublicIssuesAndQualifiers(t *testing.T) {
	h := newTestHarness(t)
	created := h.create(t, "op-compare-main-create", "对比主路径", generationContent, generationRV)
	beforeTask := h.getTask(t, created.TaskID)
	baseResolved := compareTestIssue("resolved-old", "旧问题-已修正候选", "fail")
	baseSame := compareTestIssue("persist-same", "同一问题原文", "negative")
	baseChanged := compareTestIssue("persist-message", "旧消息原文", "fail")
	baseDup1 := compareTestIssue("duplicate-id", "重复旧消息甲", "warning")
	baseDup2 := compareTestIssue("duplicate-id", "重复旧消息乙", "fail")
	currentChanged := compareTestIssue("persist-message", "新消息原文", "warning")
	currentSame := compareTestIssue("persist-same", "同一问题原文", "warning")
	currentSame.Evidence = []deepCheckEvidence{{FileName: "新导出.docx", Quote: "新证据"}}
	currentDup := compareTestIssue("duplicate-id", "重复新消息", "fail")
	added := compareTestIssue("added-new", "新发现问题", "fail")
	baseID, currentID := testUUID(), testUUID()
	baseRev, curRev := int64(1), int64(1)
	rv := "rv-compare-1"
	baseStored := seedCompareCheck(h, t, created.TaskID, baseID, baseRev, 0, rv, "digest-base-001", deepCheckComplete, []deepCheckIssue{baseResolved, baseSame, baseChanged, baseDup1, baseDup2})
	curStored := seedCompareCheck(h, t, created.TaskID, currentID, curRev, 0, rv, "digest-current-002", deepCheckComplete, []deepCheckIssue{currentChanged, currentSame, currentDup, added})
	response := h.do(http.MethodPost, comparePath(created.TaskID), compareBody(t, strings.ToUpper(baseID), currentID))
	view := decodeCompareResponse(t, response)
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("对比响应必须禁缓存/嗅探")
	}
	raw := decodeMap(t, response)
	if len(raw) != 19 {
		t.Fatalf("对比响应必须恰19顶层字段: %d %v", len(raw), raw)
	}
	if view.TaskID != created.TaskID || view.BaseCheckID != baseID || view.CurrentCheckID != currentID || view.BaseRevision != 1 || view.CurrentRevision != 1 || view.BaseResourceVersion != rv || view.CurrentResourceVersion != rv || view.BaseResultDigest != "digest-base-001" || view.CurrentResultDigest != "digest-current-002" || !view.SameRevision || !view.SameResourceVersion || !view.SameObject || view.BaseObjectIndex != 0 || view.CurrentObjectIndex != 0 {
		t.Fatalf("对比身份/元数据错误: %+v", view)
	}
	if !reflect.DeepEqual(view.Coverage.Base, compareCoverageCopy(baseStored.Result.Coverage)) || !reflect.DeepEqual(view.Coverage.Current, compareCoverageCopy(curStored.Result.Coverage)) {
		t.Fatalf("coverage必须完整公开摘要含gaps/limitations/materialNotice: %+v", view.Coverage)
	}
	if !reflect.DeepEqual(view.Issues.Resolved, []deepCheckIssue{baseResolved}) || !reflect.DeepEqual(view.Issues.Added, []deepCheckIssue{added}) {
		t.Fatalf("resolved/added必须保留完整原issue公开字段与顺序: %+v / %+v", view.Issues.Resolved, view.Issues.Added)
	}
	if view.Issues.Persisted[0].IssueID != "persist-same" || view.Issues.Persisted[0].MessageChanged || view.Issues.Persisted[1].IssueID != "persist-message" || !view.Issues.Persisted[1].MessageChanged {
		t.Fatalf("persisted顺序或messageChanged错误: %+v", view.Issues.Persisted)
	}
	if !reflect.DeepEqual(view.Issues.Persisted[0].Base, baseSame) || !reflect.DeepEqual(view.Issues.Persisted[0].Current, currentSame) || view.Issues.Persisted[0].Base.Status != "negative" || view.Issues.Persisted[0].Current.Status != "warning" {
		t.Fatal("同消息仍须保留双方完整status/evidence，不因message相同丢弃证据变化")
	}
	if !reflect.DeepEqual(view.Issues.Persisted[1].Base, baseChanged) || !reflect.DeepEqual(view.Issues.Persisted[1].Current, currentChanged) {
		t.Fatal("消息变化须保留旧/新完整issue含负面状态")
	}
	if len(view.Issues.Uncomparable) != 3 {
		t.Fatalf("重复ID所有occurrences必须不可比较: %+v", view.Issues.Uncomparable)
	}
	wantUncomp := []deepCheckUncomparableIssue{{Side: "base", Reason: "duplicate_issue_id", IssueID: "duplicate-id", Issue: baseDup1}, {Side: "base", Reason: "duplicate_issue_id", IssueID: "duplicate-id", Issue: baseDup2}, {Side: "current", Reason: "duplicate_issue_id", IssueID: "duplicate-id", Issue: currentDup}}
	if !reflect.DeepEqual(view.Issues.Uncomparable, wantUncomp) {
		t.Fatalf("duplicate uncomparable顺序/完整issue错误: %+v", view.Issues.Uncomparable)
	}
	wantCounts := deepCheckCompareCounts{Resolved: 1, Persisted: 2, Added: 1, Uncomparable: 3}
	if view.Counts != wantCounts {
		t.Fatalf("counts必须等于分组长度: got %+v want %+v", view.Counts, wantCounts)
	}
	if view.Qualifiers.ResolvedMeaning != compareResolvedMeaning || view.Qualifiers.PersistedMeaning != comparePersistedMeaning || view.Qualifiers.NotPassProof != compareNotPassProof || view.Qualifiers.MatchingRule != compareMatchingRule {
		t.Fatalf("限定文案错误: %+v", view.Qualifiers)
	}
	if len(view.Limitations) != 1 || !strings.Contains(view.Limitations[0], "uncomparable") {
		t.Fatalf("仅存在重复时应有不可比较限定: %v", view.Limitations)
	}
	responseJSON := response.Body.String()
	if strings.Contains(responseJSON, "reviewerRaw") || strings.Contains(responseJSON, "internalKey") {
		t.Fatal("不得返回内部审核过程字段")
	}
	// 两次只读调用不写任务/归档/审计/配额；不配置任何助手/审核仍成功。
	second := decodeCompareResponse(t, h.do(http.MethodPost, comparePath(created.TaskID), compareBody(t, baseID, currentID)))
	if !reflect.DeepEqual(second, view) {
		t.Fatal("只读对比重复调用应稳定相同")
	}
	afterTask := h.getTask(t, created.TaskID)
	if afterTask.CurrentRevision != 1 || afterTask.UpdatedAt != beforeTask.UpdatedAt || !reflect.DeepEqual(afterTask.Content, beforeTask.Content) || len(h.store.tasks[created.TaskID].revisions) != 1 || len(h.store.requests) != 1 || len(h.store.deepChecks) != 2 {
		t.Fatal("对比不得写任务/修订/回执/归档或调用外部服务")
	}
}

func TestDeepCheckCompareMissingIDsDuplicatesAndAmbiguityNeverGuess(t *testing.T) {
	h := newTestHarness(t)
	created := h.create(t, "op-compare-missing-create", "缺失重复对比", generationContent, generationRV)
	baseID, currentID := testUUID(), testUUID()
	paired := compareTestIssue("paired-safe", "可精确配对", "fail")
	bOnly := compareTestIssue("base-only", "可能是已消失但无法确认", "fail")
	missingBase := compareTestIssue("", "base无编号问题", "fail")
	cOnly := compareTestIssue("current-only", "可能是新增但无法确认", "warning")
	missingCurrent := compareTestIssue("   ", "current空白编号问题", "warning")
	seedCompareCheck(h, t, created.TaskID, baseID, 1, 0, generationRV, "d-b", deepCheckComplete, []deepCheckIssue{paired, bOnly, missingBase})
	seedCompareCheck(h, t, created.TaskID, currentID, 1, 0, generationRV, "d-c", deepCheckComplete, []deepCheckIssue{paired, cOnly, missingCurrent})
	view := decodeCompareResponse(t, h.do(http.MethodPost, comparePath(created.TaskID), compareBody(t, baseID, currentID)))
	if len(view.Issues.Resolved) != 0 || len(view.Issues.Added) != 0 || len(view.Issues.Persisted) != 1 || view.Issues.Persisted[0].IssueID != "paired-safe" || len(view.Issues.Uncomparable) != 4 {
		t.Fatalf("缺失ID存在时仅精确配对可保留，其余不猜: %+v", view.Issues)
	}
	want := []deepCheckUncomparableIssue{{Side: "base", Reason: "ambiguous_due_to_missing_issue_id", IssueID: "base-only", Issue: bOnly}, {Side: "base", Reason: "missing_issue_id", IssueID: "", Issue: missingBase}, {Side: "current", Reason: "ambiguous_due_to_missing_issue_id", IssueID: "current-only", Issue: cOnly}, {Side: "current", Reason: "missing_issue_id", IssueID: "", Issue: missingCurrent}}
	if !reflect.DeepEqual(view.Issues.Uncomparable, want) {
		t.Fatalf("缺失/歧义uncomparable错误: %+v", view.Issues.Uncomparable)
	}
	if view.Counts != (deepCheckCompareCounts{Persisted: 1, Uncomparable: 4}) {
		t.Fatalf("缺失歧义counts错误: %+v", view.Counts)
	}
	if len(view.Limitations) != 1 || !strings.Contains(view.Limitations[0], "uncomparable") {
		t.Fatal("必须提示不可安全配对项未参与结论")
	}
	// 重复ID也不阻断无关唯一ID的resolved/added/persisted；重复自身全部不可比较。
	h2 := newTestHarness(t)
	created2 := h2.create(t, "op-compare-dup-create", "重复隔离对比", generationContent, generationRV)
	b2, c2 := testUUID(), testUUID()
	a1, a2 := compareTestIssue("dup-a", "甲1", "fail"), compareTestIssue("dup-a", "甲2", "warning")
	b := compareTestIssue("base-alone", "仅旧", "fail")
	pair := compareTestIssue("pair-c", "共同", "negative")
	d := compareTestIssue("new-alone", "仅新", "fail")
	seedCompareCheck(h2, t, created2.TaskID, b2, 1, 0, generationRV, "d-b", deepCheckComplete, []deepCheckIssue{a1, a2, b, pair})
	seedCompareCheck(h2, t, created2.TaskID, c2, 1, 0, generationRV, "d-c", deepCheckComplete, []deepCheckIssue{compareTestIssue("dup-a", "甲新", "fail"), pair, d})
	v2 := decodeCompareResponse(t, h2.do(http.MethodPost, comparePath(created2.TaskID), compareBody(t, b2, c2)))
	if !reflect.DeepEqual(v2.Issues.Resolved, []deepCheckIssue{b}) || !reflect.DeepEqual(v2.Issues.Added, []deepCheckIssue{d}) || len(v2.Issues.Persisted) != 1 || v2.Issues.Persisted[0].IssueID != "pair-c" || v2.Counts != (deepCheckCompareCounts{Resolved: 1, Persisted: 1, Added: 1, Uncomparable: 3}) {
		t.Fatalf("重复ID不得污染无关唯一ID: %+v", v2)
	}
}

func TestDeepCheckCompareMetadataBooleansAndLimitations(t *testing.T) {
	cases := []struct {
		name                                 string
		baseRev, curRev                      int64
		baseObj, curObj                      int
		baseRV, curRV, baseStatus, curStatus string
		sameRev, sameRV, sameObj             bool
		limitations                          []string
	}{
		{"all same", 2, 2, 0, 0, "rv-a", "rv-a", deepCheckComplete, deepCheckComplete, true, true, true, nil},
		{"different revision", 1, 2, 0, 0, "rv-a", "rv-a", deepCheckComplete, deepCheckComplete, false, true, true, []string{"修订不同"}},
		{"different resource", 2, 2, 0, 0, "rv-a", "rv-b", deepCheckComplete, deepCheckComplete, true, false, true, []string{"资源版本不同"}},
		{"different object", 2, 2, 0, 1, "rv-a", "rv-a", deepCheckComplete, deepCheckComplete, true, true, false, []string{"不能当作同一对象的修正结论"}},
		{"all different", 1, 2, 0, 3, "rv-a", "rv-b", deepCheckComplete, deepCheckComplete, false, false, false, []string{"对象序号不同", "修订不同", "资源版本不同"}},
		{"partial coverage", 2, 2, 0, 0, "rv-a", "rv-a", deepCheckPartial, deepCheckComplete, true, true, true, []string{"覆盖不完整"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHarness(t)
			created := h.create(t, "op-compare-meta-"+strings.ReplaceAll(tc.name, " ", "-"), "元数据对比", generationContent, generationRV)
			b, c := testUUID(), testUUID()
			seedCompareCheck(h, t, created.TaskID, b, tc.baseRev, tc.baseObj, tc.baseRV, "db", tc.baseStatus, []deepCheckIssue{})
			seedCompareCheck(h, t, created.TaskID, c, tc.curRev, tc.curObj, tc.curRV, "dc", tc.curStatus, []deepCheckIssue{})
			view := decodeCompareResponse(t, h.do(http.MethodPost, comparePath(created.TaskID), compareBody(t, b, c)))
			if view.SameRevision != tc.sameRev || view.SameResourceVersion != tc.sameRV || view.SameObject != tc.sameObj || view.BaseRevision != tc.baseRev || view.CurrentRevision != tc.curRev || view.BaseObjectIndex != tc.baseObj || view.CurrentObjectIndex != tc.curObj || view.BaseResourceVersion != tc.baseRV || view.CurrentResourceVersion != tc.curRV {
				t.Fatalf("same*布尔或元数据错误: %+v", view)
			}
			if len(view.Limitations) != len(tc.limitations) {
				t.Fatalf("限定数量错误: got%v want%v", view.Limitations, tc.limitations)
			}
			for i, want := range tc.limitations {
				if !strings.Contains(view.Limitations[i], want) {
					t.Fatalf("限定%d应含%s: %v", i, want, view.Limitations)
				}
			}
			if len(view.Issues.Resolved)+len(view.Issues.Persisted)+len(view.Issues.Added)+len(view.Issues.Uncomparable) != 0 || view.Counts != (deepCheckCompareCounts{}) || view.Issues.Resolved == nil || view.Issues.Persisted == nil || view.Issues.Added == nil || view.Issues.Uncomparable == nil || view.Limitations == nil {
				t.Fatalf("空对比必须四空数组/零counts/limitations数组不是null: %+v", view)
			}
		})
	}
}

func TestDeepCheckCompareRejectsMalformedUnauthorizedCrossTaskAndAllowsArchivedRead(t *testing.T) {
	h := newTestHarness(t)
	task1 := h.create(t, "op-compare-errors-create-1", "对比错误一", generationContent, generationRV)
	task2 := h.create(t, "op-compare-errors-create-2", "对比错误二", generationContent, generationRV)
	b1, c1, b2 := testUUID(), testUUID(), testUUID()
	baseIssue := compareTestIssue("secret-old", "内部旧问题不得在错误中回显", "fail")
	seedCompareCheck(h, t, task1.TaskID, b1, 1, 0, generationRV, "d1", deepCheckComplete, []deepCheckIssue{baseIssue})
	seedCompareCheck(h, t, task1.TaskID, c1, 1, 0, generationRV, "d2", deepCheckComplete, []deepCheckIssue{})
	seedCompareCheck(h, t, task2.TaskID, b2, 1, 0, generationRV, "d3", deepCheckComplete, []deepCheckIssue{})
	base := comparePath(task1.TaskID)
	for _, raw := range []string{`{}`, `{"baseCheckId":"` + b1 + `"}`, `{"currentCheckId":"` + c1 + `"}`, `{"baseCheckId":"bad","currentCheckId":"` + c1 + `"}`, `{"baseCheckId":"` + b1 + `","currentCheckId":"bad"}`, `{"baseCheckId":"` + b1 + `","currentCheckId":"` + strings.ToUpper(b1) + `"}`, `{"baseCheckId":"` + b1 + `","currentCheckId":"` + c1 + `","expectedRevision":1}`, `{"baseCheckId":"` + b1 + `","currentCheckId":"` + c1 + `","values":{}}`, `{"baseCheckId":1,"currentCheckId":"` + c1 + `"}`, `{"baseCheckId":null,"currentCheckId":"` + c1 + `"}`, `[]`, `null`, `{`} {
		assertCode(t, h.do(http.MethodPost, base, raw), http.StatusBadRequest, "invalid_input")
	}
	assertCode(t, h.do(http.MethodPost, base+"?baseCheckId="+b1, compareBody(t, b1, c1)), http.StatusBadRequest, "invalid_input")
	// 不存在、跨任务、无效任务ID统一404且不泄露任何归档内容。
	notFound := []struct{ path, body string }{{base, compareBody(t, b1, testUUID())}, {base, compareBody(t, testUUID(), c1)}, {base, compareBody(t, b2, c1)}, {base, compareBody(t, b1, b2)}, {comparePath(testUUID()), compareBody(t, b1, c1)}, {"/api/operator/filing-assistant/tasks/bad-id/deep-checks/compare", compareBody(t, b1, c1)}}
	for _, tc := range notFound {
		response := h.do(http.MethodPost, tc.path, tc.body)
		assertCode(t, response, http.StatusNotFound, "not_found")
		if strings.Contains(response.Body.String(), "secret-old") || strings.Contains(response.Body.String(), "内部旧问题") {
			t.Fatal("404不得泄露对比归档问题")
		}
	}
	// 跨账号/单位404，未登录401，非运营者403；不读取/泄露数据。
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		response := h.do(http.MethodPost, base, compareBody(t, b1, c1))
		assertCode(t, response, http.StatusNotFound, "not_found")
		if strings.Contains(response.Body.String(), "secret-old") {
			t.Fatal("越权404不得泄露内容")
		}
	}
	h.setAnonymous()
	assertCode(t, h.do(http.MethodPost, base, compareBody(t, b1, c1)), http.StatusUnauthorized, "authentication_required")
	h.setActor(access.Principal{ID: ownerA, Role: access.Regulator, SubjectID: unitA})
	assertCode(t, h.do(http.MethodPost, base, compareBody(t, b1, c1)), http.StatusForbidden, "permission_denied")
	h.setActor(accessPrincipal(ownerA, unitA))
	// 归档任务仍允许只读对比；不改变归档或任何归档时间。
	h.store.tasks[task1.TaskID].status = "archived"
	archivedAt := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	h.store.tasks[task1.TaskID].archivedAt = &archivedAt
	view := decodeCompareResponse(t, h.do(http.MethodPost, base, compareBody(t, b1, c1)))
	if view.Counts.Resolved != 1 || len(view.Issues.Resolved) != 1 || view.Issues.Resolved[0].IssueID != "secret-old" || view.Counts.Uncomparable != 0 {
		t.Fatalf("归档任务应允许只读对比并返回原问题: %+v", view)
	}
	if h.store.tasks[task1.TaskID].status != "archived" || h.store.tasks[task1.TaskID].archivedAt == nil || !h.store.tasks[task1.TaskID].archivedAt.Equal(archivedAt) || len(h.store.deepChecks) != 3 || len(h.store.tasks[task1.TaskID].revisions) != 1 || len(h.store.requests) != 2 {
		t.Fatal("只读对比不得改变任务归档/内容/检查/回执或调用外部服务")
	}
}
