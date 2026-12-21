package filingassistant

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func retentionSeedTask(t *testing.T, pool *pgxpool.Pool, status string, archivedAt *time.Time, updatedAt, revisionAt time.Time) string {
	t.Helper()
	var id string
	content := `{"secret":"正文保密标记"}`
	if err := pool.QueryRow(t.Context(), `INSERT INTO filing_tasks(unit_id,owner_user_id,title,status,archived_at,resource_version,created_at,updated_at) VALUES($1,$2,$3,$4,$5,'rv-retention',$6,$6) RETURNING id::text`, unitA, ownerA, "敏感标题不得进审计", status, archivedAt, updatedAt).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_revisions(task_id,revision,parent_revision,actor,source,change_summary,content,content_digest,created_at,unit_id,owner_user_id) VALUES($1,1,NULL,$2,'create','保留夹具',$3::jsonb,decode(repeat('00',32),'hex'),$4,$5,$2)`, id, ownerA, content, revisionAt, unitA); err != nil {
		t.Fatal(err)
	}
	return id
}

func retentionSeedImport(t *testing.T, pool *pgxpool.Pool, taskID string, createdAt time.Time) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_imports(task_id,unit_id,owner_user_id,revision,object_index,material_kind,file_name,file_digest,original_bytes,extraction_status,extraction,proposal,counts,resource_version,guide_version,mapping_version,created_at) VALUES($1,$2,$3,1,0,'filing_form','reserved-source.docx',decode(repeat('01',32),'hex'),'\x01'::bytea,'extracted','{}'::jsonb,'{}'::jsonb,'{}'::jsonb,'rv-retention','g','m',$4)`, taskID, unitA, ownerA, createdAt); err != nil {
		t.Fatal(err)
	}
}

func retentionSeedExportCheck(t *testing.T, pool *pgxpool.Pool, taskID string, createdAt time.Time) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(t.Context(), `INSERT INTO filing_task_checks(task_id,unit_id,owner_user_id,revision,object_index,kind,resource_version,input_digest,result_digest,report,skip_items,created_at) VALUES($1,$2,$3,1,0,'export','rv-retention',decode(repeat('02',32),'hex'),decode(repeat('03',32),'hex'),NULL,'[]'::jsonb,$4) RETURNING id::text`, taskID, unitA, ownerA, createdAt).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func retentionSeedDeep(t *testing.T, pool *pgxpool.Pool, taskID string, createdAt time.Time) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_deep_checks(task_id,unit_id,owner_user_id,revision,object_index,resource_version,input_digest,result_digest,status,coverage,conclusions,issues,created_at) VALUES($1,$2,$3,1,0,'rv-retention',decode(repeat('04',32),'hex'),decode(repeat('05',32),'hex'),'complete','{"status":"complete"}'::jsonb,'[]'::jsonb,'[]'::jsonb,$4)`, taskID, unitA, ownerA, createdAt); err != nil {
		t.Fatal(err)
	}
}

func retentionSeedHandoff(t *testing.T, pool *pgxpool.Pool, taskID string, createdAt time.Time) {
	t.Helper()
	checkID := retentionSeedExportCheck(t, pool, taskID, createdAt.Add(-48*time.Hour))
	manifest := `{"contractVersion":"handoff.v1","export":{"checkId":"` + checkID + `"}}`
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_handoffs(task_id,unit_id,owner_user_id,revision,object_index,resource_version,export_check_id,input_digest,result_digest,manifest,created_at) VALUES($1,$2,$3,1,0,'rv-retention',$4,decode(repeat('06',32),'hex'),decode(repeat('07',32),'hex'),$5::jsonb,$6)`, taskID, unitA, ownerA, checkID, manifest, createdAt); err != nil {
		t.Fatal(err)
	}
}

func retentionSeedAudit(t *testing.T, pool *pgxpool.Pool, taskID string, createdAt time.Time) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_audit(task_id,unit_id,owner_user_id,actor_user_id,action,operation_id,base_revision,result_revision,changed,source,resource_version,created_at) VALUES($1,$2,$3,$3,'create',$4,NULL,1,true,'create','rv-retention',$5)`, taskID, unitA, ownerA, "seed."+taskID, createdAt); err != nil {
		t.Fatal(err)
	}
}

func TestFilingRetentionReportBoundariesAndActivitySourcesPostgres(t *testing.T) {
	h, pool := newPostgresHarness(t)
	_ = h
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	old := now.Add(-200 * 24 * time.Hour)
	cutoff := now.Add(-180 * 24 * time.Hour)
	seed := func(status string, archivedAt *time.Time, updated, rev time.Time) string {
		return retentionSeedTask(t, pool, status, archivedAt, updated, rev)
	}
	seed("active", nil, cutoff, old)                  // A: exactly180天无活动，应归档
	seed("active", nil, cutoff.Add(time.Second), old) // B: 未满180天
	c := seed("active", nil, old, now.Add(-time.Hour))
	_ = c // C: 最近修订活动
	d := seed("active", nil, old, old)
	retentionSeedImport(t, pool, d, now.Add(-time.Hour)) // D: 最近导入
	e := seed("active", nil, old, old)
	retentionSeedExportCheck(t, pool, e, now.Add(-time.Hour)) // E: 最近检查
	f := seed("active", nil, old, old)
	retentionSeedDeep(t, pool, f, now.Add(-time.Hour)) // F: 最近深度自查
	g := seed("active", nil, old, old)
	retentionSeedHandoff(t, pool, g, now.Add(-time.Hour)) // G: 最近清单(其旧导出不触发归档)
	aa := seed("active", nil, old, old)
	retentionSeedAudit(t, pool, aa, now.Add(-time.Minute)) // H: 审计新，不算活动
	ar := seed("active", nil, old, old)
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_requests(unit_id,operator_id,operation_id,action,request_digest,task_id,result_revision,created_at) VALUES($1,$2,$3,'create',decode(repeat('08',32),'hex'),$4,1,$5)`, unitA, ownerA, "seed.request."+ar, ar, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	} // I: 回执/查询不算活动
	aj := seed("active", nil, old, old)
	retentionSeedImport(t, pool, aj, now.Add(-200*24*time.Hour)) // J: 导入200天前，不构成近180天新活动，仍due；且超过90天仅统计
	lArchivedAt := now.Add(-RetentionRestoreDays * 24 * time.Hour)
	l := seed("archived", &lArchivedAt, old, old)
	_ = l // 恰好窗口边界，仍在窗口
	mArchivedAt := lArchivedAt.Add(-time.Second)
	m := seed("archived", &mArchivedAt, old, old)
	retentionSeedAudit(t, pool, m, now.Add(-366*24*time.Hour)) // 已过期归档与过期审计
	beforeAudits := retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit`)
	report, err := runFilingRetention(t.Context(), pool, false, now)
	if err != nil {
		t.Fatal(err)
	}
	want := RetentionReport{GeneratedAt: now, Mode: "dry_run", TasksDueForArchive: 4, ArchivedInRecoveryWindow: 1, ArchivedPastRecoveryWindow: 1, ImportsPast90Days: 1, VersionsPast180Days: 11, AuditsPast365Days: 1, ArchivedThisRun: 0}
	if report != want {
		t.Fatalf("dry-run到期统计错误: got %+v want %+v", report, want)
	}
	if after := retentionCount(t, pool, `SELECT count(*) FROM filing_tasks WHERE status='archived'`); after != 2 {
		t.Fatalf("dry-run不得归档: %d", after)
	}
	if after := retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit`); after != beforeAudits {
		t.Fatalf("dry-run不得写审计: %d -> %d", beforeAudits, after)
	}
	if c != "" {
		_ = c
	}
	_ = aa
	_ = ar
	_ = aj
}

func retentionCount(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFilingRetentionApplyIdempotentNoDeletesAuditMetadataPostgres(t *testing.T) {
	h, pool := newPostgresHarness(t)
	_ = h
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	old := now.Add(-220 * 24 * time.Hour)
	a := retentionSeedTask(t, pool, "active", nil, now.Add(-180*24*time.Hour), old)
	b := retentionSeedTask(t, pool, "active", nil, old, old)
	retentionSeedImport(t, pool, b, now.Add(-200*24*time.Hour))
	retentionSeedAudit(t, pool, b, now.Add(-400*24*time.Hour))
	c := retentionSeedTask(t, pool, "active", nil, now.Add(-180*24*time.Hour).Add(time.Second), old)
	windowAt := now.Add(-30 * 24 * time.Hour)
	l := retentionSeedTask(t, pool, "archived", &windowAt, old, old)
	expiredAt := windowAt.Add(-time.Second)
	m := retentionSeedTask(t, pool, "archived", &expiredAt, old, old)
	type snapshot struct {
		title    string
		updated  time.Time
		content  string
		status   string
		archived *time.Time
	}
	capture := func(id string) snapshot {
		t.Helper()
		var s snapshot
		if err := pool.QueryRow(t.Context(), `SELECT t.title,t.updated_at,t.status,t.archived_at,(SELECT content::text FROM filing_task_revisions r WHERE r.task_id=t.id AND r.revision=1) FROM filing_tasks t WHERE t.id=$1`, id).Scan(&s.title, &s.updated, &s.status, &s.archived, &s.content); err != nil {
			t.Fatal(err)
		}
		return s
	}
	snapBefore := map[string]snapshot{}
	for _, id := range []string{a, b, c, l, m} {
		snapBefore[id] = capture(id)
	}
	countsBefore := map[string]int64{"tasks": retentionCount(t, pool, `SELECT count(*) FROM filing_tasks`), "revisions": retentionCount(t, pool, `SELECT count(*) FROM filing_task_revisions`), "imports": retentionCount(t, pool, `SELECT count(*) FROM filing_task_imports`), "audits": retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit`)}
	report, err := runFilingRetention(t.Context(), pool, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Mode != "apply" || report.TasksDueForArchive != 2 || report.ArchivedThisRun != 2 || report.ArchivedInRecoveryWindow != 3 || report.ArchivedPastRecoveryWindow != 1 || report.ImportsPast90Days != 1 || report.VersionsPast180Days != 5 || report.AuditsPast365Days != 1 {
		t.Fatalf("apply报告错误: %+v", report)
	}
	for _, id := range []string{a, b} {
		s := capture(id)
		if s.status != "archived" || s.archived == nil || !s.archived.Equal(now) || s.title != snapBefore[id].title || !s.updated.Equal(snapBefore[id].updated) || s.content != snapBefore[id].content {
			t.Fatalf("归档必须仅改状态/归档时间并保留标题内容更新时间: before=%+v after=%+v", snapBefore[id], s)
		}
		var action, source, operation, actor, rv string
		var base, result int64
		var changed bool
		if err := pool.QueryRow(t.Context(), `SELECT action,source,operation_id,actor_user_id::text,resource_version,base_revision,result_revision,changed FROM filing_task_audit WHERE task_id=$1 AND action='archive'`, id).Scan(&action, &source, &operation, &actor, &rv, &base, &result, &changed); err != nil {
			t.Fatal(err)
		}
		if action != actionArchive || source != sourceRetentionArchive || operation != retentionArchiveOperation || actor != systemArchiveActorID || rv != "rv-retention" || base != 1 || result != 1 || !changed {
			t.Fatalf("归档元数据审计错误: %s %s %s %s %s %d/%d %v", action, source, operation, actor, rv, base, result, changed)
		}
		var auditJSON string
		if err := pool.QueryRow(t.Context(), `SELECT row_to_json(a)::text FROM filing_task_audit a WHERE task_id=$1 AND action='archive'`, id).Scan(&auditJSON); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(auditJSON, "敏感标题不得进审计") || strings.Contains(auditJSON, "正文保密标记") || strings.Contains(auditJSON, "reserved-source.docx") {
			t.Fatalf("归档审计泄漏标题/正文/导入: %s", auditJSON)
		}
	}
	if s := capture(c); s.status != "active" || s.archived != nil || s.title != snapBefore[c].title {
		t.Fatal("未满180天任务不应归档")
	}
	if s := capture(l); s.status != "archived" || s.archived == nil || !s.archived.Equal(windowAt) {
		t.Fatal("窗口内已归档任务不应被apply重写")
	}
	if s := capture(m); s.status != "archived" || s.archived == nil || !s.archived.Equal(expiredAt) {
		t.Fatal("已过期归档必须保持不动，不可删除或处理")
	}
	if n := retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit WHERE action='archive' AND task_id=ANY($1::uuid[])`, []string{c, l, m}); n != 0 {
		t.Fatalf("未归档/既有归档不得写archive审计: %d", n)
	}
	countsAfter := map[string]int64{"tasks": retentionCount(t, pool, `SELECT count(*) FROM filing_tasks`), "revisions": retentionCount(t, pool, `SELECT count(*) FROM filing_task_revisions`), "imports": retentionCount(t, pool, `SELECT count(*) FROM filing_task_imports`), "audits": retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit`)}
	for _, key := range []string{"tasks", "revisions", "imports"} {
		if countsAfter[key] != countsBefore[key] {
			t.Fatalf("%s计数改变，保留归档不允许删除: %d -> %d", key, countsBefore[key], countsAfter[key])
		}
	}
	if countsAfter["audits"] != countsBefore["audits"]+2 {
		t.Fatal("apply应恰新增两条归档审计")
	}
	again, err := runFilingRetention(t.Context(), pool, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if again.TasksDueForArchive != 0 || again.ArchivedThisRun != 0 || again.ArchivedInRecoveryWindow != 3 || again.ArchivedPastRecoveryWindow != 1 || retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit`) != countsAfter["audits"] {
		t.Fatalf("重复apply必须幂等且不新增审计: %+v", again)
	}
}

func TestUnarchivePostgresWindowOwnershipAuditAndNoContentChanges(t *testing.T) {
	h, pool := newPostgresHarness(t)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	h.service.now = func() time.Time { return now }
	created := h.create(t, "op-unarchive-pg-create", "归档恢复涉及敏感标题", generationContent, generationRV)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID + "/unarchive"
	before := h.getTask(t, created.TaskID)
	assertCode(t, h.do(http.MethodPost, base, "{}"), http.StatusConflict, "task_not_archived")
	if n := retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit WHERE task_id=$1 AND action='unarchive'`, created.TaskID); n != 0 {
		t.Fatal("未归档任务不得写恢复审计")
	}
	archivedAt := now.Add(-30 * 24 * time.Hour)
	if _, err := pool.Exec(t.Context(), `UPDATE filing_tasks SET status='archived',archived_at=$2 WHERE id=$1`, created.TaskID, archivedAt); err != nil {
		t.Fatal(err)
	}
	// 跨账号/跨单位、匿名、非法任务与畸形请求均不得恢复或调用审计写入。
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		assertCode(t, h.do(http.MethodPost, base, "{}"), http.StatusNotFound, "not_found")
	}
	h.setAnonymous()
	assertCode(t, h.do(http.MethodPost, base, "{}"), http.StatusUnauthorized, "authentication_required")
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/bad-id/unarchive", "{}"), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodPost, base+`?now=2099-01-01`, "{}"), http.StatusBadRequest, "invalid_input")
	for _, raw := range []string{`{"archivedAt":"2099-01-01T00:00:00Z"}`, `{"expectedRevision":1}`, `[]`, `{`, `null`} {
		assertCode(t, h.do(http.MethodPost, base, raw), http.StatusBadRequest, "invalid_input")
	}
	if active := h.getTask(t, created.TaskID); active.Status != "archived" || active.ArchivedAt == nil || !active.ArchivedAt.Equal(archivedAt) {
		t.Fatal("被拒绝的恢复不得更改归档状态/时间")
	}
	// 恰好30天边界仍可恢复；只改状态/archived_at并写一条最小审计，原修订/正文/摘要/updatedAt/回执不变。
	revisionsBefore := retentionCount(t, pool, `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID)
	requestsBefore := retentionCount(t, pool, `SELECT count(*) FROM filing_task_requests WHERE task_id=$1`, created.TaskID)
	auditsBefore := retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit WHERE task_id=$1`, created.TaskID)
	response := h.do(http.MethodPost, base, "{}")
	if response.Code != http.StatusOK {
		t.Fatalf("窗口边界恢复HTTP%d: %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("恢复响应禁缓存/嗅探头缺失")
	}
	raw := decodeMap(t, response)
	if len(raw) != 4 || raw["taskId"] != created.TaskID || raw["status"] != "active" || raw["revision"].(float64) != 1 {
		t.Fatalf("恢复响应不符: %v", raw)
	}
	if archivedValue, exists := raw["archivedAt"]; !exists || archivedValue != nil {
		t.Fatalf("恢复响应必须显式archivedAt:null: %v", raw)
	}
	if _, exists := raw["title"]; exists {
		t.Fatal("恢复响应不得返回标题/正文")
	}
	after := h.getTask(t, created.TaskID)
	if after.Status != "active" || after.ArchivedAt != nil || after.CurrentRevision != 1 || after.ResourceVersion != generationRV || after.ContentDigest != before.ContentDigest || !strings.EqualFold(string(after.Content), string(before.Content)) || !after.UpdatedAt.Equal(now) {
		t.Fatalf("恢复必须保留修订/正文/摘要/版本并将updated_at记为恢复时刻: before=%+v after=%+v", before, after)
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID) != revisionsBefore || retentionCount(t, pool, `SELECT count(*) FROM filing_task_requests WHERE task_id=$1`, created.TaskID) != requestsBefore {
		t.Fatal("恢复不得新增修订或操作回执")
	}
	if auditsAfter := retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit WHERE task_id=$1`, created.TaskID); auditsAfter != auditsBefore+1 {
		t.Fatalf("恢复应恰写一条元数据审计: %d -> %d", auditsBefore, auditsAfter)
	}
	var action, source, operation, actor, rv, auditJSON string
	var baseRev, resultRev int64
	var changed bool
	if err := pool.QueryRow(t.Context(), `SELECT action,source,operation_id,actor_user_id::text,resource_version,base_revision,result_revision,changed,row_to_json(a)::text FROM filing_task_audit a WHERE task_id=$1 AND action='unarchive'`, created.TaskID).Scan(&action, &source, &operation, &actor, &rv, &baseRev, &resultRev, &changed, &auditJSON); err != nil {
		t.Fatal(err)
	}
	if action != actionUnarchive || source != sourceRetentionUnarchive || operation != "retention.unarchive" || actor != ownerA || rv != generationRV || baseRev != 1 || resultRev != 1 || !changed {
		t.Fatalf("恢复审计字段错误: %s %s %s %s %s %d/%d %v", action, source, operation, actor, rv, baseRev, resultRev, changed)
	}
	if strings.Contains(auditJSON, "归档恢复涉及敏感标题") || strings.Contains(auditJSON, "生成测试大学") {
		t.Fatalf("恢复审计泄漏标题/正文: %s", auditJSON)
	}
	// 恢复是拥有者主动活动，刷新task.updated_at；同刻apply不得再次归档刚恢复的旧内容任务。
	retryReport, err := runFilingRetention(t.Context(), pool, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if retryReport.TasksDueForArchive != 0 || retryReport.ArchivedThisRun != 0 || h.getTask(t, created.TaskID).Status != "active" {
		t.Fatalf("刚恢复任务不应立即被再次归档: %+v", retryReport)
	}
	assertCode(t, h.do(http.MethodPost, base, "{}"), http.StatusConflict, "task_not_archived")
	// 超过30天一秒：明确restore_window_expired，不恢复、不新增审计、不删除。
	expiredAt := now.Add(-30*24*time.Hour - time.Second)
	if _, err := pool.Exec(t.Context(), `UPDATE filing_tasks SET status='archived',archived_at=$2 WHERE id=$1`, created.TaskID, expiredAt); err != nil {
		t.Fatal(err)
	}
	auditsBeforeExpired := retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit WHERE task_id=$1`, created.TaskID)
	assertCode(t, h.do(http.MethodPost, base, "{}"), http.StatusConflict, "restore_window_expired")
	var status string
	var storedArchived time.Time
	if err := pool.QueryRow(t.Context(), `SELECT status,archived_at FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&status, &storedArchived); err != nil {
		t.Fatal(err)
	}
	if status != "archived" || !storedArchived.Equal(expiredAt) {
		t.Fatalf("过期恢复失败不得改状态/时间: %s %v", status, storedArchived)
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_task_audit WHERE task_id=$1`, created.TaskID) != auditsBeforeExpired {
		t.Fatal("过期恢复拒绝不得写审计")
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_tasks WHERE id=$1`, created.TaskID) != 1 {
		t.Fatal("过期归档不得被删除")
	}
}
