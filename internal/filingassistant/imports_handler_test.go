package filingassistant

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func uploadImport(t *testing.T, h *testHarness, taskID, requestJSON, fileName string, original []byte) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := importMultipartRequest(t, requestJSON, fileName, original)
	return h.doMultipart("/api/operator/filing-assistant/tasks/"+taskID+"/imports", body, contentType)
}

func TestImportProposalFixtureContract(t *testing.T) {
	raw := importTestProposals(t, generationRV)
	parsed, err := parseProposalResponse(raw, generationRV, "extracted")
	if err != nil {
		t.Fatalf("fixture 不符合候选协议: %v raw=%s", err, raw)
	}
	if parsed.Counts.Total != 10 {
		t.Fatalf("fixture total=%d", parsed.Counts.Total)
	}
}

func mustImportView(t *testing.T, response *httptest.ResponseRecorder) importView {
	t.Helper()
	if response.Code != http.StatusCreated {
		t.Fatalf("创建导入返回 HTTP %d: %s", response.Code, response.Body.String())
	}
	var view importView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func parsedProposal(t *testing.T, view importView) extractionProposalResponse {
	t.Helper()
	proposal, err := parseProposalResponse(view.Proposal, view.ResourceVersion, view.ExtractionStatus)
	if err != nil {
		t.Fatalf("导入响应 proposal 不是有效映射协议: %v", err)
	}
	return proposal
}

func TestImportCreateAndReadbacks(t *testing.T) {
	h, reviewer, assistant, original := newImportHarness(t)
	created := h.create(t, "op-import-create", "材料导入", importTaskContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	response := uploadImport(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "filing-form.docx", original)
	view := mustImportView(t, response)
	if !uuidRE.MatchString(view.ImportID) || view.TaskID != created.TaskID || view.Revision != 1 || view.ObjectIndex != 0 ||
		view.MaterialKind != "filing_form" || view.FileName != "filing-form.docx" || view.FileDigest != digestBytes(original) ||
		view.ExtractionStatus != "extracted" || view.ReviewerRevision != "review-build-test-01" ||
		view.ResourceVersion != generationRV || view.GuideVersion != "2026.2" || view.MappingVersion != "2026.12.1" || view.CreatedAt.IsZero() {
		t.Fatalf("导入元数据不完整: %+v", view)
	}
	proposal := parsedProposal(t, view)
	if proposal.Counts.Total != 10 || proposal.Counts.Ready != 8 || proposal.Counts.NeedsReview != 1 || proposal.Counts.Unsupported != 1 || len(proposal.Proposals) != 10 {
		t.Fatalf("候选计数或列表未保留: %+v", proposal.Counts)
	}
	unitProposal := proposal.Proposals[0]
	if unitProposal.ItemID != "p-unit" || unitProposal.Status != "ready" || unitProposal.TargetScope != "unit" ||
		len(unitProposal.MappedFields) != 3 || unitProposal.MappedFields[2].FieldID != "report_sign_unit" ||
		len(unitProposal.Evidence) != 1 || unitProposal.SourceStatus != "extracted" {
		t.Fatalf("候选完整结构未保留: %+v", unitProposal)
	}
	if len(reviewer.recorded()) != 1 {
		t.Fatalf("应调用审核取证一次，实际 %d", len(reviewer.recorded()))
	}
	reviewerRequest := reviewer.recorded()[0]
	if reviewerRequest.Header.Get("Authorization") != "Bearer "+importReviewerToken || reviewerRequest.Header.Get("Cookie") != "" {
		t.Fatal("审核出站凭据或 Cookie 边界错误")
	}
	if reviewerRequest.Request.ContractVersion != importExtractionContract || reviewerRequest.Request.MaterialKind != "filing_form" ||
		reviewerRequest.Request.FormatScope != importExtractionFormat || len(reviewerRequest.Request.ObjectHints) != 1 ||
		reviewerRequest.Request.ObjectHints[0].Ref != "object:0" || reviewerRequest.Request.ObjectHints[0].Name != "教务系统" {
		t.Fatalf("审核取证请求或对象线索错误: %+v", reviewerRequest.Request)
	}
	if !bytes.Equal(reviewerRequest.Original, original) || reviewerRequest.FileName != "filing-form.docx" {
		t.Fatal("审核端未收到逐字节一致的单个原件或文件名")
	}
	proposalCalls := assistant.recorded(http.MethodPost, "/v1/documents/extraction-proposals")
	if len(proposalCalls) != 1 {
		t.Fatalf("应调用助手映射一次，实际 %d", len(proposalCalls))
	}
	if proposalCalls[0].Header.Get(assistantResourceVersionHeader) != generationRV ||
		proposalCalls[0].Header.Get("Authorization") != "Bearer "+generationToken || proposalCalls[0].Header.Get("Cookie") != "" {
		t.Fatal("映射请求的固定版本、令牌或 Cookie 边界错误")
	}
	if !bytes.Equal(proposalCalls[0].Body, reviewer.raw) {
		t.Fatal("助手必须收到审核端原始提取结果，不得夹带平台重写或用户值")
	}
	if len(assistant.recorded(http.MethodGet, "/v1/guides")) != 0 || len(assistant.recorded(http.MethodPost, "/v1/documents/preflight")) != 0 {
		t.Fatal("导入不应额外调用指引、预检、审核或模型流程")
	}
	read := h.do(http.MethodGet, base+"/imports/"+view.ImportID, "")
	if read.Code != http.StatusOK {
		t.Fatalf("读取导入失败: %d %s", read.Code, read.Body.String())
	}
	var readView importView
	if err := json.Unmarshal(read.Body.Bytes(), &readView); err != nil {
		t.Fatal(err)
	}
	if readView.AdoptionStatus != adoptionNeverApplied || readView.AppliedRevision != nil || readView.AppliedAt != nil || readView.UndoneRevision != nil || readView.UndoneAt != nil {
		t.Fatalf("未采纳导入详情状态错误: %+v", readView)
	}
	if createdMap := decodeMap(t, response); createdMap["adoptionStatus"] != nil {
		t.Fatal("POST 创建响应不应新增采纳状态字段")
	}
	readView.AdoptionStatus = ""
	withoutAdoption, _ := json.Marshal(readView)
	assertGoldenJSON(t, "创建与读取导入", withoutAdoption, response.Body.Bytes())
	originalResponse := h.do(http.MethodGet, base+"/imports/"+view.ImportID+"/original", "")
	if originalResponse.Code != http.StatusOK || !bytes.Equal(originalResponse.Body.Bytes(), original) ||
		originalResponse.Header().Get("Content-Type") != docxMediaType ||
		!strings.Contains(originalResponse.Header().Get("Content-Disposition"), `filename="original.docx"`) {
		t.Fatalf("原件下载不安全或内容不符: %d %q %s", originalResponse.Code, originalResponse.Header().Get("Content-Disposition"), originalResponse.Body.String())
	}
	if strings.Contains(read.Body.String(), "import-original") || strings.Contains(originalResponse.Header().Get("Content-Disposition"), "filing-form") {
		t.Fatal("普通导入元数据或下载头不应泄露文件名以外的原件正文")
	}
	if detail := h.getTask(t, created.TaskID); detail.CurrentRevision != 1 {
		t.Fatal("仅导入不得改动任务修订")
	}
	// 显式 objectIndex=1，上传文件名带路径和中文，只保留安全基名；分类报告使用独立材料类别。
	reviewer.raw = []byte(`{"contractVersion":"extraction.v1","materialKind":"classification_report","formatScope":"docx_2025","status":"partial","items":[],"unsupportedReasons":["首版暂不支持该章节"]}`)
	assistant.rawProposal = bytes.Replace(assistant.rawProposal, []byte(`"extractionStatus":"extracted"`), []byte(`"extractionStatus":"partial"`), 1)
	second := uploadImport(t, h, created.TaskID, importRequestJSON(1, "classification_report", intPointer(1)), "C:\\fakepath\\定级报告.docx", original)
	secondView := mustImportView(t, second)
	if secondView.ObjectIndex != 1 || secondView.MaterialKind != "classification_report" || secondView.FileName != "定级报告.docx" || secondView.ExtractionStatus != "partial" {
		t.Fatalf("分类报告或对象线索处理错误: %+v", secondView)
	}
	if len(reviewer.recorded()) != 2 || reviewer.recorded()[1].Request.MaterialKind != "classification_report" ||
		len(reviewer.recorded()[1].Request.ObjectHints) != 1 || reviewer.recorded()[1].Request.ObjectHints[0].Ref != "object:1" ||
		reviewer.recorded()[1].Request.ObjectHints[0].Name != "图书系统" || reviewer.recorded()[1].FileName != "定级报告.docx" {
		t.Fatalf("第二对象或材料类别线索错误: %+v", reviewer.recorded()[1])
	}
	if view.ImportID == secondView.ImportID || len(h.store.imports) != 2 {
		t.Fatal("每次成功导入应有独立归档编号")
	}
}

func TestImportRejectsInvalidUploadsBeforeProviders(t *testing.T) {
	h, reviewer, assistant, original := newImportHarness(t)
	created := h.create(t, "op-import-invalid", "非法上传", importTaskContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/imports"
	validRequest := importRequestJSON(1, "filing_form", nil)
	assertCode(t, h.do(http.MethodPost, base, `{}`), http.StatusBadRequest, "invalid_input")
	for _, request := range []string{
		`{}`,
		`{"expectedRevision":0,"materialKind":"filing_form"}`,
		`{"expectedRevision":"1","materialKind":"filing_form"}`,
		`{"expectedRevision":1}`,
		`{"expectedRevision":1,"materialKind":"grading_report"}`,
		`{"expectedRevision":1,"materialKind":"filing_form","objectIndex":-1}`,
		`{"expectedRevision":1,"materialKind":"filing_form","objectIndex":2}`,
		`{"expectedRevision":1,"materialKind":"filing_form","ownerUserId":"other"}`,
	} {
		response := uploadImport(t, h, created.TaskID, request, "a.docx", original)
		payload := assertCode(t, response, http.StatusBadRequest, "invalid_input")
		if strings.Contains(response.Body.String(), "ownerUserId") || strings.Contains(payload["message"].(string), "other") {
			t.Fatal("畸形上传请求不得回显输入")
		}
	}
	for _, tc := range []struct {
		name, fileName string
		data           []byte
		status         int
		code           string
	}{
		{"非DOCX扩展名", "a.txt", original, http.StatusBadRequest, "invalid_document"},
		{"空文件", "empty.docx", []byte{}, http.StatusBadRequest, "invalid_document"},
		{"伪ZIP头", "fake.docx", []byte("not-a-zip"), http.StatusBadRequest, "invalid_document"},
		{"空ZIP头不足", "short.docx", []byte("PK"), http.StatusBadRequest, "invalid_document"},
		{"空基名", "..\\..\\", original, http.StatusBadRequest, "invalid_document"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertCode(t, uploadImport(t, h, created.TaskID, validRequest, tc.fileName, tc.data), tc.status, tc.code)
		})
	}
	// multipart 多余部件（即使请求 JSON 本身有效）必须拒绝。
	var extra bytes.Buffer
	writer := multipart.NewWriter(&extra)
	_ = writer.WriteField("request", validRequest)
	_ = writer.WriteField("extra", "no")
	part, _ := writer.CreateFormFile("original", "a.docx")
	_, _ = part.Write(original)
	_ = writer.Close()
	assertCode(t, h.doMultipart(base, &extra, writer.FormDataContentType()), http.StatusBadRequest, "invalid_input")
	// 过期基准在调用审核端前拒绝。
	assertCode(t, uploadImport(t, h, created.TaskID, importRequestJSON(2, "filing_form", nil), "a.docx", original), http.StatusConflict, "revision_conflict")
	if len(reviewer.recorded()) != 0 || len(assistant.recorded(http.MethodPost, "/v1/documents/extraction-proposals")) != 0 || len(h.store.imports) != 0 {
		t.Fatal("被拒绝的上传不得触达审核/助手，也不得留下导入记录")
	}
	// 超过20MiB原件由平台限额直接拒绝，不进入取证。
	overSize := bytes.Repeat([]byte{'a'}, maxOriginalDocumentBytes+1)
	assertCode(t, uploadImport(t, h, created.TaskID, validRequest, "large.docx", overSize), http.StatusRequestEntityTooLarge, "too_large")
	if len(reviewer.recorded()) != 0 || len(h.store.imports) != 0 {
		t.Fatal("超限原件不得进入审核或归档")
	}
}

func TestImportProviderFailuresAndFixedVersion(t *testing.T) {
	h, reviewer, assistant, original := newImportHarness(t)
	created := h.create(t, "op-import-errors", "上游错误", importTaskContent, generationRV)
	request := importRequestJSON(1, "filing_form", nil)
	// 审核端错误映射；每种失败均无候选/导入/助手调用。
	for _, tc := range []struct {
		upstream, platform int
		code               string
	}{
		{http.StatusTooManyRequests, http.StatusTooManyRequests, "extraction_busy"},
		{http.StatusServiceUnavailable, http.StatusServiceUnavailable, "extraction_unavailable"},
		{http.StatusGatewayTimeout, http.StatusGatewayTimeout, "extraction_timeout"},
		{http.StatusBadGateway, http.StatusBadGateway, "extraction_failed"},
		{http.StatusBadRequest, http.StatusBadRequest, "invalid_document"},
	} {
		reviewer.status = tc.upstream
		response := uploadImport(t, h, created.TaskID, request, "a.docx", original)
		payload := assertCode(t, response, tc.platform, tc.code)
		if strings.Contains(payload["message"].(string), "模拟审核取证故障") || strings.Contains(response.Body.String(), "a.docx") {
			t.Fatal("上游错误原文或文件名不得回显")
		}
	}
	reviewer.status = 0
	if len(assistant.recorded(http.MethodPost, "/v1/documents/extraction-proposals")) != 0 || len(h.store.imports) != 0 {
		t.Fatal("审核失败不得调用映射或保存假候选")
	}
	// 审核端返回错误协议/材料或对象越界线索：不得转发为成功。
	goodReviewerRaw := reviewer.raw
	for _, raw := range [][]byte{
		[]byte(`not-json`),
		[]byte(`{"contractVersion":"extraction.v0","materialKind":"filing_form","formatScope":"docx_2025","status":"extracted","items":[]}`),
		[]byte(`{"contractVersion":"extraction.v1","materialKind":"classification_report","formatScope":"docx_2025","status":"extracted","items":[]}`),
		[]byte(`{"contractVersion":"extraction.v1","materialKind":"filing_form","formatScope":"docx_2025","status":"extracted","items":[{"ownership":{"scope":"object","objectHintRef":"object:1"}}]}`),
	} {
		reviewer.raw = raw
		assertCode(t, uploadImport(t, h, created.TaskID, request, "a.docx", original), http.StatusBadGateway, "extraction_failed")
	}
	reviewer.raw = goodReviewerRaw
	// 助手映射错误 503/504/502 及协议/版本不符均不得保存候选。
	for _, tc := range []struct {
		status        int
		problem, code string
		platform      int
	}{
		{http.StatusServiceUnavailable, "resources_unavailable", "assistant_unavailable", http.StatusServiceUnavailable},
		{http.StatusGatewayTimeout, "", "assistant_timeout", http.StatusGatewayTimeout},
		{http.StatusBadGateway, "", "assistant_failed", http.StatusBadGateway},
		{http.StatusOK, "", "resource_version_mismatch", http.StatusConflict},
	} {
		assistant.proposalStatus = tc.status
		assistant.proposalProblemCode = tc.problem
		if tc.code == "resource_version_mismatch" {
			assistant.proposalStatus = 0
			badProposal := bytes.Replace(assistant.rawProposal, []byte(generationRV), []byte(generationRVOld), 1)
			assistant.rawProposal = badProposal
		}
		payload := assertCode(t, uploadImport(t, h, created.TaskID, request, "a.docx", original), tc.platform, tc.code)
		if strings.Contains(payload["message"].(string), "resources_unavailable") || strings.Contains(payload["message"].(string), generationRVOld) {
			t.Fatal("助手内部错误或版本信息不得回显")
		}
	}
	// 助手忽略版本头返回旧/其它 resourceVersion 也必须被平台拒绝。
	assistant.rawProposal = importTestProposals(t, generationRVOld)
	assertCode(t, uploadImport(t, h, created.TaskID, request, "a.docx", original), http.StatusConflict, "resource_version_mismatch")
	// 结构或计数不一致的映射响应按异常拒绝。
	assistant.rawProposal = bytes.Replace(importTestProposals(t, generationRV), []byte(`"ready":8`), []byte(`"ready":7`), 1)
	assertCode(t, uploadImport(t, h, created.TaskID, request, "a.docx", original), http.StatusBadGateway, "assistant_failed")
	if len(h.store.imports) != 0 {
		t.Fatal("任何提供方失败都不应归档导入或候选")
	}
	// 助手自身返回资源版本冲突同样映射为409。
	assistant.rawProposal = importTestProposals(t, generationRV)
	assistant.currentRV = generationRVOld
	assertCode(t, uploadImport(t, h, created.TaskID, request, "a.docx", original), http.StatusConflict, "resource_version_mismatch")
	if len(h.store.imports) != 0 {
		t.Fatal("版本冲突不得留下候选")
	}
}

func TestImportOptionalConfiguration(t *testing.T) {
	// 未配置审核取证：仅依赖它的导入/采纳端点返回明确503；任务保存仍可用。
	h := newTestHarness(t)
	created := h.create(t, "op-import-disabled-reviewer", "未配置审核", importTaskContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	original := testDOCX(t, "none")
	assertCode(t, uploadImport(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "a.docx", original), http.StatusServiceUnavailable, "reviewer_unavailable")
	missingImport := testUUID()
	for _, action := range []string{"apply", "undo"} {
		body := mustEncode(t, map[string]any{"expectedRevision": 1, "operationId": "op-disabled-" + action, "selections": []map[string]any{{"proposalId": "p-unit"}}})
		if action == "undo" {
			body = mustEncode(t, map[string]any{"expectedRevision": 1, "operationId": "op-disabled-undo"})
		}
		assertCode(t, h.do(http.MethodPost, base+"/imports/"+missingImport+"/"+action, body), http.StatusServiceUnavailable, "reviewer_unavailable")
	}
	assertCode(t, h.do(http.MethodGet, base+"/imports/"+missingImport, ""), http.StatusNotFound, "not_found")
	if h.getTask(t, created.TaskID).CurrentRevision != 1 {
		t.Fatal("可选审核服务关闭不得影响任务保存或读取")
	}
	// 审核可用但助手未配置：导入读取/映射失败503，不保存候选。
	h2 := newTestHarness(t)
	reviewer := newFakeReviewer(t)
	h2.service.reviewer = reviewer.client()
	created2 := h2.create(t, "op-import-disabled-assistant", "未配置助手", importTaskContent, generationRV)
	assertCode(t, uploadImport(t, h2, created2.TaskID, importRequestJSON(1, "filing_form", nil), "a.docx", original), http.StatusServiceUnavailable, "assistant_unavailable")
	if reviewer.count() != 0 || len(h2.store.imports) != 0 {
		t.Fatal("助手未配置时不应先上传给审核或留下导入")
	}
}

func TestImportOwnershipAndOriginalDownloadIsolation(t *testing.T) {
	h, reviewer, assistant, created, imported, _ := createImportedTask(t)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/imports/" + imported.ImportID
	reviewerCalls, assistantCalls := reviewer.count(), len(assistant.requests)
	missing := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/imports/"+testUUID(), "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("不存在导入应返回404: %d", missing.Code)
	}
	applyBody := applyRequestBody(t, 1, "op-import-foreign-apply", "p-object")
	undoBody := mustEncode(t, map[string]any{"expectedRevision": 1, "operationId": "op-import-foreign-undo"})
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		for _, item := range []struct{ method, path, body string }{
			{http.MethodGet, base, ""},
			{http.MethodGet, base + "/original", ""},
			{http.MethodPost, base + "/apply", applyBody},
			{http.MethodPost, base + "/undo", undoBody},
		} {
			response := h.do(item.method, item.path, item.body)
			assertCode(t, response, http.StatusNotFound, "not_found")
			if response.Body.String() != missing.Body.String() {
				t.Fatal("越权响应不得泄露导入、原件或采纳存在性")
			}
		}
	}
	h.setActor(accessPrincipal(ownerA, unitA))
	if reviewer.count() != reviewerCalls || len(assistant.requests) != assistantCalls || len(h.store.applications) != 0 || h.getTask(t, created.TaskID).CurrentRevision != 1 {
		t.Fatal("越权查询/采纳/撤销不得触达提供方、写入版本或下载原件")
	}
	second := h.create(t, "op-import-cross-task", "另一任务", importTaskContent, generationRV)
	assertCode(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+second.TaskID+"/imports/"+imported.ImportID, ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+second.TaskID+"/imports/"+imported.ImportID+"/original", ""), http.StatusNotFound, "not_found")
	assertCode(t, postImportAction(t, h, second.TaskID, imported.ImportID, "apply", applyRequestBody(t, 1, "op-import-cross-task-apply", "p-object")), http.StatusNotFound, "not_found")
}
