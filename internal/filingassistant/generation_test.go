package filingassistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"grade-business/internal/access"
)

func TestGenerationPreflightArchivesExactReport(t *testing.T) {
	h, fake := newGenerationHarness(t)
	fake.issues = []preflightIssue{
		{FieldID: "form_t6_02_grade", Code: "invalid_option", Message: "首张选项无效"},
		{FieldID: "form_t6_02_grade", Code: "invalid_option", Message: "附加表选项无效", SheetIndex: 1},
	}
	created := h.create(t, "op-generation-preflight", "预检任务", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	response := h.do(http.MethodPost, base+"/preflight", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if response.Code != http.StatusOK {
		t.Fatalf("预检失败: %d %s", response.Code, response.Body.String())
	}
	var view preflightCheckView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Kind != "preflight" || view.TaskID != created.TaskID || view.Revision != 1 || view.ObjectIndex != 0 ||
		view.ResourceVersion != generationRV || !uuidRE.MatchString(view.CheckID) || view.CreatedAt.IsZero() {
		t.Fatalf("预检归档元数据错误: %+v", view)
	}
	if view.Report.CheckedCount != 6 || !reflect.DeepEqual(view.Report.Issues, fake.issues) {
		t.Fatalf("规则报告必须原样保留助手结果: %+v", view.Report)
	}
	guidesRequests := fake.recorded(http.MethodGet, "/v1/guides")
	preflightRequests := fake.recorded(http.MethodPost, "/v1/documents/preflight")
	if len(guidesRequests) != 1 || len(preflightRequests) != 1 {
		t.Fatalf("一次预检应读取一次固定目录并调用一次预检，实际 %d/%d", len(guidesRequests), len(preflightRequests))
	}
	for _, record := range append(guidesRequests, preflightRequests...) {
		if record.Header.Get("Authorization") != "Bearer "+generationToken || record.Header.Get("Cookie") != "" ||
			record.Header.Get(assistantResourceVersionHeader) != generationRV {
			t.Fatalf("出站请求的凭据、Cookie 或资源版本错误: %+v", record.Header)
		}
	}
	if preflightRequests[0].Header.Get("Content-Type") != "application/json" {
		t.Fatal("助手预检请求必须为 JSON")
	}
	rawBody := string(preflightRequests[0].Body)
	if containsGenerationMarker(rawBody) {
		t.Fatalf("预检请求混入内部保留键或导出选项: %s", rawBody)
	}
	generic, sent := decodeSentPreflight(t, rawBody)
	if len(generic) != 2 || sent.FieldValues["form_cover_unit_name"] != "生成测试大学" ||
		sent.FieldValues["form_t2_index"] != "1" || sent.FieldValues["form_t2_total"] != "1" ||
		sent.FieldValues["form_t6_index"] != "1" || sent.FieldValues["form_t6_total"] != "2" ||
		sent.FieldValues["form_t6_02_grade"] != "非法甲" {
		t.Fatalf("预检首张编号或取值错误: %v", generic)
	}
	if len(sent.AdditionalDataSheets) != 1 || sent.AdditionalDataSheets[0]["form_t6_01_name"] != "选课数据" ||
		sent.AdditionalDataSheets[0]["form_t6_index"] != "2" || sent.AdditionalDataSheets[0]["form_t6_total"] != "2" {
		t.Fatalf("附加表六顺序或编号错误: %+v", sent.AdditionalDataSheets)
	}
	if view.InputDigest != digestBytes(preflightRequests[0].Body) {
		t.Fatal("预检输入摘要未绑定实际发送的编号结果")
	}
	canonicalReport, _ := json.Marshal(view.Report)
	if view.ResultDigest != digestBytes(canonicalReport) {
		t.Fatal("预检结果摘要未绑定归档规则报告")
	}
	archived := h.do(http.MethodGet, base+"/checks/"+view.CheckID, "")
	if archived.Code != http.StatusOK {
		t.Fatalf("读取预检归档失败: %d %s", archived.Code, archived.Body.String())
	}
	assertGoldenJSON(t, "预检响应与归档读取", archived.Body.Bytes(), response.Body.Bytes())
	if len(h.store.checks) != 1 || len(h.store.tasks[created.TaskID].revisions) != 1 {
		t.Fatal("预检归档不得新增任务修订或重复记录")
	}
	if len(fake.recorded(http.MethodPost, "/v1/documents/export")) != 0 {
		t.Fatal("预检不得调用导出")
	}
}

func TestGenerationExportArchivesSkippedItemsAndVersion(t *testing.T) {
	h, fake := newGenerationHarness(t)
	fake.issues = []preflightIssue{
		{FieldID: "form_t6_02_grade", Code: "invalid_option", Message: "首张选项无效"},
		{FieldID: "form_t6_02_grade", Code: "invalid_option", Message: "附加表选项无效", SheetIndex: 1},
	}
	created := h.create(t, "op-generation-export", "导出任务", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	export := func(body map[string]any) *httptest.ResponseRecorder {
		return h.do(http.MethodPost, base+"/exports", mustEncode(t, body))
	}
	// 未存档预检不得排除任何字段。
	skipAdditional := []map[string]any{{"fieldId": "form_t6_02_grade", "sheetIndex": 1}}
	assertCode(t, export(map[string]any{"expectedRevision": 1, "skip": skipAdditional}), http.StatusConflict, "skip_not_allowed")
	if len(fake.recorded(http.MethodPost, "/v1/documents/export")) != 0 || len(h.store.checks) != 0 {
		t.Fatal("无预检归档的跳过请求不应调用导出或归档")
	}
	preflight := h.do(http.MethodPost, base+"/preflight", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if preflight.Code != http.StatusOK {
		t.Fatalf("准备预检失败: %d %s", preflight.Code, preflight.Body.String())
	}
	// 非 invalid_option 或错误张次均拒绝，且不得自动删减 skip 再试。
	for _, badSkip := range [][]map[string]any{
		{{"fieldId": "form_t6_01_name", "sheetIndex": 1}},
		{{"fieldId": "form_t6_02_grade", "sheetIndex": 2}},
	} {
		assertCode(t, export(map[string]any{"expectedRevision": 1, "skip": badSkip}), http.StatusConflict, "skip_not_allowed")
	}
	if len(fake.recorded(http.MethodPost, "/v1/documents/export")) != 0 || len(h.store.checks) != 1 {
		t.Fatal("被拒绝的跳过项不应触达导出或留下归档")
	}
	response := export(map[string]any{"expectedRevision": 1, "skip": skipAdditional})
	if response.Code != http.StatusOK {
		t.Fatalf("合法跳过导出失败: %d %s", response.Code, response.Body.String())
	}
	if response.Body.String() != string(fake.archive) || response.Header().Get("Content-Type") != "application/zip" ||
		!strings.Contains(response.Header().Get("Content-Disposition"), "DBFiling.zip") {
		t.Fatalf("导出 ZIP 或响应头错误: ct=%s cd=%s", response.Header().Get("Content-Type"), response.Header().Get("Content-Disposition"))
	}
	checkID := response.Header().Get("X-Filing-Check-Id")
	if !uuidRE.MatchString(checkID) || response.Header().Get("X-Filing-Revision") != "1" ||
		response.Header().Get("X-Filing-Object-Index") != "0" ||
		response.Header().Get("X-Filing-Result-Digest") != digestBytes(fake.archive) {
		t.Fatalf("导出归档响应头不完整: %v", response.Header())
	}
	exports := fake.recorded(http.MethodPost, "/v1/documents/export")
	if len(exports) != 1 {
		t.Fatalf("应只调用一次导出，实际 %d", len(exports))
	}
	record := exports[0]
	if record.Header.Get("Authorization") != "Bearer "+generationToken || record.Header.Get("Cookie") != "" ||
		record.Header.Get(assistantResourceVersionHeader) != generationRV {
		t.Fatal("导出出站请求凭据、Cookie 或资源版本错误")
	}
	var sent map[string]any
	if err := json.Unmarshal(record.Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent["formFormat"] != "doc+docx" {
		t.Fatalf("导出格式应为旧 UI 的 doc+docx: %v", sent["formFormat"])
	}
	if proofs, ok := sent["proofImages"].(map[string]any); !ok || len(proofs) != 0 {
		t.Fatalf("导出必须包含 proofImages 映射: %v", sent["proofImages"])
	}
	if _, hasWord := sent["wordDetails"]; hasWord {
		t.Fatal("无有效 Word 附加项时不应发送 wordDetails")
	}
	first := sent["fieldValues"].(map[string]any)
	if first["form_t6_02_grade"] != "非法甲" || first["form_t6_index"] != "1" || first["form_t6_total"] != "2" {
		t.Fatalf("首张未勾选的字段不得被链式删除: %v", first)
	}
	additional := sent["additionalDataSheets"].([]any)
	if len(additional) != 1 {
		t.Fatalf("附加表数量错误: %d", len(additional))
	}
	second := additional[0].(map[string]any)
	if _, present := second["form_t6_02_grade"]; present || second["form_t6_01_name"] != "选课数据" || second["form_t6_index"] != "2" {
		t.Fatalf("仅附加表六指定无效选框应被排除: %v", second)
	}
	stored := h.store.checks[checkID].check
	if stored.Kind != checkKindExport || stored.Revision != 1 || stored.ObjectIndex != 0 || stored.ResourceVersion != generationRV ||
		stored.InputDigest != digestBytes(record.Body) || stored.ResultDigest != digestBytes(fake.archive) || stored.Report != nil ||
		!reflect.DeepEqual(stored.SkipItems, []skipItem{{"form_t6_02_grade", 1}}) {
		t.Fatalf("导出归档元数据错误: %+v", stored)
	}
	metadata := h.do(http.MethodGet, base+"/checks/"+checkID, "")
	if metadata.Code != http.StatusOK {
		t.Fatalf("读取导出归档失败: %d %s", metadata.Code, metadata.Body.String())
	}
	var detail exportCheckView
	if err := json.Unmarshal(metadata.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Kind != "export" || detail.CheckID != checkID || detail.TaskID != created.TaskID ||
		!reflect.DeepEqual(detail.SkipItems, []skipItem{{"form_t6_02_grade", 1}}) || detail.ResultDigest != digestBytes(fake.archive) {
		t.Fatalf("导出归档详情错误: %+v", detail)
	}
	var detailMap map[string]any
	_ = json.Unmarshal(metadata.Body.Bytes(), &detailMap)
	if _, hasReport := detailMap["report"]; hasReport || len(metadata.Body.Bytes()) > 4096 {
		t.Fatal("导出归档不得返回报告、ZIP 或任务正文")
	}
	// 没有 skip 时同样可导出，归档 skipItems 为空数组。
	plain := export(map[string]any{"expectedRevision": 1})
	if plain.Code != http.StatusOK {
		t.Fatalf("无跳过导出失败: %d %s", plain.Code, plain.Body.String())
	}
	plainID := plain.Header().Get("X-Filing-Check-Id")
	if plainID == checkID || len(h.store.checks[plainID].check.SkipItems) != 0 {
		t.Fatal("无跳过导出应单独归档且不继承上次跳过项")
	}
	plainBody := fake.requestBodyString(http.MethodPost, "/v1/documents/export", 1)
	if !strings.Contains(plainBody, "非法乙") {
		t.Fatal("无跳过导出应保留全部已填字段")
	}
	// 省略 sheetIndex 归一为 0，只能删除首张已存档无效选框。
	firstSkip := export(map[string]any{"expectedRevision": 1, "skip": []map[string]any{{"fieldId": "form_t6_02_grade"}}})
	if firstSkip.Code != http.StatusOK {
		t.Fatalf("首张合法跳过导出失败: %d %s", firstSkip.Code, firstSkip.Body.String())
	}
	if got := h.store.checks[firstSkip.Header().Get("X-Filing-Check-Id")].check.SkipItems; !reflect.DeepEqual(got, []skipItem{{"form_t6_02_grade", 0}}) {
		t.Fatalf("省略的 sheetIndex 应归档为 0: %+v", got)
	}
	firstBody := fake.requestBodyString(http.MethodPost, "/v1/documents/export", 2)
	var firstSent map[string]any
	_ = json.Unmarshal([]byte(firstBody), &firstSent)
	if _, present := firstSent["fieldValues"].(map[string]any)["form_t6_02_grade"]; present {
		t.Fatal("首张跳过字段仍被发送")
	}
	if !strings.Contains(firstBody, "非法乙") {
		t.Fatal("首张跳过不应删除附加表中的同名字段")
	}
	// 任务产生新修订后，旧预检不得授权新修订跳过；结果必须绑定请求修订。
	nextContent := strings.Replace(generationContent, "教务系统", "教务系统第二版", 1)
	saved := h.do(http.MethodPost, base+"/save", saveBody(t, "op-generation-save2", 1, nextContent, "manual", "更新任务", generationRV))
	if saved.Code != http.StatusOK {
		t.Fatalf("准备第二修订失败: %d %s", saved.Code, saved.Body.String())
	}
	assertCode(t, export(map[string]any{"expectedRevision": 2, "skip": skipAdditional}), http.StatusConflict, "skip_not_allowed")
	if got := export(map[string]any{"expectedRevision": 2}); got.Code != http.StatusOK {
		t.Fatalf("新修订无跳过导出失败: %d %s", got.Code, got.Body.String())
	}
	latestID := export(map[string]any{"expectedRevision": 2}).Header().Get("X-Filing-Check-Id")
	latest := h.store.checks[latestID].check
	if latest.Revision != 2 || latest.ObjectIndex != 0 || len(latest.SkipItems) != 0 {
		t.Fatalf("修订绑定未更新: %+v", latest)
	}
}

func TestGenerationStaleRevisionAndInputBoundaries(t *testing.T) {
	h, fake := newGenerationHarness(t)
	created := h.create(t, "op-generation-validate", "边界测试", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	for _, route := range []string{"/preflight", "/exports"} {
		stale := h.do(http.MethodPost, base+route, mustEncode(t, map[string]any{"expectedRevision": 2}))
		body := assertCode(t, stale, http.StatusConflict, "revision_conflict")
		if len(body) != 4 || body["currentRevision"].(float64) != 1 || body["updatedAt"] == nil {
			t.Fatalf("过期修订必须与保存冲突同形: %v", body)
		}
		for _, payload := range []string{
			`{}`,
			`{"expectedRevision":0}`,
			`{"expectedRevision":"1"}`,
			`{"expectedRevision":1.0}`,
			`{"expectedRevision":1,"objectIndex":-1}`,
			`{"expectedRevision":1,"objectIndex":1}`,
			`{"expectedRevision":1,"objectIndex":0.5}`,
			`{"expectedRevision":1,"organization":"other"}`,
		} {
			assertCode(t, h.do(http.MethodPost, base+route, payload), http.StatusBadRequest, "invalid_input")
		}
		assertCode(t, h.do(http.MethodPost, base+route+"?limit=1", mustEncode(t, map[string]any{"expectedRevision": 1})), http.StatusBadRequest, "invalid_input")
	}
	if len(fake.recorded(http.MethodGet, "/v1/guides")) != 0 || len(h.store.checks) != 0 {
		t.Fatal("过期或畸形请求不得调用助手或生成归档")
	}
	for _, payload := range []string{
		`{"expectedRevision":1,"skip":{}}`,
		`{"expectedRevision":1,"skip":[{"fieldId":"form_t6_02_grade","sheetIndex":-1}]}`,
		`{"expectedRevision":1,"skip":[{"fieldId":"form_t6_02_grade","sheetIndex":0.5}]}`,
		`{"expectedRevision":1,"skip":[{"fieldId":"form_t6_02_grade","sheetIndex":1,"extra":1}]}`,
		`{"expectedRevision":1,"skip":[{"fieldId":"<script>","sheetIndex":1}]}`,
		`{"expectedRevision":1,"skip":[{"fieldId":"form_t6_02_grade","sheetIndex":1},{"fieldId":"form_t6_02_grade","sheetIndex":1}]}`,
	} {
		response := h.do(http.MethodPost, base+"/exports", payload)
		assertCode(t, response, http.StatusBadRequest, "invalid_input")
		if strings.Contains(response.Body.String(), "<script>") {
			t.Fatal("畸形跳过项不应回显输入")
		}
	}
	if len(fake.recorded(http.MethodGet, "/v1/guides")) != 0 || len(h.store.checks) != 0 {
		t.Fatal("畸形跳过项应在访问助手或落归档前被拒绝")
	}
}

func TestGenerationResourceVersionMismatchAndUnavailable(t *testing.T) {
	h, fake := newGenerationHarness(t)
	created := h.create(t, "op-generation-version", "版本测试", generationContent, generationRVOld)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	for _, route := range []string{"/preflight", "/exports"} {
		response := h.do(http.MethodPost, base+route, mustEncode(t, map[string]any{"expectedRevision": 1}))
		assertCode(t, response, http.StatusConflict, "resource_version_mismatch")
	}
	if fake.count(http.MethodGet, "/v1/guides") != 2 || fake.count(http.MethodPost, "/v1/documents/preflight") != 0 ||
		fake.count(http.MethodPost, "/v1/documents/export") != 0 || len(h.store.checks) != 0 {
		t.Fatal("版本不符必须停止，不得降级到新资源继续预检或导出")
	}
	// 目录读取时尚一致，真正预检/导出前热更新为另一版本：同样返回冲突且不归档。
	h2, fake2 := newGenerationHarness(t)
	created2 := h2.create(t, "op-generation-hot-version", "热更新版本", generationContent, generationRV)
	base2 := "/api/operator/filing-assistant/tasks/" + created2.TaskID
	fake2.preflightStatus = http.StatusConflict
	fake2.problemCode = "resource_version_mismatch"
	assertCode(t, h2.do(http.MethodPost, base2+"/preflight", mustEncode(t, map[string]any{"expectedRevision": 1})), http.StatusConflict, "resource_version_mismatch")
	fake2.preflightStatus = 0
	fake2.exportStatus = http.StatusConflict
	fake2.problemCode = "resource_version_mismatch"
	assertCode(t, h2.do(http.MethodPost, base2+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1})), http.StatusConflict, "resource_version_mismatch")
	if len(h2.store.checks) != 0 {
		t.Fatal("助手版本校验失败时不得留下成功归档")
	}
	// 服务端装配缺失或不合法：明确 503，不影响任务保存和读取。
	h3 := newTestHarness(t)
	created3 := h3.create(t, "op-generation-disabled", "未启用助手", generationContent, generationRV)
	base3 := "/api/operator/filing-assistant/tasks/" + created3.TaskID
	for _, route := range []string{"/preflight", "/exports"} {
		assertCode(t, h3.do(http.MethodPost, base3+route, mustEncode(t, map[string]any{"expectedRevision": 1})), http.StatusServiceUnavailable, "assistant_unavailable")
	}
	if len(h3.store.checks) != 0 || h3.getTask(t, created3.TaskID).CurrentRevision != 1 {
		t.Fatal("助手关闭不得影响已保存任务或生成伪归档")
	}
	// 上游不可达与协议异常分开映射，均不得返回 ZIP 或落归档。
	h4, fake4 := newGenerationHarness(t)
	created4 := h4.create(t, "op-generation-bad-response", "协议异常", generationContent, generationRV)
	base4 := "/api/operator/filing-assistant/tasks/" + created4.TaskID
	fake4.badCheckedCount = true
	assertCode(t, h4.do(http.MethodPost, base4+"/preflight", mustEncode(t, map[string]any{"expectedRevision": 1})), http.StatusBadGateway, "assistant_failed")
	if len(h4.store.checks) != 0 {
		t.Fatal("错误 checkedCount 的报告不得归档")
	}
	fake4.badCheckedCount = false
	fake4.exportStatus = http.StatusServiceUnavailable
	fake4.problemCode = "resources_unavailable"
	exportFailure := h4.do(http.MethodPost, base4+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	assertCode(t, exportFailure, http.StatusServiceUnavailable, "assistant_unavailable")
	if strings.HasPrefix(exportFailure.Header().Get("Content-Type"), "application/zip") || len(h4.store.checks) != 0 {
		t.Fatal("上游失败不得伪装 ZIP 成功或归档")
	}
	// 连接被拒绝同样明确 503。
	h5, fake5 := newGenerationHarness(t)
	created5 := h5.create(t, "op-generation-unreachable", "不可达", generationContent, generationRV)
	address := fake5.server.URL
	fake5.server.Close()
	h5.service.assistant = newAssistantClient(address, generationToken)
	assertCode(t, h5.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created5.TaskID+"/preflight", mustEncode(t, map[string]any{"expectedRevision": 1})), http.StatusServiceUnavailable, "assistant_unavailable")
}

func TestGenerationOwnershipAndCheckIsolation(t *testing.T) {
	h, fake := newGenerationHarness(t)
	created := h.create(t, "op-generation-owner", "归属任务", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	preflight := h.do(http.MethodPost, base+"/preflight", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if preflight.Code != http.StatusOK {
		t.Fatalf("准备归档失败: %d %s", preflight.Code, preflight.Body.String())
	}
	var view preflightCheckView
	_ = json.Unmarshal(preflight.Body.Bytes(), &view)
	requests := len(fake.requests)
	missingCheck := h.do(http.MethodGet, base+"/checks/"+testUUID(), "")
	if missingCheck.Code != http.StatusNotFound {
		t.Fatalf("不存在归档应 404: %d", missingCheck.Code)
	}
	for _, actor := range []struct {
		id, unit string
	}{
		{ownerB, unitA},
		{ownerA, unitB},
	} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		for _, item := range []struct{ method, path, body string }{
			{http.MethodPost, base + "/preflight", mustEncode(t, map[string]any{"expectedRevision": 1})},
			{http.MethodPost, base + "/exports", mustEncode(t, map[string]any{"expectedRevision": 1})},
			{http.MethodGet, base + "/checks/" + view.CheckID, ""},
			{http.MethodGet, base + "/checks/not-a-uuid", ""},
		} {
			response := h.do(item.method, item.path, item.body)
			assertCode(t, response, http.StatusNotFound, "not_found")
			if response.Body.String() != missingCheck.Body.String() {
				t.Fatal("越权响应不得泄露记录存在性")
			}
		}
	}
	if len(fake.requests) != requests || len(h.store.checks) != 1 {
		t.Fatal("越权请求不得访问助手或创建归档")
	}
	h.setActor(accessPrincipal(ownerA, unitA))
	second := h.create(t, "op-generation-other-task", "另一任务", generationContent, generationRV)
	crossTask := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+second.TaskID+"/checks/"+view.CheckID, "")
	assertCode(t, crossTask, http.StatusNotFound, "not_found")
}

// accessPrincipal 构造真实会话形状的运营者主体，供本包处理器隔离测试使用。
func accessPrincipal(owner, unit string) access.Principal {
	return access.Principal{ID: owner, Role: access.Operator, SubjectID: unit}
}
