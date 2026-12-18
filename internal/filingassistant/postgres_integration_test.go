package filingassistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/migrations"
)

// newPostgresHarness 仅使用显式提供的隔离测试库，并在随机 schema 中应用真实迁移。
// 参数 t 为测试上下文；未提供 GRADE_FILING_ASSISTANT_TEST_DSN 时跳过，绝不回退到业务连接。
// 返回值 使用真实 PostgreSQL 存储及临时权限解析器的测试夹具。
func newPostgresHarness(t *testing.T) (*testHarness, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("GRADE_FILING_ASSISTANT_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_FILING_ASSISTANT_TEST_DSN")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgxpool.NewWithConfig(t.Context(), config.Copy())
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.Ping(t.Context()); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("filing_assistant_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	})
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := migrations.Apply(t.Context(), pool); err != nil {
		t.Fatalf("应用真实迁移失败: %v", err)
	}
	h := &testHarness{t: t, actor: access.Principal{ID: ownerA, Role: access.Operator, SubjectID: unitA}, hasActor: true}
	h.service = New(pool)
	h.service.principal = func(context.Context) (access.Principal, bool) {
		h.mu.RLock()
		defer h.mu.RUnlock()
		return h.actor, h.hasActor
	}
	mux := http.NewServeMux()
	h.service.Register(mux)
	h.handler = mux
	return h, pool
}

// TestTaskPostgresLifecycle 核对真实事务中的归属、不可变修订、幂等、冲突、审计最小化和恢复。
// 参数 t 需要隔离 PostgreSQL 的测试上下文。
// 返回值 无，数据库约束、SQL 参数或事务语义不符时失败。
func TestTaskPostgresLifecycle(t *testing.T) {
	h, pool := newPostgresHarness(t)
	base := "/api/operator/filing-assistant/tasks"
	created := h.create(t, "op-pg-create", "真实数据库任务", contentA, "rv-1")
	detail := h.getTask(t, created.TaskID)
	if detail.Title != "真实数据库任务" || detail.CurrentRevision != 1 || detail.ResourceVersion != "rv-1" || detail.Actor != ownerA || detail.Source != "create" {
		t.Fatalf("真实数据库创建详情错误: %+v", detail)
	}
	var storedUnit, storedOwner string
	if err := pool.QueryRow(t.Context(), `SELECT unit_id::text, owner_user_id::text FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&storedUnit, &storedOwner); err != nil {
		t.Fatal(err)
	}
	if storedUnit != unitA || storedOwner != ownerA {
		t.Fatalf("库内归属必须来自会话: unit=%s owner=%s", storedUnit, storedOwner)
	}
	path := base + "/" + created.TaskID
	// 同单位另一账号在本包假会话中直接发请求，验证 SQL 同样隔离。
	h.setActor(access.Principal{ID: ownerB, Role: access.Operator, SubjectID: unitA})
	for _, item := range []struct{ method, path, body string }{
		{http.MethodGet, path, ""},
		{http.MethodPost, path + "/save", saveBody(t, "op-pg-foreign", 1, contentB, "manual", "越权", "rv-x")},
		{http.MethodGet, path + "/versions", ""},
		{http.MethodGet, path + "/versions/1", ""},
		{http.MethodPost, path + "/restore", restoreBody(t, "op-pg-foreign-restore", 1, 1)},
	} {
		assertCode(t, h.do(item.method, item.path, item.body), http.StatusNotFound, "not_found")
	}
	if emptyPage := decodeMap(t, h.do(http.MethodGet, base, "")); emptyPage["items"] == nil {
		t.Fatal("空列表应返回数组")
	}
	h.setActor(access.Principal{ID: ownerA, Role: access.Operator, SubjectID: unitA})
	save := func(body string) *httptest.ResponseRecorder { return h.do(http.MethodPost, path+"/save", body) }
	// 同内容无变化：不增版、不更新任务，仍写独立请求和审计。
	noop := save(saveBody(t, "op-pg-noop", 1, contentA, "assistant", "无变化", "rv-ignored"))
	if noop.Code != http.StatusOK {
		t.Fatalf("真实数据库无变化保存失败: %d %s", noop.Code, noop.Body.String())
	}
	// 真正的第二版。
	changed := save(saveBody(t, "op-pg-save", 1, contentB, "manual", "补充选课数据", "rv-2"))
	if changed.Code != http.StatusOK {
		t.Fatalf("真实数据库保存失败: %d %s", changed.Code, changed.Body.String())
	}
	var receipt Receipt
	_ = json.Unmarshal(changed.Body.Bytes(), &receipt)
	if receipt.Revision != 2 {
		t.Fatalf("真实数据库第二版回执错误: %+v", receipt)
	}
	// 原样重放与过期冲突。
	replay := save(saveBody(t, "op-pg-save", 1, contentB, "manual", "补充选课数据", "rv-2"))
	if replay.Code != http.StatusOK || replay.Body.String() != changed.Body.String() {
		t.Fatalf("真实数据库重放不一致: %d %s", replay.Code, replay.Body.String())
	}
	assertCode(t, save(saveBody(t, "op-pg-save", 1, contentC, "manual", "换内容", "rv-2")), http.StatusConflict, "operation_conflict")
	conflict := assertCode(t, save(saveBody(t, "op-pg-stale", 1, contentC, "manual", "旧修订", "rv-3")), http.StatusConflict, "revision_conflict")
	if conflict["currentRevision"].(float64) != 2 || len(conflict) != 4 {
		t.Fatalf("真实数据库冲突返回不符: %v", conflict)
	}
	// 从第 1 版恢复，必须派生第 3 版但保留第 2 版和当前资源版本 rv-2。
	restore := h.do(http.MethodPost, path+"/restore", restoreBody(t, "op-pg-restore", 2, 1))
	if restore.Code != http.StatusOK {
		t.Fatalf("真实数据库恢复失败: %d %s", restore.Code, restore.Body.String())
	}
	_ = json.Unmarshal(restore.Body.Bytes(), &receipt)
	if receipt.Revision != 3 {
		t.Fatalf("真实数据库恢复回执错误: %+v", receipt)
	}
	restored := h.getTask(t, created.TaskID)
	if restored.CurrentRevision != 3 || restored.ResourceVersion != "rv-2" || restored.Source != "restore" || restored.ChangeSummary != "恢复自第 1 版" || restored.ParentRevision == nil || *restored.ParentRevision != 2 {
		t.Fatalf("真实数据库恢复详情错误: %+v", restored)
	}
	var restoredContent Content
	if err := json.Unmarshal(restored.Content, &restoredContent); err != nil || restoredContent.Objects[0].Sheets[0]["form_t6_01_name"] != "学生数据" {
		t.Fatalf("真实数据库恢复内容不是旧版: %s %v", restored.Content, err)
	}
	if twice := h.do(http.MethodPost, path+"/restore", restoreBody(t, "op-pg-restore", 2, 1)); twice.Code != http.StatusOK || twice.Body.String() != restore.Body.String() {
		t.Fatalf("真实数据库恢复重放不一致: %d %s", twice.Code, twice.Body.String())
	}
	versions := h.do(http.MethodGet, path+"/versions", "")
	var list revisionPage
	if err := json.Unmarshal(versions.Body.Bytes(), &list); err != nil || len(list.Items) != 3 || list.Items[0].Revision != 3 || list.Items[2].Revision != 1 {
		t.Fatalf("真实数据库历史列表错误: %s %v", versions.Body.String(), err)
	}
	second := decodeMap(t, h.do(http.MethodGet, path+"/versions/2", ""))
	if !strings.Contains(mustEncode(t, second["content"]), "选课数据") {
		t.Fatalf("恢复改写了旧版内容: %v", second)
	}
	// 数据库写入次数与最小元数据审计。
	var revisionCount, requestCount int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID).Scan(&revisionCount); err != nil || revisionCount != 3 {
		t.Fatalf("应只有 3 个不可变修订，实际 %d，%v", revisionCount, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_requests WHERE task_id=$1`, created.TaskID).Scan(&requestCount); err != nil || requestCount != 4 {
		t.Fatalf("创建、无变化、一次保存、恢复应各一条操作记录，实际 %d，%v", requestCount, err)
	}
	rows, err := pool.Query(t.Context(), `SELECT action, changed, source, base_revision, result_revision, restore_from_revision FROM filing_task_audit WHERE task_id=$1 ORDER BY id`, created.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type auditRow struct {
		action, source string
		changed        bool
		base, result   int64
		baseNull       pgtype.Int8
		from           pgtype.Int8
	}
	audits := make([]auditRow, 0)
	for rows.Next() {
		var row auditRow
		if err := rows.Scan(&row.action, &row.changed, &row.source, &row.baseNull, &row.result, &row.from); err != nil {
			t.Fatal(err)
		}
		if row.baseNull.Valid {
			row.base = row.baseNull.Int64
		}
		audits = append(audits, row)
	}
	if len(audits) != 4 || audits[0].action != "create" || !audits[0].changed || audits[1].action != "save" || audits[1].changed || audits[1].base != 1 || audits[1].result != 1 || audits[2].changed != true || audits[2].result != 2 || audits[3].action != "restore" || !audits[3].from.Valid || audits[3].from.Int64 != 1 {
		t.Fatalf("元数据审计不符: %+v", audits)
	}
	var forbiddenColumns int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='filing_task_audit' AND column_name IN ('content','title','change_summary','request_body')`).Scan(&forbiddenColumns); err != nil || forbiddenColumns != 0 {
		t.Fatalf("审计表不得含正文列: %d %v", forbiddenColumns, err)
	}
}

// TestTaskPostgresConcurrency 验证真实行锁、操作编号串行化与唯一约束下的并发结果。
// 参数 t 需要隔离 PostgreSQL 的测试上下文。
// 返回值 无，出现双写、双版本或冲突时泄露公开字段外信息即失败。
func TestTaskPostgresConcurrency(t *testing.T) {
	h, pool := newPostgresHarness(t)
	base := "/api/operator/filing-assistant/tasks"
	created := h.create(t, "op-pg-race-create", "并发任务", contentA, "rv-1")
	path := base + "/" + created.TaskID + "/save"
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for _, payload := range []string{
		saveBody(t, "op-pg-race-a", 1, contentB, "manual", "甲", "rv-a"),
		saveBody(t, "op-pg-race-b", 1, contentC, "manual", "乙", "rv-b"),
	} {
		wg.Add(1)
		go func(body string) {
			defer wg.Done()
			<-start
			responses <- h.do(http.MethodPost, path, body)
		}(payload)
	}
	close(start)
	wg.Wait()
	close(responses)
	successes, conflicts := 0, 0
	for response := range responses {
		if response.Code == http.StatusOK {
			successes++
			continue
		}
		conflicts++
		payload := assertCode(t, response, http.StatusConflict, "revision_conflict")
		if payload["currentRevision"].(float64) != 2 || len(payload) != 4 {
			t.Fatalf("真实并发冲突返回不对: %v", payload)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("真实并发应一成一冲突，实际 %d/%d", successes, conflicts)
	}
	var revisionCount, saveRequests int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID).Scan(&revisionCount); err != nil || revisionCount != 2 {
		t.Fatalf("真实并发后应只有 2 个修订，实际 %d，%v", revisionCount, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_requests WHERE task_id=$1 AND action='save'`, created.TaskID).Scan(&saveRequests); err != nil || saveRequests != 1 {
		t.Fatalf("失败冲突不应留下成功回执，实际 %d，%v", saveRequests, err)
	}
	// 相同操作编号和相同请求同时提交：串行化后一个真正写入，另一个回放原回执。
	start = make(chan struct{})
	sameResponses := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			sameResponses <- h.do(http.MethodPost, path, saveBody(t, "op-pg-race-same", 2, contentD, "manual", "同请求", "rv-d"))
		}()
	}
	close(start)
	wg.Wait()
	close(sameResponses)
	for response := range sameResponses {
		if response.Code != http.StatusOK {
			t.Fatalf("同操作并发应返回原回执: %d %s", response.Code, response.Body.String())
		}
		var receipt Receipt
		if err := json.Unmarshal(response.Body.Bytes(), &receipt); err != nil || receipt.TaskID != created.TaskID || receipt.Revision != 3 {
			t.Fatalf("同操作并发回执错误: %s %v", response.Body.String(), err)
		}
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID).Scan(&revisionCount); err != nil || revisionCount != 3 {
		t.Fatalf("同操作并发只应写入一版，实际 %d，%v", revisionCount, err)
	}
	// 两个完全相同的新建请求并发：唯一作用域只允许一个任务，双方得到同一回执。
	createStart := make(chan struct{})
	createResponses := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-createStart
			createResponses <- h.do(http.MethodPost, base, createBody(t, "op-pg-create-race", "并发创建", contentA, "rv-1"))
		}()
	}
	close(createStart)
	wg.Wait()
	close(createResponses)
	var first Receipt
	for response := range createResponses {
		if response.Code != http.StatusCreated {
			t.Fatalf("相同创建并发失败: %d %s", response.Code, response.Body.String())
		}
		var receipt Receipt
		if err := json.Unmarshal(response.Body.Bytes(), &receipt); err != nil || receipt.TaskID == "" {
			t.Fatal(err)
		}
		if first.TaskID == "" {
			first = receipt
		} else if first != receipt {
			t.Fatalf("相同创建并发回执不同: %+v / %+v", first, receipt)
		}
	}
	var taskCount int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_tasks WHERE unit_id=$1 AND owner_user_id=$2`, unitA, ownerA).Scan(&taskCount); err != nil || taskCount != 2 {
		t.Fatalf("并发创建应只增加一个任务，实际总数 %d，%v", taskCount, err)
	}
}
