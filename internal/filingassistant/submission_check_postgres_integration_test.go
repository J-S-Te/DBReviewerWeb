package filingassistant

import (
	"bytes"
	"mime/multipart"
	"strings"
	"testing"
)

// TestSubmissionCheckPostgres 用途 通过真实会话、加密归档、正式草稿和附件替换验证核验范围。
// 参数 t 为显式指定的隔离 PostgreSQL 与独立原件目录。
// 返回值 无，核验触发写入、错配附件、复用旧版本或意外调用审核时失败。
func TestSubmissionCheckPostgres(t *testing.T) {
	h, pool, _, reviewer := newHistoryImportHarness(t)
	if err := pool.QueryRow(t.Context(), `SELECT id::text FROM access_accounts
 WHERE subject_id=$1 AND role_code='ROLE_OPERATOR'`, unitA).Scan(&h.actor.ID); err != nil {
		t.Fatal(err)
	}
	reference, form, report := prepareSubmissionCheck(t, h, "系统名称：教务系统")
	first := postSubmissionCheck(t, h, reference, form, report, ".docx")
	if first.Code != 200 || strings.Count(first.Body.String(), `"status":"identical"`) != 2 {
		t.Fatalf("清单核验 %d %s", first.Code, first.Body)
	}
	draft := h.do("POST", "/api/v1/operator/filings", `{"systemName":"教务系统","level":"2"}`)
	if draft.Code != 201 {
		t.Fatalf("草稿 %d %s", draft.Code, draft.Body)
	}
	id := decodeMap(t, draft)["id"].(string)
	linked := h.do("POST", formalPath(reference["taskId"]), formalBody(t, 0, id, nil))
	if linked.Code != 201 {
		t.Fatalf("关联 %d %s", linked.Code, linked.Body)
	}
	fields := map[string]string{"filingId": id, "expectedVersion": "3",
		"filingFormId":           uploadCheckPDF(t, h, id, "filing_form", "A"),
		"classificationReportId": uploadCheckPDF(t, h, id, "classification_report", "B")}
	response := postSubmissionCheck(t, h, fields, nil, nil, "")
	if response.Code != 200 || strings.Count(response.Body.String(), `"status":"manual"`) != 2 ||
		!strings.Contains(response.Body.String(), digestBytes([]byte("%PDF-1.7\n% B\n%%EOF"))) {
		t.Fatalf("已上传双件 %d %s", response.Code, response.Body)
	}
	replacement := uploadCheckPDF(t, h, id, "filing_form", "C")
	if old := postSubmissionCheck(t, h, fields, nil, nil, ""); old.Code != 404 {
		t.Fatal("旧附件仍可核验", old.Body)
	}
	fields["filingFormId"] = replacement
	if old := postSubmissionCheck(t, h, fields, nil, nil, ""); old.Code != 409 {
		t.Fatal("旧版本仍可核验", old.Body)
	}
	fields["expectedVersion"] = "4"
	fields["taskId"], fields["handoffId"] = reference["taskId"], reference["handoffId"]
	latest := postSubmissionCheck(t, h, fields, nil, nil, "")
	if latest.Code != 200 || !strings.Contains(latest.Body.String(), replacement) || reviewer.count() != 0 {
		t.Fatalf("更新后核验 %d %s", latest.Code, latest.Body)
	}
	detail := decodeMap(t, h.do("GET", "/api/v1/operator/filings/"+id, ""))
	if detail["status"] != "draft" || detail["version"] != float64(4) {
		t.Fatal("核验改动了正式状态", detail)
	}
}

// uploadCheckPDF 用途 走正式换件入口，生成可区分版本的合成 PDF 文件。
// 参数 t 为上下文，h 是隔离环境，id、kind、marker 为办件、材料类型和内容标识。
// 返回值 上传成功后由案件服务分配的真实附件标识。
func uploadCheckPDF(t *testing.T, h *testHarness, id, kind, marker string) string {
	t.Helper()
	var data bytes.Buffer
	writer := multipart.NewWriter(&data)
	if err := writer.WriteField("kind", kind); err != nil {
		t.Fatal(err)
	}
	file, err := writer.CreateFormFile("file", kind+".pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("%PDF-1.7\n% " + marker + "\n%%EOF")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	item := h.doMultipart("/api/v1/operator/filings/"+id+"/attachments", &data, writer.FormDataContentType())
	if item.Code != 201 {
		t.Fatalf("上传 %d %s", item.Code, item.Body)
	}
	return decodeMap(t, item)["id"].(string)
}
