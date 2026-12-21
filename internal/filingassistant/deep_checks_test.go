package filingassistant

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestDeepCheckCompleteProjectionProtocolAndReadOnly(t *testing.T) {
	h, assistant, reviewer, form, report := newDeepHarness(t, true)
	created := h.create(t, "op-deep-success", "深度自查", generationContent, generationRV)
	before := h.getTask(t, created.TaskID)
	path := deepCheckPath(created.TaskID)
	response := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if response.Code != http.StatusCreated {
		t.Fatalf("深度自查应返回201: %d %s", response.Code, response.Body.String())
	}
	var view deepCheckView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.CheckID == "" || view.Kind != deepCheckKind || view.TaskID != created.TaskID || view.Revision != 1 || view.ObjectIndex != 0 ||
		view.ResourceVersion != generationRV || len(view.InputDigest) != 64 || len(view.ResultDigest) != 64 || view.CreatedAt.IsZero() {
		t.Fatalf("检查归属或版本元数据错误: %+v", view)
	}
	if view.Status != deepCheckComplete || view.Coverage.Status != deepCheckComplete || len(view.Coverage.Gaps) != 0 || len(view.Coverage.Limitations) != 0 ||
		view.Coverage.Reviewed != 4 || view.Coverage.Unresolved != 0 || view.Coverage.MaterialNotice != "" {
		t.Fatalf("完整覆盖投影错误: %+v", view)
	}
	if len(view.Conclusions) != 1 || len(view.Issues) != 1 {
		t.Fatalf("公开结论或问题数量不符: %+v", view)
	}
	conclusion := view.Conclusions[0]
	if conclusion.ID != "conclusion-1" || conclusion.Domain != "system_information" || conclusion.DomainLabel != "系统信息" || conclusion.Title != "系统名称核对" ||
		conclusion.Conclusion != "defect" || conclusion.Reason == "" || conclusion.Change == "" || len(conclusion.RuleIDs) != 1 || len(conclusion.Sources) != 1 || len(conclusion.Evidence) != 1 {
		t.Fatalf("结论白名单投影错误: %+v", conclusion)
	}
	issue := view.Issues[0]
	if issue.IssueID != "issue-1" || issue.RuleID != "R01" || issue.Code != "conflict" || issue.Field != "form_t2_01_system_name" || issue.Subject != "系统名称" ||
		issue.Place != "表二" || issue.Kind != "defect" || issue.Status != "open" || issue.Message == "" || issue.Source != "local_rules" || issue.Expected == "" || issue.Actual == "" || issue.Wrong == "" || issue.Correct == "" || len(issue.Evidence) != 1 {
		t.Fatalf("问题白名单投影错误: %+v", issue)
	}
	evidence := issue.Evidence[0]
	if evidence.AttachmentID != deepFormAttachment || evidence.FileName != deepFormDOCXName || evidence.ScopeID != "scope-1" || evidence.Location == "" || evidence.Quote != "示例系统" || evidence.Kind != "text" || evidence.HighlightSnippet != "示例系统" || evidence.AnchorRole != "primary" || evidence.VisualRegionID != "region-1" {
		t.Fatalf("证据定位投影错误: %+v", evidence)
	}
	if evidence.WordAnchor == nil || evidence.WordAnchor.Paragraph != 3 || evidence.WordAnchor.Table != 2 || evidence.WordAnchor.Row != 1 || evidence.WordAnchor.Column != 2 {
		t.Fatalf("Word定位锚点错误: %+v", evidence.WordAnchor)
	}
	rawText := response.Body.String()
	for _, forbidden := range []string{"INTERNAL_", "deep-form-original", "deep-report-original", "legacy-doc-ignored", "\"passed\"", "\"approved\"", "\"verdict\"", "\"proposal\"", "\"rawValue\""} {
		if strings.Contains(rawText, forbidden) {
			t.Fatalf("深度自查响应泄漏内部过程、原文或通过标记: %s", forbidden)
		}
	}
	bodyMap := decodeMap(t, response)
	if len(bodyMap) != 13 || bodyMap["status"] != deepCheckComplete {
		t.Fatalf("顶层字段不是固定投影: %v", bodyMap)
	}
	coverageMap := bodyMap["coverage"].(map[string]any)
	allowedCoverage := map[string]bool{"status": true, "gaps": true, "limitations": true, "reviewed": true, "unresolved": true, "materialNotice": true}
	if len(coverageMap) != 5 {
		t.Fatalf("覆盖字段多了未声明信息: %v", coverageMap)
	}
	for key := range coverageMap {
		if !allowedCoverage[key] {
			t.Fatalf("未声明覆盖字段 %s", key)
		}
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("检查结果应禁止缓存并嗅探")
	}
	// 固定资源版本导出双件，再以明确无模型授权调用审核服务。
	exports := assistant.recorded(http.MethodPost, "/v1/documents/export")
	if len(exports) != 1 || exports[0].Header.Get(assistantResourceVersionHeader) != generationRV || exports[0].Header.Get("Authorization") != "Bearer "+generationToken {
		t.Fatalf("助手导出请求不符: %+v", exports)
	}
	var wire exportRequestWire
	if err := json.Unmarshal(exports[0].Body, &wire); err != nil || wire.FormFormat != "doc+docx" || len(wire.FieldValues) == 0 {
		t.Fatalf("导出wire不符: %+v %v", wire, err)
	}
	reviewerRequests := reviewer.recorded()
	if len(reviewerRequests) != 1 {
		t.Fatalf("应只调用一次综合审核，实际%d", len(reviewerRequests))
	}
	audit := reviewerRequests[0]
	if audit.Method != http.MethodPost || audit.Path != "/v1/audits" || audit.Header.Get("Accept") != "application/x-ndjson" || audit.Header.Get("X-Reviewer-Platform") != "v1" || audit.Header.Get("Authorization") != "Bearer "+deepReviewerToken || len(audit.Header.Values("Cookie")) != 0 {
		t.Fatalf("综合审核出站头或路径不符: %+v", audit.Header)
	}
	var manifestMap map[string]any
	if err := json.Unmarshal(audit.ManifestRaw, &manifestMap); err != nil || len(manifestMap) != 5 || manifestMap["reviewProfile"] != deepReviewProfile || manifestMap["level"].(float64) != 0 || manifestMap["authorizeText"] != false || manifestMap["authorizeImages"] != false {
		t.Fatalf("manifest必须最小化且无模型授权: %s %v", audit.ManifestRaw, err)
	}
	for _, absent := range []string{"unit", "directory", "previous", "resumeKey", "visualRecheck"} {
		if _, present := manifestMap[absent]; present {
			t.Fatalf("草稿自查不得编造或透传%s", absent)
		}
	}
	if len(audit.Manifest.Attachments) != 2 || audit.Manifest.Attachments[0].ID != deepFormAttachment || audit.Manifest.Attachments[0].Kind != "filing_form" || audit.Manifest.Attachments[1].ID != deepReportAttachment || audit.Manifest.Attachments[1].Kind != "classification_report" {
		t.Fatalf("附件协议不符: %+v", audit.Manifest.Attachments)
	}
	if !bytesEqual(audit.Files[deepFormAttachment], form) || !bytesEqual(audit.Files[deepReportAttachment], report) || audit.FileNames[deepFormAttachment] != deepFormDOCXName || audit.FileNames[deepReportAttachment] != deepReportDOCXName {
		t.Fatal("审核服务收到的双件与助手导出解包字节或名称不符")
	}
	if len(audit.Files) != 2 {
		t.Fatal("DOC应忽略而不是送审")
	}
	// GET与POST同形；只读不写草稿、修订、幂等请求或原有检查/导入。
	detailResp := h.do(http.MethodGet, path+"/"+view.CheckID, "")
	if detailResp.Code != http.StatusOK || detailResp.Body.String() != response.Body.String() {
		t.Fatalf("GET未返回同一不可变检查: %d %s", detailResp.Code, detailResp.Body.String())
	}
	after := h.getTask(t, created.TaskID)
	if !reflect.DeepEqual(before, after) || len(h.store.tasks) != 1 || len(h.store.requests) != 1 || len(h.store.checks) != 0 || len(h.store.imports) != 0 || len(h.store.applications) != 0 || len(h.store.deepChecks) != 1 {
		t.Fatalf("深度自查必须只读，任务/修订/请求/既有归档发生变化: before=%+v after=%+v", before, after)
	}
}

func bytesEqual(left, right []byte) bool { return string(left) == string(right) }

func TestDeepCheckZeroFindingsCompleteIsNotPass(t *testing.T) {
	h, _, reviewer, _, _ := newDeepHarness(t, false)
	created := h.create(t, "op-deep-zero", "零问题不等于通过", generationContent, generationRV)
	response := h.do(http.MethodPost, deepCheckPath(created.TaskID), deepRequestBody(t, 1, nil))
	if response.Code != http.StatusCreated {
		t.Fatalf("完整执行且无公开问题应归档为complete: %d %s", response.Code, response.Body.String())
	}
	var view deepCheckView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil || view.Status != deepCheckComplete || len(view.Issues) != 0 || len(view.Conclusions) != 0 || len(view.Coverage.Gaps) != 0 || len(view.Coverage.Limitations) != 0 {
		t.Fatalf("零问题投影错误: %+v %v", view, err)
	}
	for _, forbidden := range []string{"\"passed\"", "\"approved\"", "\"verdict\"", "通过", "未发现问题"} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Fatalf("零问题不得表述为通过: %s", forbidden)
		}
	}
	if reviewer.count() != 1 || view.Kind != deepCheckKind {
		t.Fatal("应有独立技术检查记录而非审批结论")
	}
}

func TestDeepCheckPartialKeepsGapsAndDoesNotClaimPass(t *testing.T) {
	h, _, reviewer, _, _ := newDeepHarness(t, false)
	reviewer.set(deepPartialEvents(t), 0, "application/x-ndjson")
	created := h.create(t, "op-deep-partial", "部分覆盖", generationContent, generationRV)
	response := h.do(http.MethodPost, deepCheckPath(created.TaskID), deepRequestBody(t, 1, nil))
	if response.Code != http.StatusCreated {
		t.Fatalf("合法部分终态应保存并201: %d %s", response.Code, response.Body.String())
	}
	var view deepCheckView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Status != deepCheckPartial || view.Coverage.Status != deepCheckPartial || len(view.Issues) != 0 || len(view.Conclusions) != 0 || len(view.Coverage.Gaps) != 1 || len(view.Coverage.Limitations) != 1 || view.Coverage.Reviewed != 4 || view.Coverage.Unresolved != 1 {
		t.Fatalf("部分结果必须保留缺口且不能变为complete: %+v", view)
	}
	gap := view.Coverage.Gaps[0]
	if gap.Kind != "visual_unverified" || gap.Reason == "" || gap.AttachmentID != deepFormAttachment || gap.FileName != deepFormDOCXName || gap.Location == "" {
		t.Fatalf("未核验范围投影错误: %+v", gap)
	}
	if strings.Contains(response.Body.String(), "INTERNAL_") || strings.Contains(response.Body.String(), "deep-form-original") {
		t.Fatal("部分结果泄漏内部过程或原件正文")
	}
}

func TestDeepCheckInputAndAuthorizationBoundaries(t *testing.T) {
	h, assistant, reviewer, _, _ := newDeepHarness(t, true)
	created := h.create(t, "op-deep-boundary", "边界", generationContent, generationRV)
	path := deepCheckPath(created.TaskID)
	for _, body := range []string{
		`{}`, `{"expectedRevision":0}`, `{"expectedRevision":"1"}`, `{"expectedRevision":1,"operationId":"op"}`, `{"expectedRevision":1,"objectIndex":-1}`, `{"expectedRevision":1,"objectIndex":"0"}`, `{"expectedRevision":1,"objectIndex":1}`, `{`, `[]`,
	} {
		assertCode(t, h.do(http.MethodPost, path, body), http.StatusBadRequest, "invalid_input")
	}
	assertCode(t, h.do(http.MethodPost, path+"?model=1", deepRequestBody(t, 1, nil)), http.StatusBadRequest, "invalid_input")
	assertCode(t, h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+testUUID()+"/deep-checks", deepRequestBody(t, 1, nil)), http.StatusNotFound, "not_found")
	if assistant.count(http.MethodPost, "/v1/documents/export") != 0 || reviewer.count() != 0 {
		t.Fatal("非法请求不得触达生成或审核")
	}
	stale := h.do(http.MethodPost, path, deepRequestBody(t, 2, nil))
	assertCode(t, stale, http.StatusConflict, "revision_conflict")
	if reviewer.count() != 0 || assistant.count(http.MethodPost, "/v1/documents/export") != 0 {
		t.Fatal("过期修订不得调用导出或审核")
	}
	// 越权与跨任务统一404，且不调用任何提供方。
	fg := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if fg.Code != http.StatusCreated {
		t.Fatal(fg.Code, fg.Body.String())
	}
	var own deepCheckView
	_ = json.Unmarshal(fg.Body.Bytes(), &own)
	other := h.create(t, "op-deep-other-task", "另一任务", generationContent, generationRV)
	beforeReviewer, beforeExports := reviewer.count(), assistant.count(http.MethodPost, "/v1/documents/export")
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		assertCode(t, h.do(http.MethodGet, path+"/"+own.CheckID, ""), http.StatusNotFound, "not_found")
		assertCode(t, h.do(http.MethodGet, deepCheckPath(other.TaskID)+"/"+own.CheckID, ""), http.StatusNotFound, "not_found")
		assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusNotFound, "not_found")
	}
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodGet, path+"/"+testUUID(), ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, path+"/not-a-uuid", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, path+"/"+own.CheckID+"?x=1", ""), http.StatusBadRequest, "invalid_input")
	assertCode(t, h.do(http.MethodGet, deepCheckPath(other.TaskID)+"/"+own.CheckID, ""), http.StatusNotFound, "not_found")
	if reviewer.count() != beforeReviewer || assistant.count(http.MethodPost, "/v1/documents/export") != beforeExports {
		t.Fatal("越权或非法读取不得触达提供方")
	}
	h.setAnonymous()
	assertCode(t, h.do(http.MethodGet, path+"/"+own.CheckID, ""), http.StatusUnauthorized, "authentication_required")
	assertCode(t, h.do(http.MethodPost, path, deepRequestBody(t, 1, nil)), http.StatusUnauthorized, "authentication_required")
}

func TestDeepCheckHistorySurvivesTaskRevisionAdvance(t *testing.T) {
	h, _, reviewer, _, _ := newDeepHarness(t, true)
	created := h.create(t, "op-deep-history", "历史可读", generationContent, generationRV)
	path := deepCheckPath(created.TaskID)
	firstResp := h.do(http.MethodPost, path, deepRequestBody(t, 1, nil))
	if firstResp.Code != http.StatusCreated {
		t.Fatal(firstResp.Code, firstResp.Body.String())
	}
	var first deepCheckView
	_ = json.Unmarshal(firstResp.Body.Bytes(), &first)
	if saved := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/save", saveBody(t, "op-deep-history-save", 1, contentB, "manual", "之后继续编辑", generationRV)); saved.Code != http.StatusOK {
		t.Fatalf("保存任务失败: %d %s", saved.Code, saved.Body.String())
	}
	old := h.do(http.MethodGet, path+"/"+first.CheckID, "")
	if old.Code != http.StatusOK || old.Body.String() != firstResp.Body.String() {
		t.Fatalf("旧检查应保持原快照可读: %d %s", old.Code, old.Body.String())
	}
	var historical deepCheckView
	_ = json.Unmarshal(old.Body.Bytes(), &historical)
	if historical.Revision != 1 || historical.Status != deepCheckComplete {
		t.Fatalf("历史检查状态不应随任务前进改变: %+v", historical)
	}
	secondResp := h.do(http.MethodPost, path, deepRequestBody(t, 2, nil))
	if secondResp.Code != http.StatusCreated {
		t.Fatalf("新修订可发起独立检查: %d %s", secondResp.Code, secondResp.Body.String())
	}
	var second deepCheckView
	_ = json.Unmarshal(secondResp.Body.Bytes(), &second)
	if second.CheckID == first.CheckID || second.Revision != 2 || second.InputDigest == first.InputDigest || reviewer.count() != 2 {
		t.Fatalf("不同修订应形成独立检查记录: first=%+v second=%+v", first, second)
	}
}
