package filingassistant

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

var factConfirmationGuides = []assistantGuide{
	{FieldID: "form_cover_unit_name", ValidatorRule: guideRule{Type: "text"}, Fact: "unit"},
	{FieldID: "form_t1_01_unit_name", ValidatorRule: guideRule{Type: "text"}, Fact: "unit"},
	{FieldID: "report_sign_unit", ValidatorRule: guideRule{Type: "text"}, Fact: "unit"},
	{FieldID: "form_t2_01_system_name", ValidatorRule: guideRule{Type: "text"}, Fact: "object"},
	{FieldID: "report_title_name", ValidatorRule: guideRule{Type: "text"}, Fact: "object"},
	{FieldID: "report_conclusion_name", ValidatorRule: guideRule{Type: "text"}, Fact: "object"},
	{FieldID: "report_summary_name", ValidatorRule: guideRule{Type: "text"}, Fact: "object"},
	{FieldID: "form_t3_03_level", ValidatorRule: guideRule{Type: "select", Options: []string{"第二级", "第三级"}}, Fact: "level"},
	{FieldID: "report_conclusion_level", ValidatorRule: guideRule{Type: "select", Options: []string{"第二级", "第三级"}}, Fact: "level"},
	{FieldID: "report_summary_level", ValidatorRule: guideRule{Type: "select", Options: []string{"第二级", "第三级"}}, Fact: "level"},
	{FieldID: "form_t3_01_level", ValidatorRule: guideRule{Type: "text"}, Fact: "informationLevel"},
	{FieldID: "report_information_level", ValidatorRule: guideRule{Type: "text"}, Fact: "informationLevel"},
	{FieldID: "report_summary_information", ValidatorRule: guideRule{Type: "text"}, Fact: "informationLevel"},
	{FieldID: "form_t3_02_level", ValidatorRule: guideRule{Type: "text"}, Fact: "serviceLevel"},
	{FieldID: "report_service_level", ValidatorRule: guideRule{Type: "text"}, Fact: "serviceLevel"},
	{FieldID: "report_summary_service", ValidatorRule: guideRule{Type: "text"}, Fact: "serviceLevel"},
}

const (
	factPendingShared  = `{"form_cover_unit_name":{"message":"原待核说明","edited":true}}`
	factPendingObject0 = `{"form_t2_01_system_name":{"message":"对象待核甲","edited":true}}`
	factPendingSheet0  = `{"form_t6_01_name":{"message":"表六待核甲","edited":false}}`
	factPendingSheet1  = `{"form_t6_01_name":{"message":"表六待核乙","edited":false}}`
)

func factRichContent(t *testing.T) string {
	t.Helper()
	content := Content{SchemaVersion: 1, Selected: 0,
		Shared: map[string]string{
			"form_cover_unit_name": "旧单位", "form_t1_01_unit_name": "旧单位",
			"_pendingChecks":                  factPendingShared,
			"_chunk_form_t1_11_affiliation_0": "旧隶属甲", "_chunk_form_t1_11_affiliation_1": "旧隶属乙",
		},
		Objects: []ContentObject{
			{Values: map[string]string{
				"form_t2_01_system_name": "旧系统甲", "report_title_name": "旧标题甲", "report_conclusion_name": "旧结论名甲", "report_summary_name": "旧摘要名甲",
				"report_sign_unit": "旧落款甲", "form_t3_03_level": "旧等级甲", "report_conclusion_level": "旧等级甲", "report_summary_level": "旧等级甲",
				"form_t3_01_level": "旧信息甲", "report_information_level": "旧信息甲", "report_summary_information": "旧信息甲",
				"form_t3_02_level": "旧服务甲", "report_service_level": "旧服务甲", "report_summary_service": "旧服务甲",
				"form_t2_04_business_description": "业务原文甲", "_pendingChecks": factPendingObject0,
				"_wordDetails": `{"form_record_number":"记录甲"}`, "_current": "0",
			}, Sheets: []map[string]string{{"form_t6_01_name": "数据甲", "form_t6_02_grade": "第二级", "_pendingChecks": factPendingSheet0}}},
			{Values: map[string]string{
				"form_t2_01_system_name": "旧系统乙", "report_title_name": "旧标题乙", "report_conclusion_name": "旧结论乙", "report_summary_name": "旧摘要乙",
				"report_sign_unit": "旧落款乙", "form_t3_03_level": "旧等级乙", "report_conclusion_level": "旧等级乙", "report_summary_level": "旧等级乙",
				"form_t3_01_level": "旧信息乙", "report_information_level": "旧信息乙", "report_summary_information": "旧信息乙",
				"form_t3_02_level": "旧服务乙", "report_service_level": "旧服务乙", "report_summary_service": "旧服务乙",
				"form_t2_04_business_description": "业务原文乙", "_wordDetails": `{"form_object_number":"编号乙"}`, "_current": "0",
			}, Sheets: []map[string]string{{"form_t6_01_name": "数据乙", "_pendingChecks": factPendingSheet1}}},
		},
	}
	raw, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func newFactHarness(t *testing.T) (*testHarness, *fakeAssistant, Receipt, Content) {
	t.Helper()
	h := newTestHarness(t)
	fake := newFakeAssistant(t)
	fake.guides = append([]assistantGuide(nil), factConfirmationGuides...)
	h.service.assistant = fake.client()
	created := h.create(t, "op-fact-create", "事实确认", factRichContent(t), generationRV)
	before := h.getTask(t, created.TaskID)
	initial, err := decodeStoredContent(before.Content)
	if err != nil {
		t.Fatal(err)
	}
	return h, fake, created, initial
}

func factConfirmBody(t *testing.T, expected int64, op, fact, value string, objectIndex *int) string {
	t.Helper()
	input := map[string]any{"expectedRevision": expected, "operationId": op, "fact": fact, "value": value}
	if objectIndex != nil {
		input["objectIndex"] = *objectIndex
	}
	return mustEncode(t, input)
}

func decodeFactResponse(t *testing.T, code int, raw []byte, status int, wantRevision int64) factConfirmResponse {
	t.Helper()
	if code != status {
		t.Fatalf("事实确认期望HTTP%d，实际%d: %s", status, code, raw)
	}
	var response factConfirmResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	if response.Revision != wantRevision || response.TaskID == "" || response.Fact == "" || response.AffectedFieldIDs == nil {
		t.Fatalf("事实确认回执错误: %+v", response)
	}
	return response
}

func TestFactConfirmUnitGroupCrossObjectAndPreservesExtendedState(t *testing.T) {
	h, fake, created, initial := newFactHarness(t)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/facts/confirm"
	value := "新统一单位"
	wantAffected := []string{"form_cover_unit_name", "form_t1_01_unit_name", "report_sign_unit"}
	body := factConfirmBody(t, 1, "op-fact-unit", "unit", value, intPointer(1)) // unit事实传合法下标也被忽略
	response := h.do(http.MethodPost, base, body)
	got := decodeFactResponse(t, response.Code, response.Body.Bytes(), http.StatusOK, 2)
	if got.Fact != "unit" || !reflect.DeepEqual(got.AffectedFieldIDs, wantAffected) {
		t.Fatalf("unit回执不符: %+v", got)
	}
	mapBody := decodeMap(t, response)
	if len(mapBody) != 4 || mapBody["fact"] != "unit" {
		t.Fatalf("回执必须仅taskId/revision/fact/affectedFieldIds: %v", mapBody)
	}
	if strings.Contains(response.Body.String(), value) {
		t.Fatal("紧凑回执不得回显事实原值")
	}
	after := h.getTask(t, created.TaskID)
	if after.CurrentRevision != 2 || after.ResourceVersion != generationRV {
		t.Fatalf("确认后修订或资源版本错误: %+v", after)
	}
	updated, err := decodeStoredContent(after.Content)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Shared["form_cover_unit_name"] != value || updated.Shared["form_t1_01_unit_name"] != value {
		t.Fatal("共享unit字段未全部同步")
	}
	for index := range updated.Objects {
		if updated.Objects[index].Values["report_sign_unit"] != value {
			t.Fatalf("对象%d report_sign_unit未同步", index)
		}
		if !reflect.DeepEqual(updated.Objects[index].Sheets, initial.Objects[index].Sheets) {
			t.Fatalf("对象%d表六/待核分片被修改", index)
		}
		for field, old := range initial.Objects[index].Values {
			if field == "report_sign_unit" {
				continue
			}
			if updated.Objects[index].Values[field] != old {
				t.Fatalf("unit确认不应改其它对象字段 object%d.%s", index, field)
			}
		}
	}
	for _, reserved := range []string{"_pendingChecks", "_wordDetails", "_current"} {
		if updated.Objects[0].Values[reserved] != initial.Objects[0].Values[reserved] || updated.Objects[1].Values[reserved] != initial.Objects[1].Values[reserved] {
			t.Fatalf("保留状态%s被修改", reserved)
		}
	}
	if updated.Shared["_pendingChecks"] != initial.Shared["_pendingChecks"] || updated.Shared["_chunk_form_t1_11_affiliation_0"] != "旧隶属甲" || updated.Shared["_chunk_form_t1_11_affiliation_1"] != "旧隶属乙" {
		t.Fatal("共享待核/其它字段分片被修改")
	}
	if updated.Selected != initial.Selected || !reflect.DeepEqual(updated.Objects[0].Values["_wordDetails"], initial.Objects[0].Values["_wordDetails"]) {
		t.Fatal("选中对象或wordDetails被修改")
	}
	// 每字段都调用助手本地validate一次，固定资源版本；无模型/预检/导出/审核调用。
	validates := fake.recorded(http.MethodPost, "/v1/fields/validate")
	if len(validates) != len(wantAffected) {
		t.Fatalf("应对组内3字段逐项校验，实际%d", len(validates))
	}
	for index, request := range validates {
		var input assistantValidationRequest
		if err := json.Unmarshal(request.Body, &input); err != nil {
			t.Fatal(err)
		}
		if input.FieldID != wantAffected[index] || input.Value != value || request.Header.Get(assistantResourceVersionHeader) != generationRV || request.Header.Get("Authorization") != "Bearer "+generationToken || len(request.Header.Values("Cookie")) != 0 {
			t.Fatalf("字段校验请求%d不符: %+v %+v", index, input, request.Header)
		}
	}
	if fake.count(http.MethodGet, "/v1/guides") != 1 || len(fake.recorded(http.MethodPost, "/v1/documents/preflight")) != 0 || len(fake.recorded(http.MethodPost, "/v1/documents/export")) != 0 || fake.count(http.MethodPost, "/v1/assist") != 0 {
		t.Fatal("事实确认只应读guides和本地validate，不调用模型/预检/导出")
	}
	// 新修订来源、固定摘要与操作回执；审计/摘要不得含原值。
	task := h.store.tasks[created.TaskID]
	latest := task.revisions[len(task.revisions)-1]
	if latest.Source != sourceFactConfirm || latest.ChangeSummary != factConfirmSummary || strings.Contains(latest.ChangeSummary, value) {
		t.Fatalf("新修订来源或摘要错误: %+v", latest)
	}
	if len(task.revisions) != 2 || len(h.store.requests) != 2 {
		t.Fatal("成功确认应恰新增一个修订和一条操作回执")
	}
	requestRecord := h.store.requests[opKey(unitA, ownerA, "op-fact-unit")]
	if requestRecord.action != actionSave || requestRecord.revision != 2 || requestRecord.taskID != created.TaskID {
		t.Fatalf("事实确认应复用save回执动作: %+v", requestRecord)
	}
	// 同操作号同请求重放：即使任务已前进/当前内容已是确认后值，仍返回原回执且不增版/不增回执。
	replay := h.do(http.MethodPost, base, body)
	replayed := decodeFactResponse(t, replay.Code, replay.Body.Bytes(), http.StatusOK, 2)
	if !reflect.DeepEqual(replayed, got) || h.getTask(t, created.TaskID).CurrentRevision != 2 || len(task.revisions) != 2 || len(h.store.requests) != 2 {
		t.Fatal("事实确认幂等重放失败或产生额外写入")
	}
	// 同号不同已校验值/不同fact/与普通save撞号：operation_conflict，不改数据。
	assertCode(t, h.do(http.MethodPost, base, factConfirmBody(t, 1, "op-fact-unit", "unit", "另一个单位", intPointer(1))), http.StatusConflict, "operation_conflict")
	assertCode(t, h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/save", saveBody(t, "op-fact-unit", 2, string(after.Content), "manual", "撞号保存", generationRV)), http.StatusConflict, "operation_conflict")
	if h.getTask(t, created.TaskID).CurrentRevision != 2 || len(task.revisions) != 2 {
		t.Fatal("operation_conflict不得写入")
	}
	// 新操作号再次确认同值：无变化不增版，回执当前修订且目标字段相同。
	noopResp := h.do(http.MethodPost, base, factConfirmBody(t, 2, "op-fact-unit-noop", "unit", value, nil))
	noop := decodeFactResponse(t, noopResp.Code, noopResp.Body.Bytes(), http.StatusOK, 2)
	if !reflect.DeepEqual(noop.AffectedFieldIDs, wantAffected) || len(task.revisions) != 2 || len(h.store.requests) != 3 || task.current != 2 {
		t.Fatalf("无变化确认不得增版: %+v rev=%d req=%d", noop, len(task.revisions), len(h.store.requests))
	}
	// 过期基准的新操作冲突。
	conflict := h.do(http.MethodPost, base, factConfirmBody(t, 1, "op-fact-unit-stale", "unit", "过期写入", nil))
	assertCode(t, conflict, http.StatusConflict, "revision_conflict")
	if h.getTask(t, created.TaskID).CurrentRevision != 2 || len(task.revisions) != 2 {
		t.Fatal("过期事实确认不得写入")
	}
}

func TestFactConfirmOtherFactsOnlySelectedObjectAndAllGroups(t *testing.T) {
	h, _, created, initial := newFactHarness(t)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/facts/confirm"
	objectValue := "新系统名称"
	objectResp := h.do(http.MethodPost, base, factConfirmBody(t, 1, "op-fact-object", "object", objectValue, nil))
	objectResult := decodeFactResponse(t, objectResp.Code, objectResp.Body.Bytes(), http.StatusOK, 2)
	objectFields := []string{"form_t2_01_system_name", "report_conclusion_name", "report_summary_name", "report_title_name"}
	if !reflect.DeepEqual(objectResult.AffectedFieldIDs, objectFields) {
		t.Fatalf("object组目标不符: %+v", objectResult)
	}
	updated, _ := decodeStoredContent(h.getTask(t, created.TaskID).Content)
	for _, field := range objectFields {
		if updated.Objects[0].Values[field] != objectValue {
			t.Fatalf("选定对象未写%s", field)
		}
	}
	for field, old := range initial.Objects[1].Values {
		if updated.Objects[1].Values[field] != old {
			t.Fatalf("object事实不应影响未选对象字段%s", field)
		}
	}
	for field, old := range initial.Shared {
		if updated.Shared[field] != old {
			t.Fatalf("object事实不应影响shared.%s", field)
		}
	}
	if !reflect.DeepEqual(updated.Objects[0].Sheets, initial.Objects[0].Sheets) {
		t.Fatal("object事实不应改表六")
	}
	for _, field := range []string{"report_sign_unit", "form_t3_03_level", "report_conclusion_level", "form_t3_01_level", "form_t3_02_level", "form_t2_04_business_description", "_pendingChecks", "_wordDetails", "_current"} {
		if updated.Objects[0].Values[field] != initial.Objects[0].Values[field] {
			t.Fatalf("object事实不应改非目标字段%s", field)
		}
	}
	// 显式选定对象1确认level，只改对象1三个level字段，其它fact组/对象0原样。
	levelValue := "第三级"
	levelResp := h.do(http.MethodPost, base, factConfirmBody(t, 2, "op-fact-level-object1", "level", levelValue, intPointer(1)))
	levelResult := decodeFactResponse(t, levelResp.Code, levelResp.Body.Bytes(), http.StatusOK, 3)
	levelFields := []string{"form_t3_03_level", "report_conclusion_level", "report_summary_level"}
	if !reflect.DeepEqual(levelResult.AffectedFieldIDs, levelFields) {
		t.Fatalf("level组目标不符: %+v", levelResult)
	}
	afterLevel, _ := decodeStoredContent(h.getTask(t, created.TaskID).Content)
	for _, field := range levelFields {
		if afterLevel.Objects[1].Values[field] != levelValue {
			t.Fatalf("对象1 level字段%s未同步", field)
		}
		if afterLevel.Objects[0].Values[field] != initial.Objects[0].Values[field] {
			t.Fatalf("对象0 level字段%s不应改变", field)
		}
	}
	for _, field := range []string{"form_t3_01_level", "report_information_level", "report_summary_information", "form_t3_02_level", "report_service_level", "report_summary_service", "report_sign_unit"} {
		if afterLevel.Objects[1].Values[field] != initial.Objects[1].Values[field] {
			t.Fatalf("level确认不应改%s", field)
		}
		if afterLevel.Objects[0].Values[field] != updated.Objects[0].Values[field] {
			t.Fatalf("对象0字段%s不应被level确认改变", field)
		}
	}
	// 其余事实也按同组全同步，默认selected=0，只写对象0。
	for index, tc := range []struct {
		fact, value string
		expected    []string
	}{{"informationLevel", "新信息级别", []string{"form_t3_01_level", "report_information_level", "report_summary_information"}}, {"serviceLevel", "新服务级别", []string{"form_t3_02_level", "report_service_level", "report_summary_service"}}} {
		expectedRevision := int64(4 + index)
		resp := h.do(http.MethodPost, base, factConfirmBody(t, expectedRevision-1, "op-fact-other-"+tc.fact, tc.fact, tc.value, nil))
		result := decodeFactResponse(t, resp.Code, resp.Body.Bytes(), http.StatusOK, expectedRevision)
		if result.Fact != tc.fact || !reflect.DeepEqual(result.AffectedFieldIDs, tc.expected) {
			t.Fatalf("%s回执不符: %+v", tc.fact, result)
		}
		contentNow, _ := decodeStoredContent(h.getTask(t, created.TaskID).Content)
		for _, field := range tc.expected {
			if contentNow.Objects[0].Values[field] != tc.value {
				t.Fatalf("%s未写选定对象%s", tc.fact, field)
			}
			if contentNow.Objects[1].Values[field] != initial.Objects[1].Values[field] {
				t.Fatalf("%s误改对象1.%s", tc.fact, field)
			}
		}
	}
	// 额外验证权威分组实际有五组。
	for _, fact := range []string{"unit", "object", "level", "informationLevel", "serviceLevel"} {
		group, err := factGuideGroup(factConfirmationGuides, fact)
		if err != nil || len(group) == 0 {
			t.Fatalf("事实组%s缺失", fact)
		}
	}
}

func TestFactConfirmRejectsUnknownInvalidAndProviderFailuresWithoutWrites(t *testing.T) {
	h, fake, created, _ := newFactHarness(t)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/facts/confirm"
	task := h.store.tasks[created.TaskID]
	unchanged := func(label string) {
		t.Helper()
		if task.current != 1 || len(task.revisions) != 1 || len(h.store.requests) != 1 {
			t.Fatalf("%s失败却写入或占操作号", label)
		}
	}
	// 请求本身不合法的组合：在读取助手/校验前即400。
	badBodies := []string{
		`{}`, `{"expectedRevision":0,"operationId":"op-a","fact":"unit","value":"x"}`, `{"expectedRevision":"1","operationId":"op-b","fact":"unit","value":"x"}`,
		`{"expectedRevision":1.2,"operationId":"op-c","fact":"unit","value":"x"}`, `{"expectedRevision":1,"operationId":"bad id","fact":"unit","value":"x"}`,
		`{"expectedRevision":1,"operationId":"op-d","fact":"","value":"x"}`, `{"expectedRevision":1,"operationId":"op-e","fact":"bad fact","value":"x"}`,
		`{"expectedRevision":1,"operationId":"op-f","fact":"unit"}`, `{"expectedRevision":1,"operationId":"op-g","fact":"unit","value":1}`,
		`{"expectedRevision":1,"operationId":"op-h","fact":"unit","value":"x","objectIndex":-1}`, `{"expectedRevision":1,"operationId":"op-i","fact":"unit","value":"x","objectIndex":"0"}`,
		`{"expectedRevision":1,"operationId":"op-j","fact":"unit","value":"x","objectIndex":0,"fields":["form_cover_unit_name"]}`,
		`{"expectedRevision":1,"operationId":"op-k","fact":"unit","value":"x","content":{}}`, `{"expectedRevision":1,"operationId":"op-l","fact":"unit","value":"x","extra":true}`,
		`{"expectedRevision":1,"operationId":"op-m","fact":"unit","value":"a\u0000b"}`, strings.Replace(factConfirmBody(t, 1, "op-long", "unit", "x", nil), `"x"`, `"`+strings.Repeat("a", maxValueRunes+1)+`"`, 1),
		`{`, `[]`,
	}
	for _, raw := range badBodies {
		assertCode(t, h.do(http.MethodPost, base, raw), http.StatusBadRequest, "invalid_input")
	}
	assertCode(t, h.do(http.MethodPost, base+"?fact=unit", factConfirmBody(t, 1, "op-query", "unit", "x", nil)), http.StatusBadRequest, "invalid_input")
	if len(fake.recorded(http.MethodGet, "/v1/guides")) != 0 || fake.count(http.MethodPost, "/v1/fields/validate") != 0 {
		t.Fatal("畸形请求不应读取助手")
	}
	// 未知事实：读取固定guides后明确unknown_fact，不调用validate、不写入。
	unknown := h.do(http.MethodPost, base, factConfirmBody(t, 1, "op-unknown-fact", "bogusFact", "x", nil))
	assertCode(t, unknown, http.StatusBadRequest, "unknown_fact")
	if guideCalls := fake.count(http.MethodGet, "/v1/guides"); guideCalls != 1 || fake.count(http.MethodPost, "/v1/fields/validate") != 0 {
		t.Fatalf("未知事实应查guides但不校验字段: guides=%d", guideCalls)
	}
	// 非unit事实对象越界：明确400，不进入字段校验。
	assertCode(t, h.do(http.MethodPost, base, factConfirmBody(t, 1, "op-object-range", "object", "x", intPointer(2))), http.StatusBadRequest, "invalid_input")
	if fake.count(http.MethodPost, "/v1/fields/validate") != 0 {
		t.Fatal("对象越界不应校验或写入")
	}
	unchanged("畸形/未知/越界")
	// 选项非法：助手valid=false，整批400 invalid_fact_value；不静默修正为合法选项。
	startValidations := fake.count(http.MethodPost, "/v1/fields/validate")
	invalidOption := h.do(http.MethodPost, base, factConfirmBody(t, 1, "op-level-invalid", "level", "第九级", nil))
	assertCode(t, invalidOption, http.StatusBadRequest, "invalid_fact_value")
	if strings.Contains(invalidOption.Body.String(), "第九级") {
		t.Fatal("错误响应不得回显非法值")
	}
	if fake.count(http.MethodPost, "/v1/fields/validate") != startValidations+1 {
		t.Fatal("选项非法应在首个失败字段立即停止校验")
	}
	unchanged("非法选项")
	// 前两字段通过、组内第三字段valid=false也必须整批拒绝；不占用operationId。
	fake.mu.Lock()
	fake.invalidValidateFields = map[string]bool{"report_summary_level": true}
	fake.mu.Unlock()
	failLast := h.do(http.MethodPost, base, factConfirmBody(t, 1, "op-level-retry", "level", "第三级", nil))
	assertCode(t, failLast, http.StatusBadRequest, "invalid_fact_value")
	if fake.count(http.MethodPost, "/v1/fields/validate") != startValidations+4 {
		t.Fatal("应逐项校验组内三个字段后才拒绝")
	}
	unchanged("最后字段失败")
	if _, recorded := h.store.requests[opKey(unitA, ownerA, "op-level-retry")]; recorded {
		t.Fatal("校验失败不得消耗操作号")
	}
	fake.mu.Lock()
	fake.invalidValidateFields = nil
	fake.mu.Unlock()
	retry := h.do(http.MethodPost, base, factConfirmBody(t, 1, "op-level-retry", "level", "第三级", nil))
	result := decodeFactResponse(t, retry.Code, retry.Body.Bytes(), http.StatusOK, 2)
	if result.Fact != "level" || len(task.revisions) != 2 {
		t.Fatal("修正后可复用原操作号成功确认")
	}
	// 新任务上测试助手/协议故障不落修订、不占号。
	h2, fake2, created2, _ := newFactHarness(t)
	base2 := "/api/operator/filing-assistant/tasks/" + created2.TaskID + "/facts/confirm"
	for _, tc := range []struct {
		name, code string
		status     int
		raw        string
	}{{"unavailable", "assistant_unavailable", http.StatusServiceUnavailable, ""}, {"timeout", "assistant_timeout", http.StatusGatewayTimeout, ""}, {"upstream failure", "assistant_failed", http.StatusBadGateway, ""}} {
		t.Run(tc.name, func(t *testing.T) {
			fake2.mu.Lock()
			fake2.validateStatus = tc.status
			fake2.rawValidation = nil
			fake2.currentRV = generationRV
			fake2.mu.Unlock()
			resp := h2.do(http.MethodPost, base2, factConfirmBody(t, 1, "op-provider-"+strings.ReplaceAll(tc.name, " ", "-"), "unit", "故障测试单位", nil))
			assertCode(t, resp, tc.status, tc.code)
			if len(h2.store.requests) != 1 || len(h2.store.tasks[created2.TaskID].revisions) != 1 {
				t.Fatal("助手校验故障不得写入或占号")
			}
		})
	}
	fake2.mu.Lock()
	fake2.validateStatus = 0
	fake2.rawValidation = []byte(`{"fieldId":"wrong-field","valid":true,"errors":[],"warnings":[]}`)
	fake2.mu.Unlock()
	assertCode(t, h2.do(http.MethodPost, base2, factConfirmBody(t, 1, "op-bad-protocol", "unit", "协议测试", nil)), http.StatusBadGateway, "assistant_failed")
	fake2.mu.Lock()
	fake2.rawValidation = nil
	fake2.currentRV = generationRVOld
	fake2.mu.Unlock()
	assertCode(t, h2.do(http.MethodPost, base2, factConfirmBody(t, 1, "op-wrong-rv", "unit", "资源版本测试", nil)), http.StatusConflict, "resource_version_mismatch")
	fake2.mu.Lock()
	fake2.currentRV = generationRV
	fake2.mu.Unlock()
	h2.service.assistant = nil
	assertCode(t, h2.do(http.MethodPost, base2, factConfirmBody(t, 1, "op-no-assistant", "unit", "未配置测试", nil)), http.StatusServiceUnavailable, "assistant_unavailable")
	if len(h2.store.requests) != 1 || len(h2.store.tasks[created2.TaskID].revisions) != 1 {
		t.Fatal("协议/版本/未配置失败不得写入")
	}
}

func TestFactConfirmOwnershipQuotaAndNoAssistant(t *testing.T) {
	h, fake, created, initial := newFactHarness(t)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/facts/confirm"
	validBody := factConfirmBody(t, 1, "op-fact-owned", "unit", " 保留空格值 ", nil)
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		denied := h.do(http.MethodPost, base, validBody)
		assertCode(t, denied, http.StatusNotFound, "not_found")
		if strings.Contains(denied.Body.String(), "保留空格值") {
			t.Fatal("越权错误不得回显值")
		}
	}
	if len(fake.requests) != 0 || len(h.store.requests) != 1 {
		t.Fatal("跨归属请求不得调用助手或占号")
	}
	h.setAnonymous()
	assertCode(t, h.do(http.MethodPost, base, validBody), http.StatusUnauthorized, "authentication_required")
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/not-a-uuid/facts/confirm", validBody), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+testUUID()+"/facts/confirm", validBody), http.StatusNotFound, "not_found")
	// 成功值原样保留前后空格，不裁剪不转换；unit传任意合法非负下标也被忽略。
	response := h.do(http.MethodPost, base, factConfirmBody(t, 1, "op-fact-preserve", "unit", " 保留空格值 ", intPointer(99)))
	decodeFactResponse(t, response.Code, response.Body.Bytes(), http.StatusOK, 2)
	contentNow, _ := decodeStoredContent(h.getTask(t, created.TaskID).Content)
	if contentNow.Shared["form_cover_unit_name"] != " 保留空格值 " || contentNow.Objects[1].Values["report_sign_unit"] != " 保留空格值 " {
		t.Fatal("事实值必须原样写入，不静默裁剪")
	}
	if !reflect.DeepEqual(initial.Objects[0].Sheets, contentNow.Objects[0].Sheets) {
		t.Fatal("值确认不得改表六")
	}
	// 配额：在当前内容基础上无变化确认即使达到300修订上限仍允许；需第301版的新值拒绝409 quota_exceeded。
	h2, _, created2, _ := newFactHarness(t)
	base2 := "/api/operator/filing-assistant/tasks/" + created2.TaskID + "/facts/confirm"
	if resp := h2.do(http.MethodPost, base2, factConfirmBody(t, 1, "op-quota-first", "unit", "配额单位", nil)); resp.Code != http.StatusOK {
		t.Fatal(resp.Code, resp.Body.String())
	}
	task := h2.store.tasks[created2.TaskID]
	// 内存夹具填充到300修订，摘要沿用当前明文；仅模拟达到上限。
	for len(task.revisions) < maxRevisionsPerTask {
		idx := len(task.revisions) + 1
		parent := task.current
		copyRev := task.revisions[len(task.revisions)-1]
		copyRev.Revision = int64(idx)
		copyRev.ParentRevision = &parent
		copyRev.Source = "manual"
		copyRev.ChangeSummary = "配额夹具"
		task.revisions = append(task.revisions, copyRev)
		task.digests = append(task.digests, task.digests[len(task.digests)-1])
		task.current = int64(idx)
	}
	noChange := h2.do(http.MethodPost, base2, factConfirmBody(t, maxRevisionsPerTask, "op-quota-nochange", "unit", "配额单位", nil))
	decodeFactResponse(t, noChange.Code, noChange.Body.Bytes(), http.StatusOK, maxRevisionsPerTask)
	if task.current != maxRevisionsPerTask || len(task.revisions) != maxRevisionsPerTask {
		t.Fatal("满额无变化确认不得增版或被误拒")
	}
	over := h2.do(http.MethodPost, base2, factConfirmBody(t, maxRevisionsPerTask, "op-quota-overflow", "unit", "另一个配额单位", nil))
	assertQuotaResponse(t, over, quotaDimensionRevisions, maxRevisionsPerTask)
	if task.current != maxRevisionsPerTask || len(task.revisions) != maxRevisionsPerTask {
		t.Fatal("满额需增版确认不得写入")
	}
	if _, found := h2.store.requests[opKey(unitA, ownerA, "op-quota-overflow")]; found {
		t.Fatal("配额拒绝不得占操作号")
	}
}
