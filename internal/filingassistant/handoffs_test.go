package filingassistant

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func handoffPath(taskID string) string {
	return "/api/operator/filing-assistant/tasks/" + taskID + "/handoffs"
}

func archiveMemoryExport(t *testing.T, h *testHarness, taskID, unitID, ownerID string, revision int64, objectIndex int, rv, kind string, createdAt time.Time) storedCheck {
	t.Helper()
	id := testUUID()
	check := storedCheck{ID: id, Kind: kind, TaskID: taskID, Revision: revision, ObjectIndex: objectIndex, ResourceVersion: rv,
		InputDigest: digestBytes([]byte("handoff-input:" + id)), ResultDigest: digestBytes([]byte("handoff-export:" + id)), SkipItems: []skipItem{}, CreatedAt: createdAt}
	h.store.checks[id] = memoryCheck{unitID: unitID, ownerID: ownerID, check: check}
	return check
}

func TestHandoffFreezeLatestExportProjectionAndReadOnly(t *testing.T) {
	h, assistant := newGenerationHarness(t)
	created := h.create(t, "op-handoff-main", "送审清单", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	path := handoffPath(created.TaskID)
	// 尚无任何导出，不得用预检/深度自查或空清单代替。
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusConflict, "export_required")
	if len(h.store.handoffs) != 0 || assistant.count(http.MethodPost, "/v1/documents/export") != 0 {
		t.Fatal("缺导出不得冻结清单")
	}
	exportResp := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if exportResp.Code != http.StatusOK {
		t.Fatalf("准备导出失败: %d %s", exportResp.Code, exportResp.Body.String())
	}
	firstCheckID := exportResp.Header().Get("X-Filing-Check-Id")
	firstExport := h.store.checks[firstCheckID].check
	if firstCheckID == "" || firstExport.Kind != checkKindExport || len(h.store.handoffs) != 0 {
		t.Fatal("成功导出应仅归档导出检查")
	}
	before := h.getTask(t, created.TaskID)
	requestsBefore, checksBefore := len(h.store.requests), len(h.store.checks)
	response := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if response.Code != http.StatusCreated {
		t.Fatalf("已有同版导出应成功冻结: %d %s", response.Code, response.Body.String())
	}
	var view handoffView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.HandoffID == "" || view.Kind != handoffKind || view.TaskID != created.TaskID || view.Revision != 1 || view.ObjectIndex != 0 || view.ResourceVersion != generationRV || view.ExportCheckID != firstCheckID || view.CreatedAt.IsZero() {
		t.Fatalf("handoff归属或导出绑定错误: %+v", view)
	}
	if view.InputDigest != firstExport.InputDigest || view.InputDigest != view.Manifest.Export.InputDigest || len(view.ResultDigest) != 64 {
		t.Fatalf("清单输入摘要未绑定导出或结果摘要非法: %+v", view)
	}
	manifest := view.Manifest
	if manifest.ContractVersion != handoffContractVersion || manifest.ObjectName != "教务系统" || manifest.ConfirmedLevel != "" || manifest.MaterialCount != 2 || manifest.SheetCount != 2 {
		t.Fatalf("公开清单快照错误: %+v", manifest)
	}
	if manifest.Export.CheckID != firstCheckID || manifest.Export.InputDigest != firstExport.InputDigest || manifest.Export.ResultDigest != firstExport.ResultDigest || !manifest.Export.CreatedAt.Equal(firstExport.CreatedAt) {
		t.Fatalf("清单导出快照不符: %+v / %+v", manifest.Export, firstExport)
	}
	canonical, _ := json.Marshal(manifest)
	if view.ResultDigest != digestBytes(canonical) {
		t.Fatal("handoff结果摘要应绑定冻结清单规范JSON")
	}
	bodyMap := decodeMap(t, response)
	if len(bodyMap) != 11 || len(bodyMap["manifest"].(map[string]any)) != 5 {
		t.Fatalf("顶层或清单出现未声明字段: %v", bodyMap)
	}
	raw := response.Body.String()
	for _, forbidden := range []string{"生成测试大学", "学生数据", "非法甲", "选课数据", "非法乙", "submitted", "submissionId", "accepted", "acceptedAt", "signed", "sealed", "approved", "passed", "proposal", "prompt", "issues", "locators", "PK\\u0003"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("送审清单不得包含正文、文件、内部或正式办理状态: %s", forbidden)
		}
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("冻结详情应禁止缓存和嗅探")
	}
	// GET只读同形；冻结不调用助手、不改任务/导出/请求。
	detail := h.do(http.MethodGet, path+"/"+view.HandoffID, "")
	if detail.Code != http.StatusOK || detail.Body.String() != response.Body.String() {
		t.Fatalf("GET应与冻结成功同形: %d %s", detail.Code, detail.Body.String())
	}
	if !reflect.DeepEqual(before, h.getTask(t, created.TaskID)) || len(h.store.requests) != requestsBefore || len(h.store.checks) != checksBefore || assistant.count(http.MethodPost, "/v1/documents/export") != 1 {
		t.Fatal("冻结不得改草稿、修订、请求、导出或调用助手")
	}
	// 每次POST新建独立归档（不承诺幂等），同一导出可被多次冻结且各自不可变。
	secondResp := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if secondResp.Code != http.StatusCreated {
		t.Fatal(secondResp.Code, secondResp.Body.String())
	}
	var second handoffView
	_ = json.Unmarshal(secondResp.Body.Bytes(), &second)
	if second.HandoffID == view.HandoffID || second.ExportCheckID != view.ExportCheckID || second.ResultDigest != view.ResultDigest || len(h.store.handoffs) != 2 {
		t.Fatalf("重复冻结应生成独立记录而非覆盖: %+v", second)
	}
	if old := h.do(http.MethodGet, path+"/"+view.HandoffID, ""); old.Code != http.StatusOK || old.Body.String() != response.Body.String() {
		t.Fatal("新增冻结不得改变旧handoff")
	}
	// 再导出后自动选择最新导出（createdAt+id），旧handoff保持原导出号。
	exportResp2 := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if exportResp2.Code != http.StatusOK {
		t.Fatal(exportResp2.Code, exportResp2.Body.String())
	}
	if exportResp2.Header().Get("X-Filing-Check-Id") == "" {
		t.Fatal("新导出缺少检查号")
	}
	latest := h.store.checks[firstCheckID].check
	for id, item := range h.store.checks {
		if item.check.Kind != checkKindExport || item.check.TaskID != created.TaskID {
			continue
		}
		if item.check.CreatedAt.After(latest.CreatedAt) || (item.check.CreatedAt.Equal(latest.CreatedAt) && id > latest.ID) {
			latest = item.check
		}
	}
	thirdResp := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if thirdResp.Code != http.StatusCreated {
		t.Fatal(thirdResp.Code, thirdResp.Body.String())
	}
	var third handoffView
	_ = json.Unmarshal(thirdResp.Body.Bytes(), &third)
	if third.ExportCheckID != latest.ID || third.Manifest.Export.CheckID != latest.ID || third.InputDigest != latest.InputDigest {
		t.Fatalf("应冻结最近同归属导出 %s，实际 %+v", latest.ID, third)
	}
	if old := h.do(http.MethodGet, path+"/"+view.HandoffID, ""); old.Body.String() != response.Body.String() {
		t.Fatal("新导出后旧handoff仍应原样可读")
	}
}

func TestHandoffObjectSelectionCountsLevelAndProviderIndependence(t *testing.T) {
	h := newTestHarness(t)
	if h.service.assistant != nil {
		t.Fatal("该用例故意不配置助手，证明冻结不依赖提供方")
	}
	content := `{"schemaVersion":1,"shared":{"form_cover_unit_name":"不得进入清单的单位名"},"objects":[{"values":{"form_t2_01_system_name":"对象甲","form_t3_03_level":"第三级","form_t2_04_business_description":"不得进入清单的业务正文"},"sheets":[{"form_t6_01_name":"数据一"},{"form_t6_01_name":"数据二"},{"form_t6_01_name":"数据三"}]},{"values":{"form_t3_03_level":"第九级"},"sheets":[{"form_t6_01_name":"乙方数据"}]}],"selected":1}`
	created := h.create(t, "op-handoff-objects", "对象快照", content, "rv-handoff-selection")
	path := handoffPath(created.TaskID)
	// 仅存在对象乙的导出；默认 selected=1 可以使用，显式对象甲没有导出。
	archiveMemoryExport(t, h, created.TaskID, unitA, ownerA, 1, 1, "rv-handoff-selection", checkKindExport, h.store.now())
	defaultResp := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if defaultResp.Code != http.StatusCreated {
		t.Fatal(defaultResp.Code, defaultResp.Body.String())
	}
	var defaultView handoffView
	_ = json.Unmarshal(defaultResp.Body.Bytes(), &defaultView)
	if defaultView.ObjectIndex != 1 || defaultView.Manifest.ObjectName != "" || defaultView.Manifest.SheetCount != 1 || defaultView.Manifest.ConfirmedLevel != "" || defaultView.Manifest.MaterialCount != 2 {
		t.Fatalf("默认selected对象清单错误: %+v", defaultView)
	}
	if !strings.Contains(defaultResp.Body.String(), `"objectName":""`) {
		t.Fatal("缺少对象名时 manifest.objectName 必须为显式空串")
	}
	if strings.Contains(defaultResp.Body.String(), "第九级") || strings.Contains(defaultResp.Body.String(), "不得进入清单") || strings.Contains(defaultResp.Body.String(), "对象甲") {
		t.Fatal("非法等级不得回显、其它对象或单位正文不得进入清单")
	}
	if strings.Contains(defaultResp.Body.String(), "不得进入清单") || strings.Contains(defaultResp.Body.String(), "数据三") {
		t.Fatal("清单不得包含业务正文或表六单元格正文")
	}
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, intPointer(0))), http.StatusConflict, "export_required")
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, intPointer(99))), http.StatusBadRequest, "invalid_input")
	archive0 := archiveMemoryExport(t, h, created.TaskID, unitA, ownerA, 1, 0, "rv-handoff-selection", checkKindExport, h.store.now().Add(time.Second))
	explicitResp := h.do(http.MethodPost, path, deepRequestBody(t, 1, intPointer(0)))
	if explicitResp.Code != http.StatusCreated {
		t.Fatal(explicitResp.Code, explicitResp.Body.String())
	}
	var explicit handoffView
	_ = json.Unmarshal(explicitResp.Body.Bytes(), &explicit)
	if explicit.ObjectIndex != 0 || explicit.ExportCheckID != archive0.ID || explicit.Manifest.ObjectName != "对象甲" || explicit.Manifest.SheetCount != 3 || explicit.Manifest.ConfirmedLevel != "第三级" || explicit.Manifest.MaterialCount != 2 {
		t.Fatalf("显式对象清单错误: %+v", explicit)
	}
	var rawMap map[string]any
	if err := json.Unmarshal(explicitResp.Body.Bytes(), &rawMap); err != nil {
		t.Fatal(err)
	}
	manifestMap := rawMap["manifest"].(map[string]any)
	if len(manifestMap) != 6 || manifestMap["confirmedLevel"] != "第三级" {
		t.Fatalf("已填等级应作为公开字符串保留但不得增加其它字段: %v", manifestMap)
	}
	for _, forbidden := range []string{"不得进入清单", "数据一", "数据二", "数据三", "乙方数据", "对象乙", "form_t3_03_level", "业务正文"} {
		if strings.Contains(explicitResp.Body.String(), forbidden) {
			t.Fatalf("显式对象清单泄漏其它内容 %s", forbidden)
		}
	}
	if deriveHandoffLevel(map[string]string{"form_t3_03_level": "第三级可含内部备注"}) != "" || deriveHandoffLevel(map[string]string{"report_conclusion_level": "第四级"}) != "第四级" {
		t.Fatal("等级推导必须只接受完整封闭值")
	}
}

func TestHandoffErrorsNoOldExportAndRevisionImmutability(t *testing.T) {
	h, assistant := newGenerationHarness(t)
	created := h.create(t, "op-handoff-errors", "边界与不可变", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	path := handoffPath(created.TaskID)
	for _, body := range []string{`{}`, `{"expectedRevision":0}`, `{"expectedRevision":"1"}`, `{"expectedRevision":1,"exportCheckId":"` + testUUID() + `"}`, `{"expectedRevision":1,"operationId":"op"}`, `{"expectedRevision":1,"objectIndex":-1}`, `{"expectedRevision":1,"objectIndex":"0"}`, `{"expectedRevision":1,"objectIndex":5}`, `{`, `[]`} {
		assertCode(t, h.do(http.MethodPost, path, body), http.StatusBadRequest, "invalid_input")
	}
	assertCode(t, h.do(http.MethodPost, path+"?revision=1", deepRequestBody(t, 1, nil)), http.StatusBadRequest, "invalid_input")
	assertCode(t, h.do(http.MethodPost, handoffPath(testUUID()), deepRequestBody(t, 1, nil)), http.StatusNotFound, "not_found")
	if len(h.store.handoffs) != 0 || assistant.count(http.MethodPost, "/v1/documents/export") != 0 {
		t.Fatal("非法请求不得归档或触达助手")
	}
	// 仅有preflight归档或旧版本/旧对象导出都不够；缺少当前同版export为409。
	preflightCheck := archiveMemoryExport(t, h, created.TaskID, unitA, ownerA, 1, 0, generationRV, checkKindPreflight, h.store.now())
	oldVersionCheck := archiveMemoryExport(t, h, created.TaskID, unitA, ownerA, 1, 0, generationRVOld, checkKindExport, h.store.now())
	oldObjectCheck := archiveMemoryExport(t, h, created.TaskID, unitA, ownerA, 1, 1, generationRV, checkKindExport, h.store.now())
	_ = preflightCheck
	_ = oldObjectCheck
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusConflict, "export_required")
	if len(h.store.handoffs) != 0 || oldVersionCheck.ID == "" {
		t.Fatal("不得复用旧资源版本、错对象或预检归档")
	}
	export1 := h.do(http.MethodPost, base+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1}))
	if export1.Code != http.StatusOK {
		t.Fatal(export1.Code, export1.Body.String())
	}
	handoff1Resp := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if handoff1Resp.Code != http.StatusCreated {
		t.Fatal(handoff1Resp.Code, handoff1Resp.Body.String())
	}
	var historical handoffView
	_ = json.Unmarshal(handoff1Resp.Body.Bytes(), &historical)
	// 任务前进后：旧handoff原样可读；旧导出不被新修订复用。
	if saved := h.do(http.MethodPost, base+"/save", saveBody(t, "op-handoff-next-rev", 1, contentB, "manual", "后续修改", generationRV)); saved.Code != http.StatusOK {
		t.Fatalf("推进修订失败: %d %s", saved.Code, saved.Body.String())
	}
	oldRead := h.do(http.MethodGet, path+"/"+historical.HandoffID, "")
	if oldRead.Code != http.StatusOK || oldRead.Body.String() != handoff1Resp.Body.String() {
		t.Fatalf("旧handoff在新修订后必须保持原内容: %d %s", oldRead.Code, oldRead.Body.String())
	}
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 2, nil)), http.StatusConflict, "export_required")
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusConflict, "revision_conflict")
	if got := h.getTask(t, created.TaskID); got.CurrentRevision != 2 || !reflect.DeepEqual(h.store.handoffs[historical.HandoffID].record.Manifest, historical.Manifest) {
		t.Fatal("失败或后续修订不得改变任务修订或历史清单")
	}
}

func TestHandoffOwnershipAndQuota(t *testing.T) {
	h, assistant := newGenerationHarness(t)
	created := h.create(t, "op-handoff-owner", "归属", generationContent, generationRV)
	path := handoffPath(created.TaskID)
	if response := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/exports", mustEncode(t, map[string]any{"expectedRevision": 1})); response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	// 成功冻结后撤掉助手仍可读取/再次冻结；说明不依赖提供方。
	first := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if first.Code != http.StatusCreated {
		t.Fatal(first.Code, first.Body.String())
	}
	var own handoffView
	_ = json.Unmarshal(first.Body.Bytes(), &own)
	h.service.assistant = nil
	if again := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)); again.Code != http.StatusCreated {
		t.Fatalf("冻结不依赖助手可用性: %d %s", again.Code, again.Body.String())
	}
	h.service.assistant = assistant.client()
	other := h.create(t, "op-handoff-owner-other-task", "另一任务", generationContent, generationRV)
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		assertCode(t, h.do(http.MethodGet, path+"/"+own.HandoffID, ""), http.StatusNotFound, "not_found")
		assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusNotFound, "not_found")
	}
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodGet, handoffPath(other.TaskID)+"/"+own.HandoffID, ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, path+"/"+testUUID(), ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, path+"/bad-id", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, path+"/"+own.HandoffID+"?x=1", ""), http.StatusBadRequest, "invalid_input")
	h.setAnonymous()
	assertCode(t, h.do(http.MethodGet, path+"/"+own.HandoffID, ""), http.StatusUnauthorized, "authentication_required")
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusUnauthorized, "authentication_required")
	// 每任务100条，满额不新增；另一任务独立。
	h2 := newTestHarness(t)
	full := h2.create(t, "op-handoff-quota", "冻结配额", generationContent, generationRV)
	archiveMemoryExport(t, h2, full.TaskID, unitA, ownerA, 1, 0, generationRV, checkKindExport, h2.store.now())
	for range maxHandoffsPerTask {
		id := testUUID()
		h2.store.handoffs[id] = memoryHandoff{unitID: unitA, ownerID: ownerA, record: storedHandoff{ID: id, TaskID: full.TaskID}}
	}
	assertQuotaResponse(t, h2.do(http.MethodPost, handoffPath(full.TaskID), deepRequestBody(t, 1, nil)), quotaDimensionHandoffs, maxHandoffsPerTask)
	_, err := h2.store.createHandoff(t.Context(), unitA, ownerA, handoffCreateCommand{TaskID: full.TaskID, Revision: 1, ResourceVersion: generationRV})
	var exceeded *quotaExceeded
	if !errors.As(err, &exceeded) || exceeded.Dimension != quotaDimensionHandoffs || exceeded.Limit != maxHandoffsPerTask || len(h2.store.handoffs) != maxHandoffsPerTask {
		t.Fatalf("冻结配额权威检查拒绝且不改数量: %v", err)
	}
	independent := h2.create(t, "op-handoff-quota-other", "另外任务", generationContent, generationRV)
	archiveMemoryExport(t, h2, independent.TaskID, unitA, ownerA, 1, 0, generationRV, checkKindExport, h2.store.now())
	if response := h2.do(http.MethodPost, handoffPath(independent.TaskID), deepRequestBody(t, 1, nil)); response.Code != http.StatusCreated {
		t.Fatalf("另一任务冻结配额应独立: %d %s", response.Code, response.Body.String())
	}
}
