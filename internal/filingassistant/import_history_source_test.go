package filingassistant

import (
	"net/http"
	"strings"
	"testing"

	"grade-business/internal/access"
)

const historyImportRequest = `{"expectedRevision":1,"objectIndex":0,"filingId":"cccccccc-cccc-4ccc-8ccc-cccccccccccc","materialRevision":0,"attachmentId":"dddddddd-dddd-4ddd-8ddd-dddddddddddd"}`

// TestHistoryImportRequestBoundary 用途 核实历史来源必须明确选择且不能由请求覆盖可信元数据。
// 参数 t 为不连接外部服务的测试上下文。
// 返回值 无，非法请求、无权请求或未接入正式材料时创建作业即失败。
func TestHistoryImportRequestBoundary(t *testing.T) {
	h, reviewer, assistant, _ := newImportHarness(t)
	task := h.create(t, "op-history-boundary", "历史材料", importTaskContent, generationRV)
	path := importJobPath(task.TaskID)
	for _, extra := range []string{
		`"fileKey":"internal"`, `"fileName":"x.docx"`, `"materialKind":"filing_form"`,
		`"unitId":"fake"`, `"selectedAt":"2000-01-01"`, `"materialRevision":1`,
	} {
		request := strings.TrimSuffix(historyImportRequest, "}") + "," + extra + "}"
		assertCode(t, h.do(http.MethodPost, path, request), 400, "invalid_input")
	}
	for _, invalid := range []string{
		strings.Replace(historyImportRequest, `"objectIndex":0,`, "", 1),
		strings.Replace(historyImportRequest, `"materialRevision":0,`, "", 1),
		strings.Replace(historyImportRequest, `"materialRevision":0`, `"materialRevision":-1`, 1),
		strings.Replace(historyImportRequest, `"objectIndex":0`, `"objectIndex":2`, 1),
		strings.Replace(historyImportRequest, "dddddddd", "not-uuid", 1),
	} {
		assertCode(t, h.do(http.MethodPost, path, invalid), 400, "invalid_input")
	}
	h.setActor(access.Principal{ID: ownerB, Role: access.Operator, SubjectID: unitA})
	assertCode(t, h.do(http.MethodPost, path, historyImportRequest), 404, "not_found")
	h.setActor(access.Principal{ID: ownerA, Role: access.Operator, SubjectID: unitA})
	stale := strings.Replace(historyImportRequest, `"expectedRevision":1`, `"expectedRevision":2`, 1)
	assertCode(t, h.do(http.MethodPost, path, stale), 409, "revision_conflict")
	if len(h.store.importJobs) != 0 || reviewer.count() != 0 ||
		len(assistant.recorded(http.MethodPost, "/v1/documents/extraction-proposals")) != 0 {
		t.Fatal("未明确授权的来源不得排队或调用取证映射")
	}
}
