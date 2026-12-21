package filingassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"grade-business/internal/access"
)

// postSubmissionCheck 用途 从正式页面协议发送待核验文件或当前附件标识。
// 参数 t 为测试上下文，h 为登录环境，fields 为引用，form、report 为可选双件，suffix 为报告扩展名。
// 返回值 核验请求的原始响应。
func postSubmissionCheck(t *testing.T, h *testHarness, fields map[string]string,
	form, report []byte, suffix string,
) *httptest.ResponseRecorder {
	t.Helper()
	var data bytes.Buffer
	writer := multipart.NewWriter(&data)
	for key, value := range fields {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []struct {
		kind, name string
		body       []byte
	}{
		{"filingForm", "实际表.docx", form}, {"classificationReport", "实际报告" + suffix, report},
	} {
		if file.body == nil {
			continue
		}
		part, err := writer.CreateFormFile(file.kind, file.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(file.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return h.doMultipart("/api/operator/filing-assistant/submission-checks", &data, writer.FormDataContentType())
}

// prepareSubmissionCheck 用途 生成同一归档下可替换的两份真实 DOCX 并冻结清单。
// 参数 t 为测试上下文，h 提供当前用户及任务存储，text 为合成备案表原文。
// 返回值 清单引用、两份归档原件。
func prepareSubmissionCheck(t *testing.T, h *testHarness, text string) (map[string]string, []byte, []byte) {
	t.Helper()
	id := h.create(t, "op-check-actual-pair", "合成材料核验", generationContent, generationRV).TaskID
	archive, form, report := deepArchive(t, text, "教务系统保护等级为第二级", true)
	_, err := h.service.store.createExportCheck(t.Context(), h.actor.SubjectID, h.actor.ID, storedCheck{
		TaskID: id, Kind: checkKindExport, Revision: 1, ResourceVersion: generationRV,
		InputDigest: digestBytes([]byte("synthetic")), ResultDigest: digestBytes(archive),
	}, bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	response := h.do("POST", handoffPath(id), deepRequestBody(t, 1, nil))
	var view handoffView
	if response.Code != 201 || json.Unmarshal(response.Body.Bytes(), &view) != nil {
		t.Fatal(response.Body.String())
	}
	return map[string]string{"taskId": id, "handoffId": view.HandoffID}, form, report
}

// TestSubmissionCheckSelectedPair 用途 核验真实双件摘要、字段定位和原文差异，防止旧检查冒充本次结果。
// 参数 t 为本地无数据库测试上下文。
// 返回值 无，发生写入、泄露或差异被覆盖时失败。
func TestSubmissionCheckSelectedPair(t *testing.T) {
	h := newTestHarness(t)
	h.actor.Subject = "测试单位"
	fields, form, report := prepareSubmissionCheck(t, h, "系统名称：教务系统")
	changed := testDOCX(t, "新系统保护等级为第三级")
	result := postSubmissionCheck(t, h, fields, form, changed, ".docx")
	if result.Code != 200 || result.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("核验失败：%d %s", result.Code, result.Body)
	}
	var pair struct {
		Documents []struct {
			Kind, Status, ExportDigest, ActualDigest string
			Differences                              []struct {
				Paragraph        int
				Exported, Actual string
			}
			Fields []struct {
				Label     string
				Paragraph int
			}
		}
	}
	if err := json.Unmarshal(result.Body.Bytes(), &pair); err != nil || len(pair.Documents) != 2 {
		t.Fatal(result.Body)
	}
	a, b := pair.Documents[0], pair.Documents[1]
	if a.Kind != "filing_form" || a.Status != "identical" || a.ExportDigest != digestBytes(form) ||
		a.ActualDigest != a.ExportDigest || len(a.Fields) == 0 || a.Fields[0].Label != "系统名称" {
		t.Fatal(result.Body)
	}
	if b.Kind != "classification_report" || b.Status != "changed" || b.ExportDigest != digestBytes(report) ||
		b.ActualDigest != digestBytes(changed) || len(b.Differences) != 1 || b.Differences[0].Paragraph != 1 ||
		b.Differences[0].Exported != "教务系统保护等级为第二级" || b.Differences[0].Actual != "新系统保护等级为第三级" {
		t.Fatal(result.Body)
	}
	if len(h.store.checks) != 1 || len(h.store.handoffs) != 1 || len(h.store.imports) != 0 ||
		h.getTask(t, fields["taskId"]).CurrentRevision != 1 {
		t.Fatal("核验不得写入任务或生成新归档")
	}
}

// TestSubmissionCheckManualAndSwapped 用途 区分错放类别、扫描件、同字异文件与无可用正文。
// 参数 t 为本地无数据库测试上下文。
// 返回值 无，不可靠材料被当作一致或未展示双摘要时失败。
func TestSubmissionCheckManualAndSwapped(t *testing.T) {
	h := newTestHarness(t)
	h.actor.Subject = "测试单位"
	fields, form, report := prepareSubmissionCheck(t, h, "系统名称：教务系统")
	for _, tc := range []struct {
		data           []byte
		suffix, status string
	}{
		{form, ".docx", "wrong_kind"}, {[]byte("%PDF-scan"), ".pdf", "manual"},
		{[]byte("old"), ".doc", "manual"}, {testDOCX(t, ""), ".docx", "manual"},
		{testDOCX(t, "教务系统保护等级为第二级</w:t><w:t>"), ".docx", "manual"},
	} {
		result := postSubmissionCheck(t, h, fields, form, tc.data, tc.suffix)
		if result.Code != 200 || !strings.Contains(result.Body.String(), `"status":"`+tc.status+`"`) ||
			!strings.Contains(result.Body.String(), digestBytes(report)) ||
			!strings.Contains(result.Body.String(), digestBytes(tc.data)) {
			t.Fatal(result.Body)
		}
	}
}

// TestSubmissionCheckScopeAndVersion 用途 防止跨账号、残缺引用、过期清单和冒用归属。
// 参数 t 为本地无数据库测试上下文。
// 返回值 无，发生未授权读取或旧结果复用时失败。
func TestSubmissionCheckScopeAndVersion(t *testing.T) {
	h := newTestHarness(t)
	h.actor.Subject = "测试单位"
	fields, form, report := prepareSubmissionCheck(t, h, "系统名称：教务系统")
	for _, actor := range []access.Principal{
		{ID: ownerB, Role: access.Operator, SubjectID: unitA, Subject: "测试单位"},
		{ID: ownerA, Role: access.Operator, SubjectID: unitB, Subject: "测试单位"},
		{ID: ownerA, Role: access.Regulator, SubjectID: unitA, Subject: "测试单位"},
	} {
		original := h.actor
		h.setActor(actor)
		result := postSubmissionCheck(t, h, fields, form, report, ".docx")
		if result.Code != 404 && result.Code != 403 || strings.Contains(result.Body.String(), digestBytes(form)) {
			t.Fatal(result.Body)
		}
		h.setActor(original)
	}
	missing := postSubmissionCheck(t, h, fields, nil, report, ".docx")
	if missing.Code != 400 {
		t.Fatalf("缺件请求 %d", missing.Code)
	}
	fields["owner"] = ownerA
	if result := postSubmissionCheck(t, h, fields, form, report, ".docx"); result.Code != 400 {
		t.Fatal(result.Body)
	}
	delete(fields, "owner")
	taskID := fields["taskId"]
	archiveMemoryExport(t, h, taskID, unitA, ownerA, 1, 0, generationRV, checkKindExport, h.store.now().Add(1))
	if result := postSubmissionCheck(t, h, fields, form, report, ".docx"); result.Code != 409 {
		t.Fatal(result.Body)
	}
	h.store.tasks[taskID].current++
	if result := postSubmissionCheck(t, h, fields, form, report, ".docx"); result.Code != 409 {
		t.Fatal(result.Body)
	}
}

// latestExportLocked 用途 按冻结时相同的顺序定位最近一份导出。
// 参数 unitID、ownerID 为归属，command 为任务和对象版本，调用方持有内存锁。
// 返回值 最新导出记录或缺少同版导出的错误。
func (m *memoryStore) latestExportLocked(unitID, ownerID string, command handoffCreateCommand) (storedCheck, error) {
	var latest *storedCheck
	for _, item := range m.checks {
		check := item.check
		if item.unitID != unitID || item.ownerID != ownerID || check.TaskID != command.TaskID ||
			check.Kind != checkKindExport || check.Revision != command.Revision ||
			check.ObjectIndex != command.ObjectIndex || check.ResourceVersion != command.ResourceVersion {
			continue
		}
		if latest == nil || check.CreatedAt.After(latest.CreatedAt) || (check.CreatedAt.Equal(latest.CreatedAt) && check.ID > latest.ID) {
			copyCheck := check
			latest = &copyCheck
		}
	}
	if latest == nil {
		return storedCheck{}, errExportRequired
	}

	return *latest, nil
}

// latestExport 用途 模拟归档查询的归属和版本约束。
// 参数 忽略请求上下文，unitID、ownerID 为归属，command 为任务和对象版本。
// 返回值 最新导出或缺少导出的错误。
func (m *memoryStore) latestExport(_ context.Context, unitID, ownerID string, command handoffCreateCommand) (storedCheck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.latestExportLocked(unitID, ownerID, command)
}

// submissionLink 用途 仅在测试用户的办件关联唯一时找到归档来源。
// 参数 忽略请求上下文，unitID、ownerID 为归属，filingID 为原办件。
// 返回值 唯一关联或来源不明的错误。
func (m *memoryStore) submissionLink(_ context.Context, unitID, ownerID, filingID string) (formalLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var found []formalLink
	for _, item := range m.formalLinks {
		if item.unitID == unitID && item.ownerID == ownerID && item.link.FilingID == filingID {
			found = append(found, item.link)
		}
	}
	if len(found) != 1 {
		return formalLink{}, errNotFound
	}
	return found[0], nil
}

// TestSubmissionCheckLongParagraphEvidence 用途 保留长文中的字段和首个差异，不因截断误导用户。
// 参数 t 为本地无数据库测试上下文。
// 返回值 无，长段关键值缺失、差异被截去或原文无限量返回时失败。
func TestSubmissionCheckLongParagraphEvidence(t *testing.T) {
	h := newTestHarness(t)
	h.actor.Subject = "测试单位"
	prefix := strings.Repeat("前文", 90)
	suffix := strings.Repeat("后文", 120)
	before := prefix + "教务系统" + suffix + "甲"
	after := prefix + "教务系统" + suffix + "乙"
	fields, _, report := prepareSubmissionCheck(t, h, before)
	result := postSubmissionCheck(t, h, fields, testDOCX(t, after), report, ".docx")
	var pair struct {
		Documents []struct {
			Fields, Differences []struct{ Exported, Actual string }
		}
	}
	if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &pair) != nil ||
		len(pair.Documents) != 2 || len(pair.Documents[0].Fields) == 0 || len(pair.Documents[0].Differences) != 1 {
		t.Fatal(result.Body)
	}
	doc := pair.Documents[0]
	if !strings.Contains(doc.Fields[0].Exported, "教务系统") || !strings.HasSuffix(doc.Differences[0].Exported, "甲") ||
		!strings.HasSuffix(doc.Differences[0].Actual, "乙") || strings.Contains(result.Body.String(), prefix) {
		t.Fatal("证据未在关键处截取", result.Body)
	}
}

// TestSubmissionCheckLimit 用途 阻止单件超限及损坏压缩包被误判可比。
// 参数 t 为本地无数据库测试上下文。
// 返回值 无，超限文件未拒绝或损坏 DOCX 被推断为有效原文时失败。
func TestSubmissionCheckLimit(t *testing.T) {
	h := newTestHarness(t)
	h.actor.Subject = "测试单位"
	fields, form, _ := prepareSubmissionCheck(t, h, "系统名称：教务系统")
	over := postSubmissionCheck(t, h, fields, form, make([]byte, (20<<20)+1), ".docx")
	if over.Code != 413 {
		t.Fatalf("超限件 %d %s", over.Code, over.Body)
	}
	invalid := postSubmissionCheck(t, h, fields, form, []byte("PK-invalid"), ".docx")
	if invalid.Code != 200 || !strings.Contains(invalid.Body.String(), `"status":"manual"`) {
		t.Fatal(invalid.Body)
	}
}
