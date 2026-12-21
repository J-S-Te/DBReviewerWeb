package filingassistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func createImportedTask(t *testing.T) (*testHarness, *fakeReviewer, *fakeAssistant, Receipt, importView, []byte) {
	t.Helper()
	h, reviewer, assistant, original := newImportHarness(t)
	created := h.create(t, "op-import-apply-create", "采纳测试", importTaskContent, generationRV)
	view := mustImportView(t, uploadImport(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "source.docx", original))
	return h, reviewer, assistant, created, view, original
}

func postImportAction(t *testing.T, h *testHarness, taskID, importID, action, body string) *httptest.ResponseRecorder {
	t.Helper()
	return h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+taskID+"/imports/"+importID+"/"+action, body)
}

func importSelectionMap(specs ...any) map[string]any {
	selections := make([]any, 0, len(specs))
	var last map[string]any
	for _, spec := range specs {
		switch value := spec.(type) {
		case string:
			last = map[string]any{"proposalId": value}
			selections = append(selections, last)
		case int:
			if last == nil {
				panic("sheetIndex without proposal in test helper")
			}
			last["sheetIndex"] = value
		default:
			if last == nil {
				panic("sheet value without proposal in test helper")
			}
			last["sheetIndex"] = value
		}
	}
	return map[string]any{"expectedRevision": 1, "operationId": "op-apply-default", "selections": selections}
}

func applyRequestBody(t *testing.T, expected int64, operationID string, selections ...any) string {
	t.Helper()
	request := importSelectionMap(selections...)
	request["expectedRevision"] = expected
	request["operationId"] = operationID
	return mustEncode(t, request)
}

func decodeTaskContent(t *testing.T, h *testHarness, taskID string) (TaskDetail, Content) {
	t.Helper()
	detail := h.getTask(t, taskID)
	content, err := decodeStoredContent(detail.Content)
	if err != nil {
		t.Fatal(err)
	}
	return detail, content
}

func TestImportApplyWritesUnitObjectAndSheetAtomically(t *testing.T) {
	h, _, _, created, imported, _ := createImportedTask(t)
	body := applyRequestBody(t, 1, "op-apply-main", "p-unit", "p-object", "p-data-category", 1)
	response := postImportAction(t, h, created.TaskID, imported.ImportID, "apply", body)
	if response.Code != http.StatusOK {
		t.Fatalf("采纳失败: %d %s", response.Code, response.Body.String())
	}
	var receipt Receipt
	if err := json.Unmarshal(response.Body.Bytes(), &receipt); err != nil || receipt.TaskID != created.TaskID || receipt.Revision != 2 {
		t.Fatalf("采纳回执错误: %s %v", response.Body.String(), err)
	}
	detail, content := decodeTaskContent(t, h, created.TaskID)
	if detail.CurrentRevision != 2 || detail.ParentRevision == nil || *detail.ParentRevision != 1 || detail.Source != actionExtractionApply ||
		detail.ResourceVersion != generationRV || detail.Actor != ownerA || detail.ChangeSummary != "采纳提取候选（3 项）" {
		t.Fatalf("采纳后修订元数据错误: %+v", detail)
	}
	if content.Shared["form_cover_unit_name"] != "新大学名称" || content.Shared["form_t1_01_unit_name"] != "新大学名称" {
		t.Fatalf("单位同事实应写入共享封面与表一: %+v", content.Shared)
	}
	if content.Objects[0].Values["report_sign_unit"] != "新大学名称" || content.Objects[1].Values["report_sign_unit"] != "新大学名称" {
		t.Fatalf("unit 的 report_sign_unit 应跨批次所有对象同步: %+v / %+v", content.Objects[0].Values, content.Objects[1].Values)
	}
	if content.Objects[0].Values["form_t2_01_system_name"] != "智慧教务系统" || content.Objects[0].Values["report_title_name"] != "智慧教务系统定级报告" {
		t.Fatalf("object 候选应写入所选对象: %+v", content.Objects[0].Values)
	}
	if content.Objects[0].Values["form_t2_04_business_description"] != "" {
		t.Fatal("未选择的冲突候选不得写入")
	}
	if content.Objects[1].Values["form_t2_01_system_name"] != "图书系统" || content.Objects[1].Values["report_title_name"] != "图书系统原报告" {
		t.Fatalf("object 候选不得同步到其他对象: %+v", content.Objects[1].Values)
	}
	if content.Objects[0].Sheets[1]["form_t6_03_category"] != "重要数据" || content.Objects[0].Sheets[0]["form_t6_03_category"] != "" {
		t.Fatalf("data_item 只应写入显式确认的 sheetIndex: %+v / %+v", content.Objects[0].Sheets[0], content.Objects[0].Sheets[1])
	}
	if content.Objects[0].Sheets[0]["form_t6_01_name"] != "旧学生数据" || content.Objects[0].Sheets[1]["form_t6_01_name"] != "旧选课数据" {
		t.Fatal("未选中的其他表六候选不得被部分写入")
	}
	if len(h.store.applications) != 1 || len(h.store.applications[0].application.Changes) != 7 {
		t.Fatalf("应归档一次采纳及 7 个目标字段变更（含跨对象同步、sheet 新键）: %+v", h.store.applications)
	}
	// 完全相同的请求重放返回原回执，不再写版本或批次。
	replay := postImportAction(t, h, created.TaskID, imported.ImportID, "apply", body)
	if replay.Code != http.StatusOK || replay.Body.String() != response.Body.String() || len(h.store.applications) != 1 {
		t.Fatalf("采纳重放不一致: %d %s", replay.Code, replay.Body.String())
	}
	if versions := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/versions", ""); len(decodeMap(t, versions)["items"].([]any)) != 2 {
		t.Fatal("采纳重放不得新增修订")
	}
	// 同操作号异内容或异动作都被幂等范围拒绝。
	assertCode(t, postImportAction(t, h, created.TaskID, imported.ImportID, "apply", applyRequestBody(t, 1, "op-apply-main", "p-object")), http.StatusConflict, "operation_conflict")
	assertCode(t, postImportAction(t, h, created.TaskID, imported.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 1, "operationId": "op-apply-main"})), http.StatusConflict, "operation_conflict")
	// 任务已前进，旧导入的其余候选不可再采纳。
	assertCode(t, postImportAction(t, h, created.TaskID, imported.ImportID, "apply", applyRequestBody(t, 2, "op-apply-late", "p-data-name", 0)), http.StatusConflict, "import_stale")
	if len(h.store.applications) != 1 || h.getTask(t, created.TaskID).CurrentRevision != 2 {
		t.Fatal("过期导入不得写入或新增批次")
	}
	// 读取导入保留原始未采纳候选，不会因已应用而修改持久化 proposals。
	originalProposal := parsedProposal(t, imported)
	getResponse := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/imports/"+imported.ImportID, "")
	var reread importView
	_ = json.Unmarshal(getResponse.Body.Bytes(), &reread)
	if !reflect.DeepEqual(parsedProposal(t, reread).Proposals, originalProposal.Proposals) {
		t.Fatal("读取导入时候选被篡改")
	}
}

func TestImportApplyRejectsInvalidSelectionsWithoutPartialWrite(t *testing.T) {
	h, _, _, created, imported, _ := createImportedTask(t)
	beforeDetail, beforeContent := decodeTaskContent(t, h, created.TaskID)
	for _, tc := range []struct {
		name, body, code string
		status           int
	}{
		{"未就绪候选", applyRequestBody(t, 1, "op-bad-ready", "p-needs-review"), "selection_not_ready", http.StatusConflict},
		{"不支持候选", applyRequestBody(t, 1, "op-bad-unsupported", "p-unsupported"), "selection_not_ready", http.StatusConflict},
		{"未知候选", applyRequestBody(t, 1, "op-bad-unknown", "p-not-exist"), "selection_conflict", http.StatusConflict},
		{"数据项未指定表六", applyRequestBody(t, 1, "op-bad-sheet-none", "p-data-category"), "sheet_required", http.StatusConflict},
		{"数据项表六越界", applyRequestBody(t, 1, "op-bad-sheet-range", "p-data-category", 2), "sheet_required", http.StatusConflict},
		{"跨对象线索", applyRequestBody(t, 1, "op-bad-cross", "p-cross-object", 0), "selection_conflict", http.StatusConflict},
		{"错误作用域字段", applyRequestBody(t, 1, "op-bad-scope", "p-wrong-scope"), "selection_conflict", http.StatusConflict},
		{"冲突候选整批拒绝", applyRequestBody(t, 1, "op-bad-conflict", "p-conflict-a", "p-conflict-b"), "selection_conflict", http.StatusConflict},
		{"就绪与未就绪混合", applyRequestBody(t, 1, "op-bad-mixed", "p-object", "p-needs-review"), "selection_not_ready", http.StatusConflict},
		{"重复候选", applyRequestBody(t, 1, "op-bad-dup", "p-object", "p-object"), "invalid_input", http.StatusBadRequest},
		{"空选择", mustEncode(t, map[string]any{"expectedRevision": 1, "operationId": "op-bad-empty", "selections": []any{}}), "invalid_input", http.StatusBadRequest},
		{"缺选择", `{"expectedRevision":1,"operationId":"op-bad-missing"}`, "invalid_input", http.StatusBadRequest},
		{"非数据项带表六", applyRequestBody(t, 1, "op-bad-sheet-extra", "p-unit", 0), "invalid_input", http.StatusBadRequest},
		{"表六为负数", applyRequestBody(t, 1, "op-bad-sheet-neg", "p-data-category", -1), "invalid_input", http.StatusBadRequest},
		{"表六为浮点", applyRequestBody(t, 1, "op-bad-sheet-float", "p-data-category", 1.5), "invalid_input", http.StatusBadRequest},
		{"客户端夹带值", `{"expectedRevision":1,"operationId":"op-bad-client-value","selections":[{"proposalId":"p-object","value":"伪造值"}]}`, "invalid_input", http.StatusBadRequest},
		{"缺少预期修订", `{"operationId":"op-bad-no-rev","selections":[{"proposalId":"p-object"}]}`, "invalid_input", http.StatusBadRequest},
		{"过期修订", applyRequestBody(t, 2, "op-bad-stale", "p-object"), "revision_conflict", http.StatusConflict},
		{"非法操作号", applyRequestBody(t, 1, "bad operation id", "p-object"), "invalid_input", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := postImportAction(t, h, created.TaskID, imported.ImportID, "apply", tc.body)
			payload := assertCode(t, response, tc.status, tc.code)
			if tc.code == "selection_conflict" {
				for _, forbidden := range []string{"伪造值", "描述甲", "描述乙", "他对象数据"} {
					if payload["message"] == forbidden {
						t.Fatal("冲突错误不应回显候选值或客户端值")
					}
				}
			}
		})
	}
	assertCode(t, postImportAction(t, h, created.TaskID, testUUID(), "apply", applyRequestBody(t, 1, "op-bad-import-missing", "p-object")), http.StatusNotFound, "not_found")
	afterDetail, afterContent := decodeTaskContent(t, h, created.TaskID)
	if afterDetail.CurrentRevision != beforeDetail.CurrentRevision || afterDetail.ContentDigest != beforeDetail.ContentDigest || !reflect.DeepEqual(afterContent, beforeContent) || len(h.store.applications) != 0 {
		t.Fatal("失败采纳必须整批不写，不新增修订或批次")
	}
	// 合法选择随后成功，证明失败尝试没有残留部分写入或占用目标。
	response := postImportAction(t, h, created.TaskID, imported.ImportID, "apply", applyRequestBody(t, 1, "op-good-after-failures", "p-data-name", 0))
	if response.Code != http.StatusOK {
		t.Fatalf("清理失败尝试后的合法采纳失败: %d %s", response.Code, response.Body.String())
	}
	_, content := decodeTaskContent(t, h, created.TaskID)
	if content.Objects[0].Sheets[0]["form_t6_01_name"] != "教务学生数据" || content.Objects[0].Sheets[1]["form_t6_01_name"] != "旧选课数据" {
		t.Fatalf("sheet0 覆盖写入错误: %+v", content.Objects[0].Sheets)
	}
}

func TestImportUndoRestoresExactOriginalAndKeepsHistory(t *testing.T) {
	h, _, _, created, imported, _ := createImportedTask(t)
	initialDetail, initialContent := decodeTaskContent(t, h, created.TaskID)
	apply := postImportAction(t, h, created.TaskID, imported.ImportID, "apply", applyRequestBody(t, 1, "op-undo-setup-apply", "p-unit", "p-object", "p-data-category", 1, "p-data-name", 0))
	if apply.Code != http.StatusOK {
		t.Fatalf("准备采纳失败: %d %s", apply.Code, apply.Body.String())
	}
	undoBody := mustEncode(t, map[string]any{"expectedRevision": 2, "operationId": "op-undo-success", "importId": imported.ImportID})
	undo := postImportAction(t, h, created.TaskID, imported.ImportID, "undo", undoBody)
	if undo.Code != http.StatusOK {
		t.Fatalf("撤销失败: %d %s", undo.Code, undo.Body.String())
	}
	var receipt Receipt
	_ = json.Unmarshal(undo.Body.Bytes(), &receipt)
	if receipt.TaskID != created.TaskID || receipt.Revision != 3 {
		t.Fatalf("撤销应派生 revision 3: %+v", receipt)
	}
	restoredDetail, restoredContent := decodeTaskContent(t, h, created.TaskID)
	if restoredDetail.CurrentRevision != 3 || restoredDetail.ParentRevision == nil || *restoredDetail.ParentRevision != 2 ||
		restoredDetail.Source != actionExtractionUndo || restoredDetail.ResourceVersion != generationRV ||
		restoredDetail.ChangeSummary != "撤销提取候选采纳（4 项）" || restoredDetail.Title != "采纳测试" {
		t.Fatalf("撤销修订元数据错误: %+v", restoredDetail)
	}
	if restoredDetail.ContentDigest != initialDetail.ContentDigest || !reflect.DeepEqual(restoredContent, initialContent) {
		t.Fatal("撤销应恢复采纳前精确内容，包括删除原先不存在的 sheet 字段并还原覆盖值")
	}
	if _, exists := restoredContent.Objects[0].Sheets[1]["form_t6_03_category"]; exists {
		t.Fatal("原先不存在的采纳字段撤销后应删除而不是保留为空字符串")
	}
	// 中间采纳历史保持不可变，仍可读取当时的新值。
	historyResponse := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/versions/2", "")
	if historyResponse.Code != http.StatusOK {
		t.Fatalf("读取采纳历史失败: %d %s", historyResponse.Code, historyResponse.Body.String())
	}
	var history RevisionDetail
	_ = json.Unmarshal(historyResponse.Body.Bytes(), &history)
	_, historyContent := decodeTaskContentFromRevision(&history)
	if history.Source != actionExtractionApply || historyContent.Shared["form_cover_unit_name"] != "新大学名称" || historyContent.Objects[0].Values["form_t2_01_system_name"] != "智慧教务系统" {
		t.Fatal("撤销覆盖了采纳历史或未正确保留当时取值")
	}
	// 原撤销操作重放返回原回执，即使当前已无活动批次；不同内容同操作号拒绝。
	replay := postImportAction(t, h, created.TaskID, imported.ImportID, "undo", undoBody)
	if replay.Code != http.StatusOK || replay.Body.String() != undo.Body.String() {
		t.Fatalf("撤销重放不一致: %d %s", replay.Code, replay.Body.String())
	}
	assertCode(t, postImportAction(t, h, created.TaskID, imported.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 3, "operationId": "op-undo-success"})), http.StatusConflict, "operation_conflict")
	assertCode(t, postImportAction(t, h, created.TaskID, imported.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 3, "operationId": "op-undo-again"})), http.StatusConflict, "nothing_to_undo")
	// 一个 import 只能采纳一次；撤销后也不会回到旧候选可再采纳的状态。
	assertCode(t, postImportAction(t, h, created.TaskID, imported.ImportID, "apply", applyRequestBody(t, 3, "op-reapply-after-undo", "p-object")), http.StatusConflict, "import_stale")
	if len(h.store.applications) != 1 || h.getTask(t, created.TaskID).CurrentRevision != 3 {
		t.Fatal("无效撤销或再采纳不得改变历史与当前修订")
	}
}

func decodeTaskContentFromRevision(revision *RevisionDetail) (TaskDetail, Content) {
	content, _ := decodeStoredContent(revision.Content)
	return TaskDetail{}, content
}

func saveModifiedContent(t *testing.T, h *testHarness, taskID string, expected int64, operationID string, content Content) {
	t.Helper()
	raw, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	response := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+taskID+"/save",
		saveBody(t, operationID, expected, string(raw), "manual", "用户后续修改", generationRV))
	if response.Code != http.StatusOK {
		t.Fatalf("用户后续修改保存失败: %d %s", response.Code, response.Body.String())
	}
}

func TestImportUndoRejectsLaterTargetEditsWithoutOverwritingOthers(t *testing.T) {
	// 目标字段被后续修改：整批拒绝并只返回定位信息。
	h, _, _, created, imported, _ := createImportedTask(t)
	apply := postImportAction(t, h, created.TaskID, imported.ImportID, "apply", applyRequestBody(t, 1, "op-undo-conflict-apply", "p-object", "p-data-category", 1))
	if apply.Code != http.StatusOK {
		t.Fatalf("准备采纳失败: %d %s", apply.Code, apply.Body.String())
	}
	_, applied := decodeTaskContent(t, h, created.TaskID)
	applied.Objects[0].Values["report_title_name"] = "用户后来修改的报告名"
	applied.Objects[0].Sheets[1]["form_t6_03_category"] = "用户后来修改的数据类别"
	saveModifiedContent(t, h, created.TaskID, 2, "op-undo-conflict-edit", applied)
	_, beforeUndo := decodeTaskContent(t, h, created.TaskID)
	for _, operationID := range []string{"op-undo-conflict-1", "op-undo-conflict-2"} {
		response := postImportAction(t, h, created.TaskID, imported.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 3, "operationId": operationID}))
		payload := assertCode(t, response, http.StatusConflict, "undo_conflict")
		conflicts, ok := payload["conflicts"].([]any)
		if !ok || len(conflicts) != 2 {
			t.Fatalf("undo_conflict 应列出两个被后续修改的字段: %v", payload)
		}
		first := conflicts[0].(map[string]any)
		second := conflicts[1].(map[string]any)
		if first["scope"] != "object" || first["objectIndex"].(float64) != 0 || first["fieldId"] != "report_title_name" || len(first) != 3 {
			t.Fatalf("对象字段冲突定位错误: %v", first)
		}
		if second["scope"] != "sheet" || second["objectIndex"].(float64) != 0 || second["sheetIndex"].(float64) != 1 || second["fieldId"] != "form_t6_03_category" || len(second) != 4 {
			t.Fatalf("表六字段冲突定位错误: %v", second)
		}
		if len(payload) != 3 {
			t.Fatal("undo_conflict 只应含 code、message、conflicts，不返回值字段")
		}
	}
	afterDetail, afterUndo := decodeTaskContent(t, h, created.TaskID)
	if afterDetail.CurrentRevision != 3 || !reflect.DeepEqual(afterUndo, beforeUndo) || len(h.store.applications) != 1 || h.store.applications[0].undone {
		t.Fatal("撤销冲突不得写入任何字段、新增修订或把批次标成已撤销")
	}
	// 另一批次：仅无关字段被后续修改时，撤销应保留该修改并恢复本批目标。
	h2, _, _, created2, imported2, _ := createImportedTask(t)
	apply2 := postImportAction(t, h2, created2.TaskID, imported2.ImportID, "apply", applyRequestBody(t, 1, "op-undo-unrelated-apply", "p-unit"))
	if apply2.Code != http.StatusOK {
		t.Fatalf("准备单位采纳失败: %d %s", apply2.Code, apply2.Body.String())
	}
	_, applied2 := decodeTaskContent(t, h2, created2.TaskID)
	applied2.Objects[0].Values["form_t2_01_system_name"] = "用户后来改名"
	saveModifiedContent(t, h2, created2.TaskID, 2, "op-undo-unrelated-edit", applied2)
	undo2 := postImportAction(t, h2, created2.TaskID, imported2.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 3, "operationId": "op-undo-unrelated"}))
	if undo2.Code != http.StatusOK {
		t.Fatalf("仅无关字段修改时撤销本批应成功: %d %s", undo2.Code, undo2.Body.String())
	}
	_, restored := decodeTaskContent(t, h2, created2.TaskID)
	if restored.Shared["form_cover_unit_name"] != "旧大学名称" || restored.Objects[0].Values["report_sign_unit"] != "旧大学名称" || restored.Objects[1].Values["report_sign_unit"] != "旧大学名称" {
		t.Fatalf("本批单位目标未恢复: %+v", restored)
	}
	if restored.Objects[0].Values["form_t2_01_system_name"] != "用户后来改名" || restored.Objects[1].Values["form_t2_01_system_name"] != "图书系统" {
		t.Fatalf("撤销误覆盖了之后的无关编辑或其他对象: %+v", restored.Objects)
	}
}
