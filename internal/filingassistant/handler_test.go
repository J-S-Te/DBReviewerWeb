package filingassistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"grade-business/internal/access"
)

const (
	ownerA   = "11111111-1111-4111-8111-111111111111"
	ownerB   = "22222222-2222-4222-8222-222222222222"
	unitA    = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	unitB    = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	contentA = `{"schemaVersion":1,"shared":{"form_cover_unit_name":"甲大学"},"objects":[{"values":{"form_t2_01_system_name":"教务系统"},"sheets":[{"form_t6_01_name":"学生数据"}]}],"selected":0}`
	contentB = `{"schemaVersion":1,"shared":{"form_cover_unit_name":"甲大学"},"objects":[{"values":{"form_t2_01_system_name":"教务系统"},"sheets":[{"form_t6_01_name":"选课数据"}]}],"selected":0}`
	contentC = `{"schemaVersion":1,"shared":{"form_cover_unit_name":"甲大学"},"objects":[{"values":{"form_t2_01_system_name":"教务系统"},"sheets":[{"form_t6_01_name":"成绩数据"}]}],"selected":0}`
	contentD = `{"schemaVersion":1,"shared":{"form_cover_unit_name":"甲大学"},"objects":[{"values":{"form_t2_01_system_name":"教务系统"},"sheets":[{"form_t6_01_name":"共享数据"}]}],"selected":0}`
)

type testHarness struct {
	t        *testing.T
	store    *memoryStore
	service  *Service
	handler  http.Handler
	mu       sync.RWMutex
	actor    access.Principal
	hasActor bool
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	h := &testHarness{t: t, store: newMemoryStore(), actor: access.Principal{ID: ownerA, Role: access.Operator, SubjectID: unitA}, hasActor: true}
	h.service = &Service{store: h.store, principal: func(context.Context) (access.Principal, bool) {
		h.mu.RLock()
		defer h.mu.RUnlock()
		return h.actor, h.hasActor
	}}
	mux := http.NewServeMux()
	h.service.Register(mux)
	h.handler = mux
	return h
}

func (h *testHarness) setActor(actor access.Principal) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.actor, h.hasActor = actor, true
}

func (h *testHarness) setAnonymous() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.hasActor = false
}

func (h *testHarness) raw(method, path, body, mediaType string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if mediaType != "" {
		request.Header.Set("Content-Type", mediaType)
	}
	response := httptest.NewRecorder()
	h.handler.ServeHTTP(response, request)
	return response
}

func (h *testHarness) do(method, path, body string) *httptest.ResponseRecorder {
	mediaType := ""
	if body != "" {
		mediaType = "application/json"
	}
	return h.raw(method, path, body, mediaType)
}

func mustEncode(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func createBody(t *testing.T, operationID, title, content, resourceVersion string) string {
	t.Helper()
	return `{"operationId":` + mustEncode(t, operationID) + `,"title":` + mustEncode(t, title) + `,"resourceVersion":` + mustEncode(t, resourceVersion) + `,"content":` + content + `}`
}

func saveBody(t *testing.T, operationID string, expected int64, content, source, summary, resourceVersion string) string {
	t.Helper()
	return `{"operationId":` + mustEncode(t, operationID) + `,"expectedRevision":` + mustEncode(t, expected) + `,"resourceVersion":` + mustEncode(t, resourceVersion) + `,"source":` + mustEncode(t, source) + `,"changeSummary":` + mustEncode(t, summary) + `,"content":` + content + `}`
}

func restoreBody(t *testing.T, operationID string, expected, from int64) string {
	t.Helper()
	return `{"operationId":` + mustEncode(t, operationID) + `,"expectedRevision":` + mustEncode(t, expected) + `,"fromRevision":` + mustEncode(t, from) + `}`
}

func decodeMap(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是 JSON 对象: %v，内容=%s", err, response.Body.String())
	}
	return body
}

func (h *testHarness) create(t *testing.T, operationID, title, content, resourceVersion string) Receipt {
	t.Helper()
	response := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks", createBody(t, operationID, title, content, resourceVersion))
	if response.Code != http.StatusCreated {
		t.Fatalf("创建返回 HTTP %d: %s", response.Code, response.Body.String())
	}
	var receipt Receipt
	if err := json.Unmarshal(response.Body.Bytes(), &receipt); err != nil || receipt.TaskID == "" || receipt.Revision != 1 {
		t.Fatalf("创建回执无效: %s，%v", response.Body.String(), err)
	}
	return receipt
}

func (h *testHarness) getTask(t *testing.T, taskID string) TaskDetail {
	t.Helper()
	response := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+taskID, "")
	if response.Code != http.StatusOK {
		t.Fatalf("读取任务返回 HTTP %d: %s", response.Code, response.Body.String())
	}
	var detail TaskDetail
	if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	return detail
}

func assertCode(t *testing.T, response *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	if response.Code != status {
		t.Fatalf("返回 HTTP %d，预期 %d: %s", response.Code, status, response.Body.String())
	}
	body := decodeMap(t, response)
	if body["code"] != code || body["message"] == "" {
		t.Fatalf("错误码不符: %v", body)
	}
	if _, nested := body["error"]; nested {
		t.Fatalf("平台错误应位于顶层: %v", body)
	}
	return body
}

func TestTaskHandlerAuthenticationAndRole(t *testing.T) {
	h := newTestHarness(t)
	base := "/api/operator/filing-assistant/tasks"
	for _, request := range []struct{ method, path, body string }{
		{http.MethodGet, base, ""},
		{http.MethodPost, base, createBody(t, "op-auth", "任务", contentA, "rv-1")},
	} {
		h.setAnonymous()
		assertCode(t, h.do(request.method, request.path, request.body), http.StatusUnauthorized, "authentication_required")
	}
	for _, role := range []access.Role{access.SystemAdmin, access.Regulator, access.OrgAdmin, access.Role("ROLE_UNKNOWN")} {
		h.setActor(access.Principal{ID: ownerA, Role: role, SubjectID: unitA})
		assertCode(t, h.do(http.MethodGet, base, ""), http.StatusForbidden, "permission_denied")
	}
	h.setActor(access.Principal{ID: ownerA, Role: access.Operator})
	assertCode(t, h.do(http.MethodGet, base, ""), http.StatusForbidden, "permission_denied")
	h.setActor(access.Principal{ID: "", Role: access.Operator, SubjectID: unitA})
	assertCode(t, h.do(http.MethodGet, base, ""), http.StatusUnauthorized, "authentication_required")
	// 新接口只要求会话账号与真实单位 UUID；显示名称 Subject 不参与归属。
	h.setActor(access.Principal{ID: ownerA, Role: access.Operator, SubjectID: unitA})
	if response := h.do(http.MethodGet, base, ""); response.Code != http.StatusOK {
		t.Fatalf("无显示名的运营者应可访问: %d %s", response.Code, response.Body.String())
	}
}

func TestTaskOwnershipIsolationUsesSessionOnly(t *testing.T) {
	h := newTestHarness(t)
	created := h.create(t, "op-owner-a", "甲的任务", contentA, "rv-1")
	// 同单位另一账号既不能读、写、恢复，也不能看版本；统一返回完全相同的 404。
	h.setActor(access.Principal{ID: ownerB, Role: access.Operator, SubjectID: unitA})
	other := h.create(t, "op-owner-b", "乙的任务", contentB, "rv-1")
	if other.TaskID == created.TaskID {
		t.Fatal("不同任务必须分配不同标识")
	}
	foreignPaths := []struct{ method, path, body string }{
		{http.MethodGet, "/api/operator/filing-assistant/tasks/" + created.TaskID, ""},
		{http.MethodPost, "/api/operator/filing-assistant/tasks/" + created.TaskID + "/save", saveBody(t, "op-foreign", 1, contentC, "manual", "越权", "rv-2")},
		{http.MethodPost, "/api/operator/filing-assistant/tasks/" + created.TaskID + "/restore", restoreBody(t, "op-foreign-restore", 1, 1)},
		{http.MethodGet, "/api/operator/filing-assistant/tasks/" + created.TaskID + "/versions", ""},
		{http.MethodGet, "/api/operator/filing-assistant/tasks/" + created.TaskID + "/versions/1", ""},
	}
	missing := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+testUUID(), "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("不存在任务应返回 404: %d", missing.Code)
	}
	for _, item := range foreignPaths {
		response := h.do(item.method, item.path, item.body)
		assertCode(t, response, http.StatusNotFound, "not_found")
		if response.Body.String() != missing.Body.String() {
			t.Fatalf("跨账号 404 泄露存在性差异: %s", response.Body.String())
		}
	}
	list := decodeMap(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks", ""))
	if items, ok := list["items"].([]any); !ok || len(items) != 1 {
		t.Fatalf("乙只能列出自己一任务: %v", list)
	}
	// 同账号但切换会话所属单位也不可见，即使传入旧账号也不能改写归属。
	h.setActor(access.Principal{ID: ownerA, Role: access.Operator, SubjectID: unitB})
	assertCode(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+created.TaskID, ""), http.StatusNotFound, "not_found")
	list = decodeMap(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks", ""))
	if items, ok := list["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("切换单位后不应读到原单位任务: %v", list)
	}
	// 请求体不能覆盖可信归属。
	h.setActor(access.Principal{ID: ownerA, Role: access.Operator, SubjectID: unitA})
	spoof := `{"operationId":"op-spoof","title":"伪造","content":` + contentA + `,"resourceVersion":"rv-1","unitId":"` + unitB + `","ownerUserId":"` + ownerB + `"}`
	assertCode(t, h.do(http.MethodPost, "/api/operator/filing-assistant/tasks", spoof), http.StatusBadRequest, "invalid_input")
	if len(h.store.tasks) != 2 {
		t.Fatalf("拒绝的伪造请求不应创建任务，实际任务数 %d", len(h.store.tasks))
	}
}

func TestTaskCreateReadAndPagination(t *testing.T) {
	h := newTestHarness(t)
	base := "/api/operator/filing-assistant/tasks"
	created := h.create(t, "op-create-1", "  2025 首报  ", contentA, " assistant-web-v1 ")
	first := h.do(http.MethodPost, base, createBody(t, "op-create-1", "2025 首报", contentA, "assistant-web-v1"))
	if first.Code != http.StatusCreated {
		t.Fatalf("创建设备重放应返回原回执: %d %s", first.Code, first.Body.String())
	}
	var replayed Receipt
	if err := json.Unmarshal(first.Body.Bytes(), &replayed); err != nil || replayed != created {
		t.Fatalf("创建回执重放不一致: %v，%s", replayed, first.Body.String())
	}
	if len(h.store.tasks) != 1 {
		t.Fatal("创建重放不应重复建任务")
	}
	conflict := assertCode(t, h.do(http.MethodPost, base, createBody(t, "op-create-1", "另一标题", contentB, "assistant-web-v1")), http.StatusConflict, "operation_conflict")
	if _, leaked := conflict["currentRevision"]; leaked {
		t.Fatal("操作编号冲突不应退化成修订冲突或暴露当前数据")
	}
	detail := h.getTask(t, created.TaskID)
	if detail.Title != "2025 首报" || detail.ResourceVersion != "assistant-web-v1" || detail.CurrentRevision != 1 || detail.Status != "active" || detail.Source != "create" || detail.Actor != ownerA || detail.ParentRevision != nil || detail.ChangeSummary != "创建填报任务" {
		t.Fatalf("创建详情不符: %+v", detail)
	}
	if detail.ContentDigest == "" || detail.CreatedAt.IsZero() || detail.UpdatedAt.IsZero() || detail.RevisionCreatedAt.IsZero() {
		t.Fatalf("详情缺少摘要或时间: %+v", detail)
	}
	var content Content
	if err := json.Unmarshal(detail.Content, &content); err != nil || content.Objects[0].Sheets[0]["form_t6_01_name"] != "学生数据" {
		t.Fatalf("详情内容错误: %s，%v", detail.Content, err)
	}
	versions := decodeMap(t, h.do(http.MethodGet, base+"/"+created.TaskID+"/versions", ""))
	items, ok := versions["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("版本列表错误: %v", versions)
	}
	if _, present := items[0].(map[string]any)["content"]; present {
		t.Fatal("版本列表不应携带完整内容")
	}
	versionOne := decodeMap(t, h.do(http.MethodGet, base+"/"+created.TaskID+"/versions/1", ""))
	if versionOne["revision"].(float64) != 1 || versionOne["source"] != "create" || versionOne["changeSummary"] != "创建填报任务" {
		t.Fatalf("单版本详情错误: %v", versionOne)
	}
	if value, present := versionOne["parentRevision"]; !present || value != nil {
		t.Fatalf("根修订应显式返回 parentRevision:null: %v", versionOne)
	}
	if _, present := versionOne["content"].(map[string]any); !present {
		t.Fatalf("单版本详情缺少内容: %v", versionOne)
	}
	for _, item := range []struct {
		method, path, body, wantCode string
		want                         int
	}{
		{http.MethodGet, base + "/not-a-uuid", "", "not_found", http.StatusNotFound},
		{http.MethodGet, base + "/" + testUUID() + "/versions/1", "", "not_found", http.StatusNotFound},
		{http.MethodGet, base + "/" + created.TaskID + "/versions/0", "", "not_found", http.StatusNotFound},
		{http.MethodGet, base + "/" + created.TaskID + "/versions/abc", "", "not_found", http.StatusNotFound},
		{http.MethodGet, base + "?limit=0", "", "invalid_input", http.StatusBadRequest},
		{http.MethodGet, base + "?limit=101", "", "invalid_input", http.StatusBadRequest},
		{http.MethodGet, base + "?limit=01", "", "invalid_input", http.StatusBadRequest},
		{http.MethodGet, base + "?cursor=bad", "", "invalid_input", http.StatusBadRequest},
		{http.MethodGet, base + "?unitId=" + unitB, "", "invalid_input", http.StatusBadRequest},
		{http.MethodGet, base + "?limit=1&limit=1", "", "invalid_input", http.StatusBadRequest},
		{http.MethodGet, base + "/" + created.TaskID + "/versions?limit=1", "", "invalid_input", http.StatusBadRequest},
	} {
		assertCode(t, h.do(item.method, item.path, item.body), item.want, item.wantCode)
	}
	// 写入足够的任务，从第一页沿不透明游标翻到末尾。
	for index := range 6 {
		h.create(t, "op-page-"+string(rune('a'+index)), "分页"+string(rune('A'+index)), contentA, "rv-page")
	}
	seen := make(map[string]bool)
	cursor := ""
	for page := range 10 {
		path := base + "?limit=2"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		response := h.do(http.MethodGet, path, "")
		if response.Code != http.StatusOK {
			t.Fatalf("第 %d 页失败: %d %s", page, response.Code, response.Body.String())
		}
		var payload struct {
			Items      []TaskSummary `json:"items"`
			NextCursor string        `json:"nextCursor"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if len(payload.Items) == 0 || len(payload.Items) > 2 {
			t.Fatalf("页大小错误: %d", len(payload.Items))
		}
		for _, item := range payload.Items {
			if seen[item.ID] {
				t.Fatalf("分页重复项 %s", item.ID)
			}
			seen[item.ID] = true
		}
		if payload.NextCursor == "" {
			break
		}
		cursor = payload.NextCursor
		if page == 9 {
			t.Fatal("分页未终止")
		}
	}
	if len(seen) != 7 {
		t.Fatalf("分页应覆盖全部 7 个任务，实际 %d", len(seen))
	}
}

func TestTaskSaveNoChangeReplayAndConflict(t *testing.T) {
	h := newTestHarness(t)
	base := "/api/operator/filing-assistant/tasks"
	created := h.create(t, "op-create-save", "保存测试", contentA, "rv-init")
	path := base + "/" + created.TaskID
	save := func(body string) *httptest.ResponseRecorder { return h.do(http.MethodPost, path+"/save", body) }
	// 内容与当前修订相同：即使摘要和资源版本不同也不增版、不更新资源版本，但记录该操作的回执。
	response := save(saveBody(t, "op-noop-1", 1, contentA, "manual", "没有修改", "rv-ignored"))
	if response.Code != http.StatusOK {
		t.Fatalf("无变化保存失败: %d %s", response.Code, response.Body.String())
	}
	var noop Receipt
	_ = json.Unmarshal(response.Body.Bytes(), &noop)
	if noop.Revision != 1 || noop.TaskID != created.TaskID {
		t.Fatalf("无变化应回执当前修订: %+v", noop)
	}
	before := h.getTask(t, created.TaskID)
	if before.CurrentRevision != 1 || before.ResourceVersion != "rv-init" || before.Source != "create" {
		t.Fatalf("无变化保存改变了任务: %+v", before)
	}
	// 真正保存一次，产生 revision 2。
	response = save(saveBody(t, "op-change-1", 1, contentB, "manual", "补充选课数据", "rv-2"))
	if response.Code != http.StatusOK {
		t.Fatalf("保存失败: %d %s", response.Code, response.Body.String())
	}
	var changed Receipt
	_ = json.Unmarshal(response.Body.Bytes(), &changed)
	if changed.Revision != 2 {
		t.Fatalf("应生成 revision 2: %+v", changed)
	}
	afterChange := h.getTask(t, created.TaskID)
	if afterChange.CurrentRevision != 2 || afterChange.ResourceVersion != "rv-2" || afterChange.Source != "manual" || afterChange.ChangeSummary != "补充选课数据" || afterChange.ParentRevision == nil || *afterChange.ParentRevision != 1 {
		t.Fatalf("保存后的当前修订不符: %+v", afterChange)
	}
	if string(afterChange.Content) == "" {
		t.Fatal("保存后缺少内容")
	}
	// 原样重放不再写入，返回原回执。
	replayResponse := save(saveBody(t, "op-change-1", 1, contentB, "manual", "补充选课数据", "rv-2"))
	var replayReceipt Receipt
	if replayResponse.Code != http.StatusOK || json.Unmarshal(replayResponse.Body.Bytes(), &replayReceipt) != nil || replayReceipt != changed {
		t.Fatalf("保存重放回执不一致: %d %s", replayResponse.Code, replayResponse.Body.String())
	}
	// 同操作号异请求，包括异内容和异动作，均为操作编号冲突。
	assertCode(t, save(saveBody(t, "op-change-1", 1, contentC, "manual", "篡改", "rv-2")), http.StatusConflict, "operation_conflict")
	assertCode(t, h.do(http.MethodPost, path+"/restore", restoreBody(t, "op-change-1", 2, 1)), http.StatusConflict, "operation_conflict")
	// 后面再保存一版，早先无变化保存的重放仍返回当时的 revision 2，不受当前修订 3 影响。
	var latest Receipt
	response = save(saveBody(t, "op-noop-2", 2, contentB, "assistant", "排版重算", "rv-ignored-2"))
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &latest) != nil || latest.Revision != 2 {
		t.Fatalf("第二次无变化保存应回执当前修订: %d %s", response.Code, response.Body.String())
	}
	if again := h.getTask(t, created.TaskID); !again.UpdatedAt.Equal(afterChange.UpdatedAt) || again.ResourceVersion != "rv-2" || again.Source != "manual" {
		t.Fatalf("第二次无变化保存改变了任务: %+v", again)
	}
	response = save(saveBody(t, "op-change-2", 2, contentC, "manual", "补充成绩数据", "rv-3"))
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &latest) != nil || latest.Revision != 3 {
		t.Fatalf("第三版保存失败: %d %s", response.Code, response.Body.String())
	}
	replayNoop := save(saveBody(t, "op-noop-1", 1, contentA, "manual", "没有修改", "rv-ignored"))
	var replayNoopReceipt Receipt
	if replayNoop.Code != http.StatusOK || json.Unmarshal(replayNoop.Body.Bytes(), &replayNoopReceipt) != nil || replayNoopReceipt.Revision != 1 {
		t.Fatalf("旧无变化操作重放应返回原 revision 1: %d %s", replayNoop.Code, replayNoop.Body.String())
	}
	// 过期修订冲突只返回可公开字段。
	conflict := assertCode(t, save(saveBody(t, "op-stale", 1, contentD, "manual", "并发修改", "rv-x")), http.StatusConflict, "revision_conflict")
	if len(conflict) != 4 || conflict["currentRevision"].(float64) != 3 {
		t.Fatalf("冲突体应仅有 code/message/currentRevision/updatedAt: %v", conflict)
	}
	if _, err := time.Parse(time.RFC3339Nano, conflict["updatedAt"].(string)); err != nil {
		t.Fatalf("冲突 updatedAt 不是时间: %v", conflict["updatedAt"])
	}
	if strings.Contains(response.Body.String(), "保存测试") || strings.Contains(response.Body.String(), "成绩数据") {
		t.Fatal("冲突响应泄露标题或正文")
	}
	// 无效请求不得回显正文。
	for _, body := range []string{
		`{"operationId":"op-bad","expectedRevision":0,"content":` + contentD + `,"source":"manual","resourceVersion":"rv"}`,
		`{"operationId":"op-bad","expectedRevision":"3","content":` + contentD + `,"source":"manual","resourceVersion":"rv"}`,
		`{"operationId":"op-bad","expectedRevision":3,"content":` + contentD + `,"source":"restore","resourceVersion":"rv"}`,
		`{"operationId":"op-bad","expectedRevision":3,"content":` + contentD + `,"source":"MANUAL","resourceVersion":"rv"}`,
		`{"operationId":"op-bad","expectedRevision":3,"content":` + contentD + `,"source":"manual","resourceVersion":"rv","unitId":"x"}`,
		`{"operationId":"op-bad","expectedRevision":3,"content":` + strings.Replace(contentD, "共享数据", "x", 1) + `,"source":"manual","resourceVersion":""}`,
	} {
		bad := save(body)
		payload := assertCode(t, bad, http.StatusBadRequest, "invalid_input")
		if strings.Contains(payload["message"].(string), "<script>") || strings.Contains(bad.Body.String(), "成绩数据") {
			t.Fatal("错误响应回显输入")
		}
	}
	assertCode(t, save(saveBody(t, "op-bad", 3, contentD, "manual", strings.Repeat("摘", maxSummaryRunes+1), "rv-4")), http.StatusBadRequest, "invalid_input")
	// 历史不可变，列表按倒序。
	versionsResponse := h.do(http.MethodGet, path+"/versions", "")
	var versions revisionPage
	if err := json.Unmarshal(versionsResponse.Body.Bytes(), &versions); err != nil || len(versions.Items) != 3 {
		t.Fatalf("应有 3 个不可变修订: %v %s", err, versionsResponse.Body.String())
	}
	for index, want := range []int64{3, 2, 1} {
		if versions.Items[index].Revision != want {
			t.Fatalf("版本顺序错误: %+v", versions.Items)
		}
	}
	if *versions.Items[0].ParentRevision != 2 || *versions.Items[1].ParentRevision != 1 || versions.Items[2].ParentRevision != nil {
		t.Fatalf("父修订错误: %+v", versions.Items)
	}
	var original, second Content
	one := decodeMap(t, h.do(http.MethodGet, path+"/versions/1", ""))
	two := decodeMap(t, h.do(http.MethodGet, path+"/versions/2", ""))
	_ = json.Unmarshal([]byte(mustEncode(t, one["content"])), &original)
	_ = json.Unmarshal([]byte(mustEncode(t, two["content"])), &second)
	if original.Objects[0].Sheets[0]["form_t6_01_name"] != "学生数据" || second.Objects[0].Sheets[0]["form_t6_01_name"] != "选课数据" {
		t.Fatalf("历史内容被改写: %+v / %+v", original, second)
	}
	if one["contentDigest"] != before.ContentDigest {
		t.Fatal("历史摘要不应变化")
	}
}

func TestTaskRestoreDerivesNewRevision(t *testing.T) {
	h := newTestHarness(t)
	base := "/api/operator/filing-assistant/tasks"
	created := h.create(t, "op-r-create", "恢复测试", contentA, "rv-0")
	path := base + "/" + created.TaskID
	if response := h.do(http.MethodPost, path+"/save", saveBody(t, "op-r-save1", 1, contentB, "manual", "第二版", "rv-2")); response.Code != http.StatusOK {
		t.Fatalf("准备第二版失败: %d %s", response.Code, response.Body.String())
	}
	if response := h.do(http.MethodPost, path+"/save", saveBody(t, "op-r-save2", 2, contentC, "manual", "第三版", "rv-3")); response.Code != http.StatusOK {
		t.Fatalf("准备第三版失败: %d %s", response.Code, response.Body.String())
	}
	restore := func(body string) *httptest.ResponseRecorder { return h.do(http.MethodPost, path+"/restore", body) }
	response := restore(restoreBody(t, "op-r-restore1", 3, 1))
	if response.Code != http.StatusOK {
		t.Fatalf("恢复失败: %d %s", response.Code, response.Body.String())
	}
	var receipt Receipt
	_ = json.Unmarshal(response.Body.Bytes(), &receipt)
	if receipt.TaskID != created.TaskID || receipt.Revision != 4 {
		t.Fatalf("恢复应派生 revision 4: %+v", receipt)
	}
	detail := h.getTask(t, created.TaskID)
	if detail.CurrentRevision != 4 || detail.ParentRevision == nil || *detail.ParentRevision != 3 || detail.Source != "restore" || detail.ChangeSummary != "恢复自第 1 版" || detail.Actor != ownerA {
		t.Fatalf("恢复后的修订元数据错误: %+v", detail)
	}
	if detail.ResourceVersion != "rv-3" || detail.Title != "恢复测试" {
		t.Fatalf("恢复不应改变当前资源版本或标题: %+v", detail)
	}
	var restored, original Content
	_ = json.Unmarshal(detail.Content, &restored)
	_ = json.Unmarshal([]byte(contentA), &original)
	if restored.Objects[0].Sheets[0]["form_t6_01_name"] != original.Objects[0].Sheets[0]["form_t6_01_name"] {
		t.Fatalf("恢复内容不是所选旧版: %s", detail.Content)
	}
	old := decodeMap(t, h.do(http.MethodGet, path+"/versions/1", ""))
	if old["contentDigest"] != detail.ContentDigest {
		t.Fatal("恢复副本应与旧版具有同一内容摘要")
	}
	for revision, name := range map[string]string{"2": "选课数据", "3": "成绩数据"} {
		item := decodeMap(t, h.do(http.MethodGet, path+"/versions/"+revision, ""))
		if !strings.Contains(mustEncode(t, item["content"]), name) {
			t.Fatalf("恢复改写了历史版本 %s", revision)
		}
	}
	// 重放后继续修改，再重放仍返回原 revision 4。
	replay := restore(restoreBody(t, "op-r-restore1", 3, 1))
	if replay.Code != http.StatusOK || replay.Body.String() != response.Body.String() {
		t.Fatalf("恢复重放不一致: %d %s", replay.Code, replay.Body.String())
	}
	assertCode(t, restore(restoreBody(t, "op-r-restore1", 3, 2)), http.StatusConflict, "operation_conflict")
	assertCode(t, restore(restoreBody(t, "op-r-stale", 3, 1)), http.StatusConflict, "revision_conflict")
	assertCode(t, restore(restoreBody(t, "op-r-missing", 4, 99)), http.StatusNotFound, "not_found")
	assertCode(t, restore(`{"operationId":"op-r-zero","expectedRevision":4,"fromRevision":0}`), http.StatusBadRequest, "invalid_input")
	assertCode(t, restore(`{"operationId":"op-r-zero","expectedRevision":4,"fromRevision":1.5}`), http.StatusBadRequest, "invalid_input")
	assertCode(t, restore(`{"operationId":"op-r-zero","expectedRevision":4,"fromRevision":1,"source":"manual"}`), http.StatusBadRequest, "invalid_input")
	if response := h.do(http.MethodPost, path+"/save", saveBody(t, "op-r-save3", 4, contentD, "manual", "恢复后修改", "rv-5")); response.Code != http.StatusOK {
		t.Fatalf("恢复后保存失败: %d %s", response.Code, response.Body.String())
	}
	replayAgain := decodeMap(t, restore(restoreBody(t, "op-r-restore1", 3, 1)))
	if replayAgain["revision"].(float64) != 4 {
		t.Fatalf("后续写入不应改变原恢复回执: %v", replayAgain)
	}
	versions := decodeMap(t, h.do(http.MethodGet, path+"/versions", ""))
	if items := versions["items"].([]any); len(items) != 5 {
		t.Fatalf("恢复和后续保存后应有 5 个不可变修订: %d", len(items))
	}
}

func TestTaskConcurrentExpectedRevisionAndSameOperation(t *testing.T) {
	h := newTestHarness(t)
	created := h.create(t, "op-race-create", "并发测试", contentA, "rv-1")
	path := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/save"
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for index, body := range []string{
		saveBody(t, "op-race-a", 1, contentB, "manual", "甲", "rv-a"),
		saveBody(t, "op-race-b", 1, contentC, "manual", "乙", "rv-b"),
	} {
		if index == 1 {
			body = saveBody(t, "op-race-b", 1, contentC, "manual", "乙", "rv-b")
		}
		wg.Add(1)
		go func(payload string) {
			defer wg.Done()
			<-start
			responses <- h.do(http.MethodPost, path, payload)
		}(body)
	}
	close(start)
	wg.Wait()
	close(responses)
	successes, conflicts := 0, 0
	for response := range responses {
		if response.Code == http.StatusOK {
			successes++
			continue
		}
		conflicts++
		payload := assertCode(t, response, http.StatusConflict, "revision_conflict")
		if payload["currentRevision"].(float64) != 2 {
			t.Fatalf("冲突应返回已提交的新修订 2: %v", payload)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("同预期修订并发必须一成一冲突，实际成功 %d 冲突 %d", successes, conflicts)
	}
	if detail := h.getTask(t, created.TaskID); detail.CurrentRevision != 2 {
		t.Fatalf("并发后应仅有 revision 2: %+v", detail)
	}
	// 同 operationId 同请求并发，只能产生一个修订，两方都应取得相同原回执。
	start = make(chan struct{})
	sameResponses := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			sameResponses <- h.do(http.MethodPost, path, saveBody(t, "op-race-same", 2, contentD, "manual", "同请求", "rv-d"))
		}()
	}
	close(start)
	wg.Wait()
	close(sameResponses)
	var firstReceipt Receipt
	for response := range sameResponses {
		if response.Code != http.StatusOK {
			t.Fatalf("同操作重放失败: %d %s", response.Code, response.Body.String())
		}
		var receipt Receipt
		_ = json.Unmarshal(response.Body.Bytes(), &receipt)
		if receipt.Revision != 3 || receipt.TaskID != created.TaskID {
			t.Fatalf("同操作回执错误: %+v", receipt)
		}
		if firstReceipt.TaskID == "" {
			firstReceipt = receipt
		} else if receipt != firstReceipt {
			t.Fatalf("同请求并发返回不同回执: %+v / %+v", firstReceipt, receipt)
		}
	}
	versions := decodeMap(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/versions", ""))
	if items := versions["items"].([]any); len(items) != 3 {
		t.Fatalf("同操作并发只应产生一个 revision，实际共有 %d 个版本", len(items))
	}
}

func TestTaskHandlerRejectsMalformedOversizeAndNonJSON(t *testing.T) {
	h := newTestHarness(t)
	base := "/api/operator/filing-assistant/tasks"
	assertCode(t, h.raw(http.MethodPost, base, createBody(t, "op-type", "任务", contentA, "rv"), "text/plain"), http.StatusBadRequest, "invalid_input")
	for _, body := range []string{
		`not-json`,
		`[]`,
		`null`,
		`{} trailing`,
		`{"operationId":"op-json","operationId":"op-json2","title":"任务","content":` + contentA + `,"resourceVersion":"rv"}`,
		`{"operationId":"op-json","title":123,"content":` + contentA + `,"resourceVersion":"rv"}`,
		`{"operationId":"op-json","title":"任务","content":[],"resourceVersion":"rv"}`,
		`{"operationId":"op-json","title":"任务","content":` + contentA + `,"resourceVersion":"rv","unknown":true}`,
	} {
		response := h.do(http.MethodPost, base, body)
		assertCode(t, response, http.StatusBadRequest, "invalid_input")
		if strings.Contains(response.Body.String(), "op-json") || strings.Contains(response.Body.String(), "<html") {
			t.Fatal("错误响应回显了输入或 HTML")
		}
	}
	if len(h.store.tasks) != 0 {
		t.Fatal("畸形请求不应写入任务")
	}
	// 超过 4 MiB 的请求在 JSON 校验前即被限制。
	oversize := `{"operationId":"op-large","title":"大请求","content":"` + strings.Repeat("a", maxRequestBytes+1) + `","resourceVersion":"rv"}`
	assertCode(t, h.do(http.MethodPost, base, oversize), http.StatusRequestEntityTooLarge, "too_large")
	if len(h.store.tasks) != 0 {
		t.Fatal("超大请求不应写入任务")
	}
}
