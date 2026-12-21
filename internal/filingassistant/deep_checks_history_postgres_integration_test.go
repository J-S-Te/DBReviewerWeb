package filingassistant

import (
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestDeepCheckHistoryPostgresMixedSnapshotsPagingAndEncryptedSummary(t *testing.T) {
	h, pool := newPostgresHarness(t)
	assistant := newFakeAssistant(t)
	archive, _, _ := deepArchive(t, "history-form-original", "history-report-original", true)
	assistant.archive = archive
	reviewer := newFakeDeepReviewer(t)
	h.service.assistant = assistant.client()
	h.service.deepReviewer = reviewer.gateway()
	contentTwo := `{"schemaVersion":1,"shared":{"form_cover_unit_name":"历史列表测试单位"},"objects":[{"values":{"form_t2_01_system_name":"对象甲"},"sheets":[{"form_t6_01_name":"数据甲"}]},{"values":{"form_t2_01_system_name":"对象乙"},"sheets":[{"form_t6_01_name":"数据乙"}]}],"selected":0}`
	created := h.create(t, "op-pg-deep-history", "真实深度历史", contentTwo, generationRV)
	base := deepCheckPath(created.TaskID)
	createCheck := func(expected int64, objectIndex *int, raw []byte) deepCheckView {
		t.Helper()
		reviewer.set(raw, 0, "application/x-ndjson")
		response := h.do(http.MethodPost, base, deepRequestBody(t, expected, objectIndex))
		if response.Code != http.StatusCreated {
			t.Fatalf("准备真实深度检查失败: %d %s", response.Code, response.Body.String())
		}
		var view deepCheckView
		if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	c1 := createCheck(1, nil, deepSuccessEvents(t, true))
	c2 := createCheck(1, nil, deepPartialEvents(t))
	objectOne := 1
	c3 := createCheck(1, &objectOne, deepSuccessEvents(t, true))
	if saved := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/save", saveBody(t, "op-pg-deep-history-save", 1, strings.Replace(contentTwo, "对象甲", "对象甲新版", 1), "manual", "推进用于历史列表", generationRV)); saved.Code != http.StatusOK {
		t.Fatalf("推进修订失败: %d %s", saved.Code, saved.Body.String())
	}
	c4 := createCheck(2, nil, deepSuccessEvents(t, false))
	baseTime := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	for id, at := range map[string]time.Time{c1.CheckID: baseTime, c2.CheckID: baseTime.Add(2 * time.Minute), c3.CheckID: baseTime.Add(time.Minute), c4.CheckID: baseTime.Add(2 * time.Minute)} {
		if _, err := pool.Exec(t.Context(), `UPDATE filing_task_deep_checks SET created_at=$2 WHERE id=$1`, id, at); err != nil {
			t.Fatal(err)
		}
	}
	// 新归档在启用加密后产生；列表应只用明文status，不解密其coverage payload。
	protector := newFilingTestProtector(t)
	enableFilingEncryption(h, protector)
	c5 := createCheck(2, nil, deepSuccessEvents(t, true))
	if _, err := pool.Exec(t.Context(), `UPDATE filing_task_deep_checks SET created_at=$2 WHERE id=$1`, c5.CheckID, baseTime.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var mode string
	if err := pool.QueryRow(t.Context(), `SELECT encryption FROM filing_task_deep_checks WHERE id=$1`, c5.CheckID).Scan(&mode); err != nil || mode != encryptionModeEncrypted {
		t.Fatalf("新归档应为encrypted_v1: %s %v", mode, err)
	}
	// 撤掉运行钥匙也不影响历史列表：证明列表绝不解密payload；加密行详情此时应统一503。
	enableFilingEncryption(h, nil)
	response := h.do(http.MethodGet, base, "")
	if response.Code != http.StatusOK {
		t.Fatalf("无钥匙仍应可读取纯明文历史摘要: %d %s", response.Code, response.Body.String())
	}
	assertCodeErr := func(label string, got int, body string) {
		t.Helper()
		if got != http.StatusServiceUnavailable || !strings.Contains(body, `"code":"storage_unavailable"`) {
			t.Fatalf("%s应503 storage_unavailable: %d %s", label, got, body)
		}
	}
	badDetail := h.do(http.MethodGet, base+"/"+c5.CheckID, "")
	assertCodeErr("encrypted detail without key", badDetail.Code, badDetail.Body.String())
	var page deepHistoryPageWire
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || len(page.Items) != 5 || page.NextCursor != "" {
		t.Fatalf("真实摘要应含5归档: %s %v", response.Body.String(), err)
	}
	rawText := response.Body.String()
	for _, forbidden := range []string{"系统名称核对", "示例系统", "两份材料填写名称不一致", "本次未授权模型外发", "未授权图像模型", "INTERNAL_", "history-form-original", "history-report-original", "conclusions", "issues", "evidence", "limitations", "gaps", "taskId", "resultDigest", "inputDigest"} {
		if strings.Contains(rawText, forbidden) {
			t.Fatalf("真实列表摘要泄漏正文、证据或禁止字段 %s: %s", forbidden, rawText)
		}
	}
	expected := []deepCheckSummary{
		{CheckID: c5.CheckID, Kind: deepCheckKind, Revision: 2, ObjectIndex: 0, ResourceVersion: generationRV, Status: deepCheckComplete},
		{CheckID: c2.CheckID, Kind: deepCheckKind, Revision: 1, ObjectIndex: 0, ResourceVersion: generationRV, Status: deepCheckPartial},
		{CheckID: c4.CheckID, Kind: deepCheckKind, Revision: 2, ObjectIndex: 0, ResourceVersion: generationRV, Status: deepCheckComplete},
		{CheckID: c3.CheckID, Kind: deepCheckKind, Revision: 1, ObjectIndex: 1, ResourceVersion: generationRV, Status: deepCheckComplete},
		{CheckID: c1.CheckID, Kind: deepCheckKind, Revision: 1, ObjectIndex: 0, ResourceVersion: generationRV, Status: deepCheckComplete},
	}
	timeByID := map[string]time.Time{c5.CheckID: baseTime.Add(4 * time.Minute), c1.CheckID: baseTime, c2.CheckID: baseTime.Add(2 * time.Minute), c3.CheckID: baseTime.Add(time.Minute), c4.CheckID: baseTime.Add(2 * time.Minute)}
	sort.SliceStable(expected, func(i, j int) bool {
		left, right := timeByID[expected[i].CheckID], timeByID[expected[j].CheckID]
		if !left.Equal(right) {
			return left.After(right)
		}
		return expected[i].CheckID > expected[j].CheckID
	})
	for index, item := range page.Items {
		want := expected[index]
		if item.CheckID != want.CheckID || item.Kind != want.Kind || item.Revision != want.Revision || item.ObjectIndex != want.ObjectIndex || item.ResourceVersion != want.ResourceVersion || item.Status != want.Status || !item.CreatedAt.Equal(timeByID[item.CheckID]) {
			t.Fatalf("真实摘要第%d项不符: got %+v want %+v", index, item, want)
		}
		cov := item.Coverage
		if cov.Status != want.Status {
			t.Fatalf("coverage.status必须等于归档status: %+v", item)
		}
		if item.CheckID == c5.CheckID {
			if cov.Reviewed != nil || cov.Unresolved != nil || cov.GapCount != nil || cov.LimitationCount != nil {
				t.Fatalf("加密coverage payload不得解密为摘要计数: %+v", item)
			}
		} else if cov.Reviewed == nil || cov.Unresolved == nil || cov.GapCount == nil || cov.LimitationCount == nil {
			t.Fatalf("明文历史摘要应返回完整计数: %+v", item)
		}
	}
	// 精确核对 partial/完整及旧修订/对象计数，强调快照修订不是当前统一结果。
	byID := map[string]deepCheckSummary{}
	for _, item := range page.Items {
		byID[item.CheckID] = item
	}
	partial := byID[c2.CheckID]
	if *partial.Coverage.Reviewed != 4 || *partial.Coverage.Unresolved != 1 || *partial.Coverage.GapCount != 1 || *partial.Coverage.LimitationCount != 1 || partial.Revision != 1 || partial.ObjectIndex != 0 {
		t.Fatalf("partial摘要计数错误: %+v", partial)
	}
	complete := byID[c1.CheckID]
	if *complete.Coverage.Reviewed != 4 || *complete.Coverage.Unresolved != 0 || *complete.Coverage.GapCount != 0 || *complete.Coverage.LimitationCount != 0 {
		t.Fatalf("complete摘要计数错误: %+v", complete)
	}
	oldObject := byID[c3.CheckID]
	if oldObject.Revision != 1 || oldObject.ObjectIndex != 1 {
		t.Fatalf("旧修订对象快照被错改为当前结果: %+v", oldObject)
	}
	current := byID[c4.CheckID]
	if current.Revision != 2 || current.Status != deepCheckComplete {
		t.Fatalf("第二修订归档摘要错误: %+v", current)
	}
	// keyset limit=2 真实分页不重不漏，同游标重复读取稳定。
	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		path := base + "?limit=2"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		pageResp := h.do(http.MethodGet, path, "")
		if pageResp.Code != http.StatusOK {
			t.Fatalf("真实第%d页失败: %d %s", pages+1, pageResp.Code, pageResp.Body.String())
		}
		var currentPage deepHistoryPageWire
		if err := json.Unmarshal(pageResp.Body.Bytes(), &currentPage); err != nil {
			t.Fatal(err)
		}
		for _, item := range currentPage.Items {
			if seen[item.CheckID] || item.CheckID != expected[len(seen)].CheckID {
				t.Fatalf("真实分页重复或顺序错误 at%d: %s", len(seen), item.CheckID)
			}
			seen[item.CheckID] = true
		}
		pages++
		if currentPage.NextCursor == "" {
			break
		}
		cursor = currentPage.NextCursor
		if pages > 5 {
			t.Fatal("真实分页未终止")
		}
	}
	if len(seen) != 5 || pages != 3 {
		t.Fatalf("真实历史应5项3页: %d/%d", len(seen), pages)
	}
	// 明文详情仍保留原有完整载荷且不因列表新增改变；加密详情恢复钥匙后可读。
	detailPlain := h.do(http.MethodGet, base+"/"+c1.CheckID, "")
	if detailPlain.Code != http.StatusOK || !strings.Contains(detailPlain.Body.String(), "系统名称核对") || !strings.Contains(detailPlain.Body.String(), "示例系统") {
		t.Fatal("明文GET详情应保留完整结论/证据")
	}
	partialDetail := h.do(http.MethodGet, base+"/"+c2.CheckID, "")
	if partialDetail.Code != http.StatusOK || !strings.Contains(partialDetail.Body.String(), "未授权图像模型") {
		t.Fatal("明文GET详情应保留gap原因/limitations")
	}
	enableFilingEncryption(h, protector)
	if detailEncrypted := h.do(http.MethodGet, base+"/"+c5.CheckID, ""); detailEncrypted.Code != http.StatusOK || !strings.Contains(detailEncrypted.Body.String(), "系统名称核对") {
		t.Fatalf("恢复正确钥匙后加密详情应完整可读: %d", detailEncrypted.Code)
	}
	// 归属隔离：跨账号/单位与不存在任务响应相同，不泄露归档数量；另一任务为空；列表只读。
	missing := h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/"+testUUID()+"/deep-checks", "")
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		denied := h.do(http.MethodGet, base, "")
		assertCode(t, denied, http.StatusNotFound, "not_found")
		if denied.Body.String() != missing.Body.String() {
			t.Fatal("跨归属历史列表泄露任务、数量或载荷")
		}
	}
	h.setActor(accessPrincipal(ownerA, unitA))
	other := h.create(t, "op-pg-deep-history-other", "另一任务", generationContent, generationRV)
	otherResp := h.do(http.MethodGet, deepCheckPath(other.TaskID), "")
	if otherResp.Code != http.StatusOK || !strings.Contains(otherResp.Body.String(), `"items":[]`) || strings.Contains(otherResp.Body.String(), c5.CheckID) {
		t.Fatal("另一任务历史列表串数据")
	}
	var count int
	var currentRevision int64
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1), current_revision FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&count, &currentRevision); err != nil || count != 5 || currentRevision != 2 {
		t.Fatalf("历史列表不得写入或推进任务: count=%d rev=%d err=%v", count, currentRevision, err)
	}
}
