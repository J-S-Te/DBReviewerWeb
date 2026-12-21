package filingassistant

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/migrations"
)

// TestMigration158PreservesLegacyTasksAndAuditActions 用途 验证归档迁移保留旧任务和审计动作。
// 参数 t 为独立数据库测试上下文。
// 返回值 无，迁移或断言失败时报告错误。
func TestMigration158PreservesLegacyTasksAndAuditActions(t *testing.T) {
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
	defer admin.Close()
	schema := fmt.Sprintf("filing_retention_migration_%d", time.Now().UnixNano())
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
	defer pool.Close()
	files, err := filepath.Glob("../../migrations/[0-9][0-9][0-9]_*.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	if _, err := pool.Exec(t.Context(), `CREATE TABLE schema_migrations(name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	legacyCount := 0
	for _, path := range files {
		name := filepath.Base(path)
		if name >= "158_" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), string(data)); err != nil {
			t.Fatalf("应用历史迁移%s失败: %v", name, err)
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO schema_migrations(name) VALUES($1)`, name); err != nil {
			t.Fatal(err)
		}
		legacyCount++
	}
	if legacyCount < 150 {
		t.Fatalf("历史迁移加载不完整: %d", legacyCount)
	}
	legacyNow := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	oldUpdate := legacyNow.Add(-250 * 24 * time.Hour)
	var activeID, archivedID string
	if err := pool.QueryRow(t.Context(), `INSERT INTO filing_tasks(unit_id,owner_user_id,title,status,resource_version,created_at,updated_at) VALUES($1,$2,'历史active原样','active','rv-legacy',$3,$4) RETURNING id::text`, unitA, ownerA, oldUpdate, oldUpdate).Scan(&activeID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `INSERT INTO filing_tasks(unit_id,owner_user_id,title,status,resource_version,created_at,updated_at) VALUES($1,$2,'历史archived兼容','archived','rv-legacy',$3,$4) RETURNING id::text`, unitA, ownerA, oldUpdate, oldUpdate.Add(24*time.Hour)).Scan(&archivedID); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(t.Context(), pool); err != nil {
		t.Fatalf("应用候选迁移158失败: %v", err)
	}
	if n := retentionCount(t, pool, `SELECT count(*) FROM schema_migrations WHERE name='158_filing_retention_archive.sql'`); n != 1 {
		t.Fatal("迁移158未登记")
	}
	var isNullable string
	if err := pool.QueryRow(t.Context(), `SELECT is_nullable FROM information_schema.columns WHERE table_schema=$1 AND table_name='filing_tasks' AND column_name='archived_at'`, schema).Scan(&isNullable); err != nil || isNullable != "YES" {
		t.Fatalf("archived_at必须是nullable timestamptz: %q %v", isNullable, err)
	}
	var activeTitle, activeStatus string
	var activeArchived *time.Time
	var activeCreated, activeUpdated time.Time
	if err := pool.QueryRow(t.Context(), `SELECT title,status,archived_at,created_at,updated_at FROM filing_tasks WHERE id=$1`, activeID).Scan(&activeTitle, &activeStatus, &activeArchived, &activeCreated, &activeUpdated); err != nil {
		t.Fatal(err)
	}
	if activeTitle != "历史active原样" || activeStatus != "active" || activeArchived != nil || !activeCreated.Equal(oldUpdate) || !activeUpdated.Equal(oldUpdate) {
		t.Fatalf("历史active数据必须原样保留且archived_at NULL: %s %s %v %v %v", activeTitle, activeStatus, activeArchived, activeCreated, activeUpdated)
	}
	var archivedTitle, archivedStatus string
	var archivedAt time.Time
	if err := pool.QueryRow(t.Context(), `SELECT title,status,archived_at FROM filing_tasks WHERE id=$1`, archivedID).Scan(&archivedTitle, &archivedStatus, &archivedAt); err != nil {
		t.Fatal(err)
	}
	if archivedTitle != "历史archived兼容" || archivedStatus != "archived" || !archivedAt.Equal(oldUpdate.Add(24*time.Hour)) {
		t.Fatalf("历史archived必须保留并用updated_at回填归档时间: %s %s %v", archivedTitle, archivedStatus, archivedAt)
	}
	// 状态/归档时间一致性约束真实验证。
	for _, sql := range []string{`UPDATE filing_tasks SET archived_at=now() WHERE id='` + activeID + `'`, `UPDATE filing_tasks SET archived_at=NULL WHERE id='` + archivedID + `'`, `UPDATE filing_tasks SET status='archived' WHERE id='` + activeID + `'`, `UPDATE filing_tasks SET status='active' WHERE id='` + archivedID + `'`} {
		if _, err := pool.Exec(t.Context(), sql); err == nil || !strings.Contains(err.Error(), "23514") {
			t.Fatalf("状态与archived_at不一致必须违反CHECK: %v", err)
		}
	}
	// 历史动作与新增archive/unarchive均可写；历史create/save/restore/extraction*/deep/handoff不因约束重建失效。
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_revisions(task_id,revision,parent_revision,actor,source,change_summary,content,content_digest,created_at,unit_id,owner_user_id) VALUES($1,1,NULL,$2,'create','迁移兼容审计','{}'::jsonb,decode(repeat('00',32),'hex'),$3,$4,$2)`, activeID, ownerA, legacyNow, unitA); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"create", "save", "restore", "extraction_apply", "extraction_undo", "deep_check", "handoff", "archive", "unarchive"} {
		var restoreFrom any
		if action == "restore" {
			restoreFrom = 1
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_audit(task_id,unit_id,owner_user_id,actor_user_id,action,operation_id,base_revision,result_revision,restore_from_revision,changed,source,resource_version) VALUES($1,$2,$3,$3,$4,$5,NULL,1,$6,true,'create','rv-legacy')`, activeID, unitA, ownerA, action, "migration-"+action, restoreFrom); err != nil {
			t.Fatalf("审计动作%s应兼容历史/新增: %v", action, err)
		}
	}
}
