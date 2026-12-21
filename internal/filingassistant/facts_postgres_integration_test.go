package filingassistant

import (
	"bytes"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestFactConfirmPostgresEncryptedAuditAndIdempotency(t *testing.T) {
	h, pool := newPostgresHarness(t)
	protector := newFilingTestProtector(t)
	enableFilingEncryption(h, protector)
	fake := newFakeAssistant(t)
	fake.guides = append([]assistantGuide(nil), factConfirmationGuides...)
	h.service.assistant = fake.client()
	created := h.create(t, "op-pg-fact-create", "真实事实确认", factRichContent(t), generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/facts/confirm"
	value := "PostgreSQL统一单位"
	requestBody := factConfirmBody(t, 1, "op-pg-fact-unit", "unit", value, intPointer(1))
	response := h.do(http.MethodPost, base, requestBody)
	result := decodeFactResponse(t, response.Code, response.Body.Bytes(), http.StatusOK, 2)
	if result.Fact != "unit" || !reflect.DeepEqual(result.AffectedFieldIDs, []string{"form_cover_unit_name", "form_t1_01_unit_name", "report_sign_unit"}) {
		t.Fatalf("真实回执错误: %+v", result)
	}
	// 加密模式下由既有save事务写入新修订：密文非明文，摘要不变，来源fact_confirm，摘要文本不含值。
	var source, mode string
	var contentNull, cipherNull, summaryNull, summaryCipherNull bool
	var cipher, summaryCipher []byte
	if err := pool.QueryRow(t.Context(), `SELECT source, change_summary IS NULL, change_summary_ciphertext IS NULL, change_summary_ciphertext, encryption, content IS NULL, content_ciphertext IS NULL, content_ciphertext FROM filing_task_revisions WHERE task_id=$1 AND revision=2`, created.TaskID).Scan(&source, &summaryNull, &summaryCipherNull, &summaryCipher, &mode, &contentNull, &cipherNull, &cipher); err != nil {
		t.Fatal(err)
	}
	if source != sourceFactConfirm || !summaryNull || summaryCipherNull || mode != encryptionModeEncrypted || !contentNull || cipherNull || bytes.Contains(cipher, []byte(value)) || bytes.Contains(summaryCipher, []byte(factConfirmSummary)) {
		t.Fatalf("真实事实确认新修订加密/来源/摘要错误: source=%s summaryNull=%v summaryCipherNull=%v mode=%s null=%v/%v cipher=%d", source, summaryNull, summaryCipherNull, mode, contentNull, cipherNull, len(cipher))
	}
	// 真实解密读取保留扩展状态且目标全同步。
	after := h.getTask(t, created.TaskID)
	if after.CurrentRevision != 2 || after.ResourceVersion != generationRV {
		t.Fatal("事实确认不应改变资源版本")
	}
	updated, err := decodeStoredContent(after.Content)
	if err != nil {
		t.Fatalf("加密新修订无法解密读取: %v", err)
	}
	initial, _ := decodeStoredContent(mustRawContent(t, factRichContent(t)))
	if updated.Shared["form_cover_unit_name"] != value || updated.Shared["form_t1_01_unit_name"] != value {
		t.Fatal("真实unit共享字段未同步")
	}
	for index := range updated.Objects {
		if updated.Objects[index].Values["report_sign_unit"] != value {
			t.Fatalf("真实unit未同步对象%d report_sign_unit", index)
		}
		if !reflect.DeepEqual(updated.Objects[index].Sheets, initial.Objects[index].Sheets) {
			t.Fatal("事实确认不得改变表六/待核分片")
		}
		for _, reserved := range []string{"_pendingChecks", "_wordDetails", "_current"} {
			if updated.Objects[index].Values[reserved] != initial.Objects[index].Values[reserved] {
				t.Fatalf("真实确认破坏对象%d保留状态%s", index, reserved)
			}
		}
	}
	if updated.Shared["_pendingChecks"] != initial.Shared["_pendingChecks"] || updated.Shared["_chunk_form_t1_11_affiliation_0"] != "旧隶属甲" || updated.Shared["_chunk_form_t1_11_affiliation_1"] != "旧隶属乙" {
		t.Fatal("真实确认破坏共享待核或其它字段分片")
	}
	if updated.Objects[0].Values["form_t2_04_business_description"] != "业务原文甲" || updated.Objects[1].Values["form_t2_04_business_description"] != "业务原文乙" {
		t.Fatal("真实确认改了非目标业务正文")
	}
	// 审计/请求只含固定摘要和操作元数据，不含事实原值；source=fact_confirm，底层动作为既有save。
	var action, operationID, auditSource string
	var changed bool
	var baseRev, resultRev int64
	if err := pool.QueryRow(t.Context(), `SELECT action, operation_id, base_revision, result_revision, changed, source FROM filing_task_audit WHERE task_id=$1 AND action='save' ORDER BY id DESC LIMIT 1`, created.TaskID).Scan(&action, &operationID, &baseRev, &resultRev, &changed, &auditSource); err != nil {
		t.Fatal(err)
	}
	if action != actionSave || operationID != "op-pg-fact-unit" || baseRev != 1 || resultRev != 2 || !changed || auditSource != sourceFactConfirm {
		t.Fatalf("真实事实确认审计错误: %s %s %d %d %v %s", action, operationID, baseRev, resultRev, changed, auditSource)
	}
	rows, err := pool.Query(t.Context(), `SELECT row_to_json(a)::text FROM filing_task_audit a WHERE task_id=$1 UNION ALL SELECT row_to_json(r)::text FROM filing_task_requests r WHERE task_id=$1`, created.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	auditRows := 0
	for rows.Next() {
		var rowText string
		if err := rows.Scan(&rowText); err != nil {
			t.Fatal(err)
		}
		auditRows++
		if strings.Contains(rowText, value) {
			t.Fatalf("审计或回执JSON包含事实原值: %s", rowText)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	if auditRows != 4 {
		t.Fatalf("应有create/fact两条审计和create/fact两条回执: %d", auditRows)
	}
	if strings.Contains(response.Body.String(), value) {
		t.Fatal("回执不得回显值")
	}
	// 同操作号同请求重放：即使任务已前进到r2也返回原回执，不新增修订/审计/回执。
	replay := h.do(http.MethodPost, base, requestBody)
	replayed := decodeFactResponse(t, replay.Code, replay.Body.Bytes(), http.StatusOK, 2)
	if !reflect.DeepEqual(replayed, result) {
		t.Fatal("真实幂等重放回执不同")
	}
	countRows := func(table string) int {
		t.Helper()
		var count int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM `+table+` WHERE task_id=$1`, created.TaskID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	if countRows("filing_task_revisions") != 2 || countRows("filing_task_requests") != 2 || countRows("filing_task_audit") != 2 {
		t.Fatal("真实重放不得新增修订/回执/审计")
	}
	// 同号异内容：operation_conflict，不写入。
	assertCode(t, h.do(http.MethodPost, base, factConfirmBody(t, 1, "op-pg-fact-unit", "unit", "另一真实单位", nil)), http.StatusConflict, "operation_conflict")
	if countRows("filing_task_revisions") != 2 || countRows("filing_task_requests") != 2 {
		t.Fatal("同号异内容不得写入")
	}
	// 新操作号同值：无变化不增版，但保留自己的回执与changed=false审计；仅审计元数据不含值。
	noopResp := h.do(http.MethodPost, base, factConfirmBody(t, 2, "op-pg-fact-noop", "unit", value, nil))
	noop := decodeFactResponse(t, noopResp.Code, noopResp.Body.Bytes(), http.StatusOK, 2)
	if !reflect.DeepEqual(noop.AffectedFieldIDs, result.AffectedFieldIDs) {
		t.Fatal("无变化确认目标字段回执不同")
	}
	if countRows("filing_task_revisions") != 2 || countRows("filing_task_requests") != 3 || countRows("filing_task_audit") != 3 {
		t.Fatalf("无变化确认不得增版: rev=%d req=%d audit=%d", countRows("filing_task_revisions"), countRows("filing_task_requests"), countRows("filing_task_audit"))
	}
	if err := pool.QueryRow(t.Context(), `SELECT operation_id, changed, source, base_revision, result_revision FROM filing_task_audit WHERE operation_id=$1`, "op-pg-fact-noop").Scan(&operationID, &changed, &auditSource, &baseRev, &resultRev); err != nil || operationID != "op-pg-fact-noop" || changed || auditSource != sourceFactConfirm || baseRev != 2 || resultRev != 2 {
		t.Fatalf("无变化审计错误: %s %v %s %d/%d %v", operationID, changed, auditSource, baseRev, resultRev, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT current_revision FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&resultRev); err != nil || resultRev != 2 {
		t.Fatal("无变化确认不得推进任务修订")
	}
	var latestSource string
	var latestSummaryNull, latestSummaryCipher bool
	if err := pool.QueryRow(t.Context(), `SELECT source, change_summary IS NULL, change_summary_ciphertext IS NOT NULL FROM filing_task_revisions WHERE task_id=$1 AND revision=2`, created.TaskID).Scan(&latestSource, &latestSummaryNull, &latestSummaryCipher); err != nil || latestSource != sourceFactConfirm || !latestSummaryNull || !latestSummaryCipher {
		t.Fatal("无变化不得替换原修订来源或写入明文摘要")
	}
}

func mustRawContent(t *testing.T, contentJSON string) []byte {
	t.Helper()
	normalized, _, _, err := normalizeContentFromJSON(contentJSON)
	if err != nil {
		t.Fatal(err)
	}
	return normalized
}
func normalizeContentFromJSON(contentJSON string) ([]byte, Content, [32]byte, error) {
	parsed, err := parseJSONObject([]byte(contentJSON))
	if err != nil {
		return nil, Content{}, [32]byte{}, err
	}
	content, raw, digest, err := normalizeContent(parsed)
	return raw, content, digest, err
}
