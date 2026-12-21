package filingassistant

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const guidanceTestSignature = "eea56fad72d57f05" // 由实际 web guidanceState.ts 算法对同一公开guides独立计算。

func guidanceTestGuides() []assistantGuide {
	return []assistantGuide{
		{FieldID: "form_cover_unit_name", DocType: "filing_form", Section: "封面", ValidatorRule: guideRule{Type: "text"}, HowToFill: "填写单位全称。", Fact: "unit"},
		{FieldID: "form_t1_01_unit_name", DocType: "filing_form", Section: "封面", ValidatorRule: guideRule{Type: "text"}, HowToFill: "填写承担备案责任的单位全称。", Fact: "unit"},
		{FieldID: "form_t2_01_system_name", DocType: "filing_form", Section: "定级对象", ValidatorRule: guideRule{Type: "text"}, HowToFill: "填写系统正式全称。", Fact: "object"},
		{FieldID: "form_t2_04_business_description", DocType: "filing_form", Section: "业务介绍", ValidatorRule: guideRule{Type: "text", MinLength: 10}, HowToFill: "用自己的话描述业务。", ContextFields: []string{"form_t2_01_system_name"}},
		{FieldID: "form_t6_01_name", DocType: "filing_form", Section: "承载数据", ValidatorRule: guideRule{Type: "text"}, HowToFill: "按数据目录填写名称。"},
		{FieldID: "form_t3_03_level", DocType: "filing_report", Section: "定级结论", ValidatorRule: guideRule{Options: []string{"第二级", "第三级"}, Codes: []string{"第二级代码", "第三级代码"}, Type: "select"}, HowToFill: "选择适用等级。", ShowWhen: &guideCondition{FieldID: "form_t2_03_type", Option: "信息系统", Required: true, Alternatives: []string{"基础网络"}, Fallback: []string{"其他"}}, Fact: "level"},
		{FieldID: "form_t2_index", DocType: "filing_form", Section: "定级对象", ValidatorRule: guideRule{Type: "text"}, HowToFill: "系统自动编号。"},
	}
}

func guidanceStateRaw(t *testing.T, taskID string, objectIndex, sheetIndex int, mutate func(map[string]any)) string {
	t.Helper()
	state := map[string]any{
		"version": 1, "taskId": taskID, "objectIndex": objectIndex, "sheetIndex": sheetIndex, "guideSignature": guidanceTestSignature,
		"answers":  map[string]any{"form_t2_01_system_name": "草稿系统别名", "form_t2_04_business_description": "未确认草稿：用于访谈的业务描述"},
		"sources":  map[string]any{"form_t2_01_system_name": "访谈来源甲", "form_t2_04_business_description": "访谈来源乙"},
		"basis":    map[string]any{"form_t2_01_system_name": "用户原话甲", "form_t2_04_business_description": "用户原话乙"},
		"adopted":  map[string]any{"form_t6_01_name": "当前第二张数据正式名"},
		"deferred": map[string]any{"form_t3_03_level": map[string]any{"reason": "later", "basis": "待核实等级"}},
		"step":     2,
	}
	if objectIndex == 1 {
		state["answers"] = map[string]any{"form_t2_04_business_description": "对象一未确认草稿"}
		state["sources"] = map[string]any{"form_t2_04_business_description": "对象一来源"}
		state["basis"] = map[string]any{"form_t2_04_business_description": "对象一原话"}
		state["adopted"] = map[string]any{}
		state["deferred"] = map[string]any{"form_t2_01_system_name": map[string]any{"reason": "unclear", "basis": "对象一待澄清"}}
		state["step"] = 1
	}
	if mutate != nil {
		mutate(state)
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func guidanceFixtureContent(t *testing.T, taskID string) Content {
	t.Helper()
	return Content{SchemaVersion: 1, Selected: 0,
		Shared: map[string]string{
			"form_cover_unit_name": "正式共享单位", "_chunk_form_t1_01_unit_name_0": "正式", "_chunk_form_t1_01_unit_name_1": "单位名称",
			"form_t1_11_affiliation": "不在guides的值", "form_t3_03_level": "共享非白名单值", "_pendingChecks": "{}",
		},
		Objects: []ContentObject{
			{Values: map[string]string{
				"form_t2_01_system_name": "正式系统名称", "form_t2_04_business_description": "正式业务描述内容用于测试", "form_t3_03_level": "第二级",
				"form_t2_index": "自动编号99", "report_sign_unit": "不在guides的落款", "_guidanceState": guidanceStateRaw(t, taskID, 0, 1, nil),
				"_correctionState": `{"version":1,"scratch":"未确认补正"}`, "_pendingChecks": `{"form_t2_01_system_name":{"message":"待核"}}`, "_wordDetails": `{"form_record_number":"记录"}`, "_current": "1",
			}, Sheets: []map[string]string{
				{"form_t6_01_name": "第一张不应发送", "_pendingChecks": `{"form_t6_01_name":{"message":"第一张待核"}}`},
				{"form_t6_01_name": "当前第二张数据正式名", "_pendingChecks": `{"form_t6_01_name":{"message":"第二张待核"}}`},
			}},
			{Values: map[string]string{
				"form_t2_01_system_name": "对象一正式系统名", "form_t2_04_business_description": "对象一正式业务描述", "form_t3_03_level": "第三级", "form_t2_index": "自动编号对象一",
				"_guidanceState": guidanceStateRaw(t, taskID, 1, 0, nil), "_pendingChecks": "{}", "_wordDetails": "{}", "_current": "0",
			}, Sheets: []map[string]string{{"form_t6_01_name": "对象一当前数据", "_pendingChecks": "{}"}}},
		},
	}
}

func prepareGuidanceHarness(t *testing.T, mutate func(map[string]any)) (*testHarness, *fakeAssistant, Receipt) {
	t.Helper()
	h := newTestHarness(t)
	fake := newFakeAssistant(t)
	fake.guides = guidanceTestGuides()
	h.service.assistant = fake.client()
	// 先创建得到平台生成的任务ID，再写入绑定该ID的加密兼容规范化快照（仅测试夹具直接落内存）。
	created := h.create(t, "op-guidance-create", "访谈计划", generationContent, generationRV)
	content := guidanceFixtureContent(t, created.TaskID)
	if mutate != nil {
		content.Objects[0].Values["_guidanceState"] = guidanceStateRaw(t, created.TaskID, 0, 1, mutate)
	}
	raw, digest, err := normalizeUpdatedContent(content)
	if err != nil {
		t.Fatal(err)
	}
	task := h.store.tasks[created.TaskID]
	task.revisions[0].Content = cloneRaw(raw)
	task.revisions[0].ContentDigest = digestHex(digest[:])
	task.digests[0] = digest
	return h, fake, created
}

func guidanceQuestionFixture(field, state, reason string, stage, priority int, answered, deferred bool) guidanceQuestion {
	q := guidanceQuestion{QuestionID: "q-" + field, FieldID: field, Stage: stage, StageLabel: []string{"业务介绍", "服务与访问", "云和移动", "承载数据", "影响分析"}[stage], Section: "测试栏目", Prompt: "请回答测试问题", Reason: reason, ReasonMessage: "测试原因", Priority: priority, State: state, Answered: answered, Deferred: deferred}
	if field == "form_t3_03_level" {
		q.FactKey = "level"
		q.Options = []string{"第二级", "第三级"}
		q.Codes = []string{"第二级代码", "第三级代码"}
	}
	if field == "form_t2_01_system_name" {
		q.FactKey = "object"
		q.Required = true
	}
	return q
}

func validGuidancePlan(objectIndex int) guidanceTurnResponse {
	index := objectIndex
	return guidanceTurnResponse{ContractVersion: guidanceTurnContract, GuideVersion: "2026.2", GuidanceVersion: "2026.2-guidance", ResourceVersion: generationRV, ObjectIndex: &index,
		Questions: []guidanceQuestion{guidanceQuestionFixture("form_t3_03_level", "pending", "optional_missing", 2, 3, false, false)},
		Answered:  []guidanceQuestion{guidanceQuestionFixture("form_t2_01_system_name", "answered", "answered", 0, 0, true, false)},
		Deferred:  []guidanceQuestion{guidanceQuestionFixture("form_t6_01_name", "deferred", "deferred", 3, 0, false, true)},
		Counts:    guidanceCounts{Applicable: 3, Pending: 1, Answered: 1, Deferred: 1, Urgent: 0, Required: 0, Optional: 1}}
}

func guidancePath(taskID string) string {
	return "/api/operator/filing-assistant/tasks/" + taskID + "/guidance/turn"
}

func lastGuidanceRequest(t *testing.T, fake *fakeAssistant) (map[string]any, guidanceTurnRequest) {
	t.Helper()
	records := fake.recorded(http.MethodPost, "/v1/guidance/turn")
	if len(records) == 0 {
		t.Fatal("缺少guidance/turn请求")
	}
	last := records[len(records)-1]
	if last.Header.Get("Authorization") != "Bearer "+generationToken || len(last.Header.Values("Cookie")) != 0 {
		t.Fatal("引导请求认证头/Cookie不符")
	}
	var raw map[string]any
	if err := json.Unmarshal(last.Body, &raw); err != nil {
		t.Fatal(err)
	}
	var request guidanceTurnRequest
	if err := json.Unmarshal(last.Body, &request); err != nil {
		t.Fatal(err)
	}
	return raw, request
}

func TestGuidanceSignatureMatchesFrontendAlgorithm(t *testing.T) {
	signature, err := guidanceGuideSignature(guidanceTestGuides())
	if err != nil || signature != guidanceTestSignature {
		t.Fatalf("签名须与前端FNV-1a UTF-16/JSON形状一致: got %q err %v want %q", signature, err, guidanceTestSignature)
	}
}

func TestGuidanceTurnExtractsOfficialValuesAndValidatedDraftWithoutWrites(t *testing.T) {
	h, fake, created := prepareGuidanceHarness(t, nil)
	fake.guidanceResponse = ptrGuidanceResponse(validGuidancePlan(0))
	task := h.store.tasks[created.TaskID]
	updatedBefore := task.updatedAt
	before := h.getTask(t, created.TaskID)
	response := h.do(http.MethodPost, guidancePath(created.TaskID), `{"expectedRevision":1}`)
	if response.Code != http.StatusOK {
		t.Fatalf("引导计划HTTP %d: %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("只读计划应禁缓存/嗅探")
	}
	rawResponse := decodeMap(t, response)
	if len(rawResponse) != 11 {
		t.Fatalf("平台响应应精确11个顶层字段: %v", rawResponse)
	}
	for _, forbidden := range []string{"state", "guidanceState", "answers", "deferredAnswers", "promptVersion"} {
		if _, exists := rawResponse[forbidden]; exists {
			t.Fatalf("平台响应不得包含%s", forbidden)
		}
	}
	var got guidanceTurnView
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	plan := validGuidancePlan(0)
	wantView := guidanceTurnView{TaskID: created.TaskID, Revision: 1, ObjectIndex: 0, ContractVersion: plan.ContractVersion, GuideVersion: plan.GuideVersion, GuidanceVersion: plan.GuidanceVersion, ResourceVersion: generationRV, Questions: plan.Questions, Answered: plan.Answered, Deferred: plan.Deferred, Counts: plan.Counts}
	if !reflect.DeepEqual(got, wantView) {
		t.Fatalf("响应筛选/包装不符: got %+v want %+v", got, wantView)
	}
	if fake.count(http.MethodGet, "/v1/guides") != 1 || fake.count(http.MethodPost, "/v1/guidance/turn") != 1 {
		t.Fatal("应各调用一次guides和guidance/turn")
	}
	rawRequest, request := lastGuidanceRequest(t, fake)
	if len(rawRequest) != 5 {
		t.Fatalf("有草稿时请求应含values/answers/answered/deferred/objectIndex: %v", rawRequest)
	}
	for _, forbidden := range []string{"sources", "basis", "adopted", "step", "guides", "rules", "prompt"} {
		if _, exists := rawRequest[forbidden]; exists {
			t.Fatalf("平台请求不得携带%s", forbidden)
		}
	}
	wantValues := map[string]string{"form_cover_unit_name": "正式共享单位", "form_t1_01_unit_name": "正式单位名称", "form_t2_01_system_name": "正式系统名称", "form_t2_04_business_description": "正式业务描述内容用于测试", "form_t3_03_level": "第二级", "form_t6_01_name": "当前第二张数据正式名"}
	if !reflect.DeepEqual(request.Values, wantValues) {
		t.Fatalf("values必须仅白名单的共享+对象+当前表六正式值且不合入草稿: got %#v want %#v", request.Values, wantValues)
	}
	wantAnswers := map[string]string{"form_t2_01_system_name": "草稿系统别名", "form_t2_04_business_description": "未确认草稿：用于访谈的业务描述"}
	if !reflect.DeepEqual(request.Answers, wantAnswers) || !reflect.DeepEqual(request.Answered, []string{"form_t2_01_system_name", "form_t2_04_business_description"}) || !reflect.DeepEqual(request.Deferred, []string{"form_t3_03_level"}) {
		t.Fatalf("访谈草稿提取/answered派生/deferred不符: %+v", request)
	}
	if request.ObjectIndex == nil || *request.ObjectIndex != 0 {
		t.Fatal("默认应发送content.selected对象下标")
	}
	for _, id := range []string{"_guidanceState", "_correctionState", "_pendingChecks", "_wordDetails", "_current", "report_sign_unit", "form_t1_11_affiliation", "form_t2_index"} {
		if _, exists := request.Values[id]; exists {
			t.Fatalf("正式values误含非白名单/保留/自动字段%s", id)
		}
		if _, exists := request.Answers[id]; exists {
			t.Fatalf("草稿answers误含%s", id)
		}
	}
	if _, exists := request.Values["form_t2_04_business_description"]; !exists || request.Values["form_t2_04_business_description"] == request.Answers["form_t2_04_business_description"] {
		t.Fatal("正式业务描述不得被未确认answer覆盖")
	}
	after := h.getTask(t, created.TaskID)
	if after.CurrentRevision != 1 || after.ResourceVersion != generationRV || !reflect.DeepEqual(after.Content, before.Content) || after.ContentDigest != before.ContentDigest || !task.updatedAt.Equal(updatedBefore) || len(task.revisions) != 1 || len(h.store.requests) != 1 {
		t.Fatal("引导计划必须纯只读，不改任务/修订/摘要/回执")
	}
	// 显式对象1：读取对象1自己的草稿/当前表六，不串用对象0。
	fake.mu.Lock()
	fake.guidanceResponse = ptrGuidanceResponse(validGuidancePlan(1))
	fake.mu.Unlock()
	second := h.do(http.MethodPost, guidancePath(created.TaskID), `{"expectedRevision":1,"objectIndex":1}`)
	if second.Code != http.StatusOK {
		t.Fatalf("显式对象引导失败: %d %s", second.Code, second.Body.String())
	}
	var secondView guidanceTurnView
	_ = json.Unmarshal(second.Body.Bytes(), &secondView)
	if secondView.ObjectIndex != 1 || secondView.Revision != 1 || secondView.TaskID != created.TaskID {
		t.Fatalf("显式对象身份错误: %+v", secondView)
	}
	_, secondRequest := lastGuidanceRequest(t, fake)
	if secondRequest.ObjectIndex == nil || *secondRequest.ObjectIndex != 1 {
		t.Fatal("显式objectIndex未传给助手")
	}
	wantObjectOne := map[string]string{"form_cover_unit_name": "正式共享单位", "form_t1_01_unit_name": "正式单位名称", "form_t2_01_system_name": "对象一正式系统名", "form_t2_04_business_description": "对象一正式业务描述", "form_t3_03_level": "第三级", "form_t6_01_name": "对象一当前数据"}
	if !reflect.DeepEqual(secondRequest.Values, wantObjectOne) {
		t.Fatalf("显式对象正式values不符: %#v", secondRequest.Values)
	}
	if !reflect.DeepEqual(secondRequest.Answers, map[string]string{"form_t2_04_business_description": "对象一未确认草稿"}) || !reflect.DeepEqual(secondRequest.Answered, []string{"form_t2_04_business_description"}) || !reflect.DeepEqual(secondRequest.Deferred, []string{"form_t2_01_system_name"}) {
		t.Fatalf("显式对象草稿提取错误: %+v", secondRequest)
	}
	if len(task.revisions) != 1 || len(h.store.requests) != 1 {
		t.Fatal("显式对象只读也不得写入")
	}
}

func ptrGuidanceResponse(value guidanceTurnResponse) *guidanceTurnResponse { return &value }

func TestGuidanceTurnIgnoresCorruptOrMismatchedDraftButKeepsOfficialValues(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		mutate func(map[string]any)
	}{
		{"missing", "__missing__", nil}, {"malformed JSON", `{"version":1,"answers":`, nil}, {"not object", `[1,2,3]`, nil},
		{"unknown version", "", func(s map[string]any) { s["version"] = 2 }}, {"other task", "", func(s map[string]any) { s["taskId"] = "另一个任务" }},
		{"other object", "", func(s map[string]any) { s["objectIndex"] = 1 }}, {"other sheet", "", func(s map[string]any) { s["sheetIndex"] = 0 }},
		{"changed guides", "", func(s map[string]any) { s["guideSignature"] = "0000000000000000" }}, {"bad step", "", func(s map[string]any) { s["step"] = 6 }},
		{"noninteger step", "", func(s map[string]any) { s["step"] = 1.5 }}, {"missing answers", "", func(s map[string]any) { delete(s, "answers") }},
		{"unknown answer field", "", func(s map[string]any) {
			s["answers"].(map[string]any)["unknown_field"] = "x"
			s["sources"].(map[string]any)["unknown_field"] = "来源"
			s["basis"].(map[string]any)["unknown_field"] = "原话"
		}},
		{"empty draft answer", "", func(s map[string]any) { s["answers"].(map[string]any)["form_t2_01_system_name"] = "   " }},
		{"answer wrong type", "", func(s map[string]any) { s["answers"].(map[string]any)["form_t2_01_system_name"] = 42 }},
		{"orphan source", "", func(s map[string]any) { s["sources"].(map[string]any)["form_t6_01_name"] = "来源" }},
		{"adopted overlaps answer", "", func(s map[string]any) { s["adopted"].(map[string]any)["form_t2_01_system_name"] = "正式值" }},
		{"deferred overlaps answer", "", func(s map[string]any) {
			s["deferred"].(map[string]any)["form_t2_01_system_name"] = map[string]any{"reason": "later", "basis": "暂缓"}
		}},
		{"deferred bad reason", "", func(s map[string]any) {
			s["deferred"].(map[string]any)["form_t3_03_level"] = map[string]any{"reason": "later", "basis": 7}
		}},
		{"string version", "", func(s map[string]any) { s["version"] = "1" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, fake, created := prepareGuidanceHarness(t, tc.mutate)
			if tc.raw != "" {
				content := guidanceFixtureContent(t, created.TaskID)
				if tc.raw == "__missing__" {
					delete(content.Objects[0].Values, "_guidanceState")
				} else {
					content.Objects[0].Values["_guidanceState"] = tc.raw
				}
				raw, digest, err := normalizeUpdatedContent(content)
				if err != nil {
					t.Fatal(err)
				}
				task := h.store.tasks[created.TaskID]
				task.revisions[0].Content = cloneRaw(raw)
				task.digests[0] = digest
				task.revisions[0].ContentDigest = digestHex(digest[:])
			}
			fake.guidanceResponse = ptrGuidanceResponse(validGuidancePlan(0))
			resp := h.do(http.MethodPost, guidancePath(created.TaskID), `{"expectedRevision":1}`)
			if resp.Code != http.StatusOK {
				t.Fatalf("损坏/不匹配草稿应安全忽略而非报错: %d %s", resp.Code, resp.Body.String())
			}
			rawRequest, request := lastGuidanceRequest(t, fake)
			if len(request.Answers) != 0 || len(request.Answered) != 0 || len(request.Deferred) != 0 || len(rawRequest) != 2 {
				t.Fatalf("无效草稿必须按空，不发送answers/answered/deferred: %v", rawRequest)
			}
			if request.Values["form_t2_01_system_name"] != "正式系统名称" || request.Values["form_t2_04_business_description"] != "正式业务描述内容用于测试" || request.Values["form_t6_01_name"] != "当前第二张数据正式名" {
				t.Fatalf("忽略草稿不得影响正式values: %+v", request.Values)
			}
			if len(h.store.requests) != 1 || len(h.store.tasks[created.TaskID].revisions) != 1 {
				t.Fatal("只读计划异常草稿也不得写入")
			}
		})
	}
}

func guidanceRawMutated(t *testing.T, mutate func(map[string]any)) []byte {
	t.Helper()
	response := validGuidancePlan(0)
	raw, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	mutate(value)
	mutated, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return mutated
}

func TestGuidanceTurnRejectsInvalidInputStaleOwnershipAndInvalidAssistantPlanWithoutWrites(t *testing.T) {
	h, fake, created := prepareGuidanceHarness(t, nil)
	base := guidancePath(created.TaskID)
	task := h.store.tasks[created.TaskID]
	// 输入严格白名单、类型、对象范围与查询检查；不触及助手。
	badBodies := []string{`{}`, `[]`, `{`, `{"expectedRevision":0}`, `{"expectedRevision":"1"}`, `{"expectedRevision":1.2}`, `{"expectedRevision":1,"objectIndex":-1}`, `{"expectedRevision":1,"objectIndex":"0"}`, `{"expectedRevision":1,"objectIndex":1.5}`, `{"expectedRevision":1,"objectIndex":2}`, `{"expectedRevision":1,"operationId":"op"}`, `{"expectedRevision":1,"values":{"form_t2_01_system_name":"客户端欺骗值"}}`, `{"expectedRevision":1,"answers":{"form_t2_01_system_name":"客户端草稿"}}`, `{"expectedRevision":1,"deferred":["form_t3_03_level"]}`, `{"expectedRevision":1,"objectIndex":0,"extra":true}`}
	for _, raw := range badBodies {
		assertCode(t, h.do(http.MethodPost, base, raw), http.StatusBadRequest, "invalid_input")
	}
	assertCode(t, h.do(http.MethodPost, base+"?values=evil", `{"expectedRevision":1}`), http.StatusBadRequest, "invalid_input")
	if len(fake.recorded(http.MethodGet, "/v1/guides")) != 0 || len(fake.recorded(http.MethodPost, "/v1/guidance/turn")) != 0 {
		t.Fatal("非法输入不得调用助手")
	}
	// 过期修订在调用助手前拒绝；返回当前修订/updatedAt。
	stale := h.do(http.MethodPost, base, `{"expectedRevision":9}`)
	assertCode(t, stale, http.StatusConflict, "revision_conflict")
	staleMap := decodeMap(t, stale)
	if staleMap["currentRevision"].(float64) != 1 || staleMap["updatedAt"] == nil {
		t.Fatalf("revision_conflict缺少当前快照: %v", staleMap)
	}
	if len(fake.recorded(http.MethodGet, "/v1/guides")) != 0 {
		t.Fatal("过期修订不应读取助手")
	}
	// 跨归属/匿名/不存在不调用助手，也不泄露草稿。
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		denied := h.do(http.MethodPost, base, `{"expectedRevision":1}`)
		assertCode(t, denied, http.StatusNotFound, "not_found")
		if strings.Contains(denied.Body.String(), "正式系统名称") || strings.Contains(denied.Body.String(), "草稿系统别名") {
			t.Fatal("越权错误不得回显任务数据")
		}
	}
	h.setAnonymous()
	assertCode(t, h.do(http.MethodPost, base, `{"expectedRevision":1}`), http.StatusUnauthorized, "authentication_required")
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/bad-id/guidance/turn", `{"expectedRevision":1}`), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodPost, guidancePath(testUUID()), `{"expectedRevision":1}`), http.StatusNotFound, "not_found")
	if len(fake.requests) != 0 {
		t.Fatal("归属/匿名/不存在不得调用助手")
	}
	h.service.assistant = nil
	assertCode(t, h.do(http.MethodPost, base, `{"expectedRevision":1}`), http.StatusServiceUnavailable, "assistant_unavailable")
	h.service.assistant = fake.client()
	// 助手提供方状态与旧资源版本mismatch映射。
	for _, tc := range []struct {
		name, code         string
		upstream, expected int
	}{{"unavailable", "assistant_unavailable", http.StatusServiceUnavailable, http.StatusServiceUnavailable}, {"timeout", "assistant_timeout", http.StatusGatewayTimeout, http.StatusGatewayTimeout}, {"upstream", "assistant_failed", http.StatusInternalServerError, http.StatusBadGateway}, {"rate limited", "assistant_failed", http.StatusTooManyRequests, http.StatusBadGateway}} {
		t.Run(tc.name, func(t *testing.T) {
			fake.mu.Lock()
			fake.guidanceStatus = tc.upstream
			fake.guidanceProblemCode = "upstream_error"
			fake.rawGuidance = nil
			fake.mu.Unlock()
			assertCode(t, h.do(http.MethodPost, base, `{"expectedRevision":1}`), tc.expected, tc.code)
		})
	}
	fake.mu.Lock()
	fake.guidanceStatus = http.StatusConflict
	fake.guidanceProblemCode = "resource_version_mismatch"
	fake.mu.Unlock()
	assertCode(t, h.do(http.MethodPost, base, `{"expectedRevision":1}`), http.StatusConflict, "resource_version_mismatch")
	// 200但契约无效/字段越界/计数不一致/资源版本不符等一律502 assistant_failed，不能透传错误计划。
	invalidPlans := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"contract wrong", func(m map[string]any) { m["contractVersion"] = "guidance-turn.v2" }}, {"guide version empty", func(m map[string]any) { m["guideVersion"] = "" }}, {"guidance version missing", func(m map[string]any) { delete(m, "guidanceVersion") }}, {"resource version wrong", func(m map[string]any) { m["resourceVersion"] = generationRVOld }}, {"object index wrong", func(m map[string]any) { m["objectIndex"] = 1 }}, {"object index missing", func(m map[string]any) { delete(m, "objectIndex") }}, {"questions missing", func(m map[string]any) { delete(m, "questions") }}, {"extra top field", func(m map[string]any) { m["guidanceState"] = map[string]any{} }}, {"counts mismatch", func(m map[string]any) { m["counts"].(map[string]any)["applicable"] = 9 }}, {"priority sum mismatch", func(m map[string]any) { m["counts"].(map[string]any)["optional"] = 2 }}, {"unknown question field", func(m map[string]any) { m["questions"].([]any)[0].(map[string]any)["values"] = "leak" }}, {"stage out of range", func(m map[string]any) { m["questions"].([]any)[0].(map[string]any)["stage"] = 5 }}, {"wrong pending state", func(m map[string]any) { m["questions"].([]any)[0].(map[string]any)["state"] = "answered" }}, {"wrong pending priority", func(m map[string]any) { m["questions"].([]any)[0].(map[string]any)["priority"] = 1 }}, {"unknown field id", func(m map[string]any) {
			m["questions"].([]any)[0].(map[string]any)["fieldId"] = "unknown_guide_field"
			m["questions"].([]any)[0].(map[string]any)["questionId"] = "q-unknown"
		}}, {"duplicate field across lists", func(m map[string]any) {
			m["deferred"].([]any)[0].(map[string]any)["fieldId"] = "form_t2_01_system_name"
			m["deferred"].([]any)[0].(map[string]any)["questionId"] = "q-dup"
		}}, {"answered flags wrong", func(m map[string]any) { m["answered"].([]any)[0].(map[string]any)["answered"] = false }}, {"deferred reason wrong", func(m map[string]any) { m["deferred"].([]any)[0].(map[string]any)["reason"] = "later" }}, {"reason message empty", func(m map[string]any) { m["answered"].([]any)[0].(map[string]any)["reasonMessage"] = "" }}, {"stage label empty", func(m map[string]any) { m["answered"].([]any)[0].(map[string]any)["stageLabel"] = "" }}, {"option wrong type", func(m map[string]any) { m["questions"].([]any)[0].(map[string]any)["options"] = "第二级" }}, {"negative count", func(m map[string]any) { m["counts"].(map[string]any)["urgent"] = -1 }},
		{"unsorted pending priorities", func(m map[string]any) {
			questions := m["questions"].([]any)
			first := questions[0].(map[string]any)
			second := map[string]any{"questionId": "q-second", "fieldId": "form_cover_unit_name", "stage": 0, "stageLabel": "业务介绍", "section": "封面", "prompt": "第二问", "reason": "required_missing", "reasonMessage": "缺少必填", "priority": 2, "required": true, "state": "pending", "answered": false, "deferred": false}
			_ = first
			m["questions"] = append(questions, second)
			counts := m["counts"].(map[string]any)
			counts["applicable"] = 4
			counts["pending"] = 2
			counts["required"] = 1
			counts["optional"] = 1
		}},
	}
	for _, tc := range invalidPlans {
		if tc.name == "" {
			continue
		}
		t.Run("invalid-"+tc.name, func(t *testing.T) {
			fake.mu.Lock()
			fake.guidanceStatus = 0
			fake.rawGuidance = guidanceRawMutated(t, tc.mutate)
			fake.mu.Unlock()
			resp := h.do(http.MethodPost, base, `{"expectedRevision":1}`)
			assertCode(t, resp, http.StatusBadGateway, "assistant_failed")
			if strings.Contains(resp.Body.String(), "leak") || strings.Contains(resp.Body.String(), "leaked") {
				t.Fatal("协议错误不得透传助手字段")
			}
		})
	}
	for _, raw := range [][]byte{[]byte(`{`), []byte(`null`), []byte(`[]`), []byte(`{"contractVersion":"guidance-turn.v1","questions":[],"answered":[],"deferred":[],"counts":{}}`)} {
		fake.mu.Lock()
		fake.guidanceStatus = 0
		fake.rawGuidance = raw
		fake.mu.Unlock()
		assertCode(t, h.do(http.MethodPost, base, `{"expectedRevision":1}`), http.StatusBadGateway, "assistant_failed")
	}
	if task.current != 1 || len(task.revisions) != 1 || len(h.store.requests) != 1 || len(task.digests) != 1 {
		t.Fatal("引导输入/助手失败均不得写任务/修订/回执/摘要")
	}
}

func TestGuidanceTurnEmptyPlanIsValidAndNotPersisted(t *testing.T) {
	h, fake, created := prepareGuidanceHarness(t, nil)
	index := 0
	fake.guidanceResponse = &guidanceTurnResponse{ContractVersion: guidanceTurnContract, GuideVersion: "2026.2", GuidanceVersion: "2026.2-guidance", ResourceVersion: generationRV, ObjectIndex: &index, Questions: []guidanceQuestion{}, Answered: []guidanceQuestion{}, Deferred: []guidanceQuestion{}, Counts: guidanceCounts{}}
	resp := h.do(http.MethodPost, guidancePath(created.TaskID), `{"expectedRevision":1}`)
	if resp.Code != http.StatusOK {
		t.Fatalf("空计划应合法: %d %s", resp.Code, resp.Body.String())
	}
	var view guidanceTurnView
	if err := json.Unmarshal(resp.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Questions == nil || view.Answered == nil || view.Deferred == nil || len(view.Questions)+len(view.Answered)+len(view.Deferred) != 0 || view.Counts.Applicable != 0 || view.Counts.Pending != 0 || view.Counts.Answered != 0 || view.Counts.Deferred != 0 || view.Counts.Urgent != 0 || view.Counts.Required != 0 || view.Counts.Optional != 0 {
		t.Fatalf("空计划必须保留三个空数组及零counts，不伪成功标记: %+v", view)
	}
	if len(h.store.tasks[created.TaskID].revisions) != 1 || len(h.store.requests) != 1 {
		t.Fatal("空计划也不得持久化")
	}
}
