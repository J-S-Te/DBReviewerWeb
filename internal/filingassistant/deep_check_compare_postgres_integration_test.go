package filingassistant

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func comparePGRecord(taskID string, revision int64, objectIndex int, rv, digest, status string, issues []deepCheckIssue) storedDeepCheck {
	gaps := []deepCheckGap{}
	limitations := []string{}
	if status == deepCheckPartial {
		gaps = []deepCheckGap{{Kind: "material", Reason: "加密归档缺口", ScopeID: "scope-a", Location: "附件一"}}
		limitations = []string{"仅比较已归档导出"}
	}
	return storedDeepCheck{TaskID: taskID, Revision: revision, ObjectIndex: objectIndex, ResourceVersion: rv, InputDigest: strings.Repeat("aa", 32), ResultDigest: digest,
		Result: deepCheckResult{Status: status, Coverage: deepCheckCoverage{Status: status, Gaps: gaps, Limitations: limitations, Reviewed: 12, Unresolved: 3, MaterialNotice: "公开材料说明"}, Conclusions: []deepCheckConclusion{}, Issues: issues}}
}

func TestDeepCheckComparePostgresEncryptedArchivesCrossTaskAndMissingKey(t *testing.T) {
	h, pool := newPostgresHarness(t)
	protector := newFilingTestProtector(t)
	enableFilingEncryption(h, protector)
	created := h.create(t, "op-compare-pg-create", "真实对比加密归档", generationContent, generationRV)
	store := h.service.store.(*postgresStore)
	ctx := t.Context()
	baseIssue := compareTestIssue("pg-persist", "旧加密归档消息", "fail")
	resolvedIssue := compareTestIssue("pg-resolved", "上次旧负面", "negative")
	base, err := store.createDeepCheck(ctx, unitA, ownerA, comparePGRecord(created.TaskID, 1, 0, generationRV, strings.Repeat("a1", 32), deepCheckComplete, []deepCheckIssue{baseIssue, resolvedIssue}))
	if err != nil {
		t.Fatal(err)
	}
	// 形成第二个加密任务修订并跨对象/资源版本，得到不同same*布尔。
	saved := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/save", saveBody(t, "op-compare-pg-save", 1, contentA, "manual", "对比第二修订", generationRVOld))
	if saved.Code != http.StatusOK {
		t.Fatalf("准备第二修订失败: %d %s", saved.Code, saved.Body.String())
	}
	currentIssue := compareTestIssue("pg-persist", "新加密归档消息", "warning")
	addedIssue := compareTestIssue("pg-added", "新发现加密归档问题", "fail")
	current, err := store.createDeepCheck(ctx, unitA, ownerA, comparePGRecord(created.TaskID, 2, 1, generationRVOld, strings.Repeat("b2", 32), deepCheckPartial, []deepCheckIssue{currentIssue, addedIssue}))
	if err != nil {
		t.Fatal(err)
	}
	// 两份归档真实写入密文字段，不含明文；对比复用getDeepCheck解密路径。
	for _, row := range []struct{ id, digest string }{{base.ID, strings.Repeat("a1", 32)}, {current.ID, strings.Repeat("b2", 32)}} {
		var encryption string
		var coverageNull, issuesNull bool
		var cipher []byte
		if err := pool.QueryRow(ctx, `SELECT encryption,coverage IS NULL,issues IS NULL,coverage_ciphertext FROM filing_task_deep_checks WHERE id=$1`, row.id).Scan(&encryption, &coverageNull, &issuesNull, &cipher); err != nil {
			t.Fatal(err)
		}
		if encryption != encryptionModeEncrypted || !coverageNull || !issuesNull || len(cipher) == 0 || strings.Contains(string(cipher), "加密归档") {
			t.Fatalf("准备归档必须真实加密: %s %v/%v %d", encryption, coverageNull, issuesNull, len(cipher))
		}
	}
	counts := func() (int64, int64, int64, int64) {
		t.Helper()
		return retentionCount(t, pool, `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID), retentionCount(t, pool, `SELECT count(*) FROM filing_task_requests WHERE task_id=$1`, created.TaskID), retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit WHERE task_id=$1`, created.TaskID), retentionCount(t, pool, `SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1`, created.TaskID)
	}
	response := h.do(http.MethodPost, comparePath(created.TaskID), compareBody(t, base.ID, current.ID))
	if response.Code != http.StatusOK {
		t.Fatalf("加密归档对比失败: %d %s", response.Code, response.Body.String())
	}
	view := decodeCompareResponse(t, response)
	if view.BaseCheckID != base.ID || view.CurrentCheckID != current.ID || view.BaseRevision != 1 || view.CurrentRevision != 2 || view.BaseObjectIndex != 0 || view.CurrentObjectIndex != 1 || view.BaseResourceVersion != generationRV || view.CurrentResourceVersion != generationRVOld || view.SameRevision || view.SameResourceVersion || view.SameObject {
		t.Fatalf("真实归档元数据/same*不符: %+v", view)
	}
	if view.BaseResultDigest != strings.Repeat("a1", 32) || view.CurrentResultDigest != strings.Repeat("b2", 32) {
		t.Fatal("真实归档结果摘要未保留")
	}
	if !reflect.DeepEqual(view.Issues.Resolved, []deepCheckIssue{resolvedIssue}) || !reflect.DeepEqual(view.Issues.Added, []deepCheckIssue{addedIssue}) || len(view.Issues.Persisted) != 1 || view.Issues.Persisted[0].IssueID != "pg-persist" || !view.Issues.Persisted[0].MessageChanged {
		t.Fatalf("真实解密后分类/消息比较错误: %+v", view.Issues)
	}
	if !reflect.DeepEqual(view.Issues.Persisted[0].Base, baseIssue) || !reflect.DeepEqual(view.Issues.Persisted[0].Current, currentIssue) || view.Counts != (deepCheckCompareCounts{Resolved: 1, Persisted: 1, Added: 1}) {
		t.Fatal("真实归档必须保留base/current完整公开消息/status/证据")
	}
	if view.Coverage.Base.Status != deepCheckComplete || view.Coverage.Base.Limitations == nil || len(view.Coverage.Base.Gaps) != 0 || view.Coverage.Current.Status != deepCheckPartial || !reflect.DeepEqual(view.Coverage.Current.Limitations, []string{"仅比较已归档导出"}) || len(view.Coverage.Current.Gaps) != 1 {
		t.Fatalf("真实解密coverage不完整: %+v", view.Coverage)
	}
	if len(view.Limitations) != 4 {
		t.Fatalf("跨对象/修订/资源版本+partial应有四条限定: %v", view.Limitations)
	}
	for _, want := range []string{"不能当作同一对象", "修订不同", "资源版本不同", "partial"} {
		found := false
		for _, text := range view.Limitations {
			if strings.Contains(text, want) {
				found = true
			}
		}
		if !found {
			t.Fatalf("限定缺少%s: %v", want, view.Limitations)
		}
	}
	// 跨任务/不存在统一404，不泄露已解密问题。
	second := h.create(t, "op-compare-pg-create-other", "真实另一任务", generationContent, generationRVOld)
	other, err := store.createDeepCheck(ctx, unitA, ownerA, comparePGRecord(second.TaskID, 1, 0, generationRVOld, strings.Repeat("c3", 32), deepCheckComplete, []deepCheckIssue{compareTestIssue("other-secret", "另一任务机密问题", "fail")}))
	if err != nil {
		t.Fatal(err)
	}
	revs, reqs, audits, checks := counts()
	for _, pair := range []struct{ path, body string }{{comparePath(created.TaskID), compareBody(t, base.ID, other.ID)}, {comparePath(created.TaskID), compareBody(t, other.ID, current.ID)}, {comparePath(second.TaskID), compareBody(t, base.ID, other.ID)}} {
		denied := h.do(http.MethodPost, pair.path, pair.body)
		assertCode(t, denied, http.StatusNotFound, "not_found")
		if strings.Contains(denied.Body.String(), "pg-persist") || strings.Contains(denied.Body.String(), "other-secret") {
			t.Fatal("跨任务404不得泄露归档问题")
		}
	}
	// 对比后所有计数/密文/任务保持不变；重复只读稳定。
	if r, q, a, c := counts(); r != revs || q != reqs || a != audits || c != checks {
		t.Fatalf("对比不得写修订/回执/审计/归档: before=%d/%d/%d/%d after=%d/%d/%d/%d", revs, reqs, audits, checks, r, q, a, c)
	}
	secondView := decodeCompareResponse(t, h.do(http.MethodPost, comparePath(created.TaskID), compareBody(t, base.ID, current.ID)))
	if !reflect.DeepEqual(secondView, view) {
		t.Fatal("真实只读重复对比不稳定或受写入影响")
	}
	// 任一归档无法解密（缺失保护器）->现有503 storage_unavailable，不泄露部分结果。
	store.protector = nil
	missingKey := h.do(http.MethodPost, comparePath(created.TaskID), compareBody(t, base.ID, current.ID))
	assertCode(t, missingKey, http.StatusServiceUnavailable, "storage_unavailable")
	if strings.Contains(missingKey.Body.String(), "pg-persist") || strings.Contains(missingKey.Body.String(), "加密归档") {
		t.Fatal("解密失败不得返回部分归档或问题内容")
	}
	store.protector = protector
	if restored := decodeCompareResponse(t, h.do(http.MethodPost, comparePath(created.TaskID), compareBody(t, base.ID, current.ID))); !reflect.DeepEqual(restored, view) {
		t.Fatal("恢复密钥后只读对比应恢复正常")
	}
}
