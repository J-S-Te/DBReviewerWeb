package main

import (
	"os"
	"testing"

	"grade-business/migrations"
)

// TestRenamedMigrationUpgrade 用途 验证已建表和函数的旧版数据库可以重复升级且历史记录不丢失。
// 参数 t 为隔离数据库回归测试上下文。
// 返回值 无，旧记录丢失、重复执行迁移或新版本缺失时测试失败。
func TestRenamedMigrationUpgrade(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要独立测试库 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	ctx := t.Context()
	if err := migrations.Apply(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO access_events(event,target) VALUES ('compatibility','fixture');
		UPDATE schema_migrations SET name=CASE name
			WHEN '136_screen_watermark_settings.sql' THEN '137_screen_watermark_settings.sql'
			WHEN '143_report_ai_review_source_gate.sql' THEN '136_report_ai_review_source_gate.sql'
			WHEN '144_report_review_watermark_read.sql' THEN '138_report_review_watermark_read.sql'
			ELSE name END WHERE name IN ('136_screen_watermark_settings.sql',
				'143_report_ai_review_source_gate.sql','144_report_review_watermark_read.sql')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrations.Apply(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrations.Verify(ctx, db); err != nil {
		t.Fatal(err)
	}
	var versions, events int
	err := db.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM schema_migrations WHERE name IN ('137_screen_watermark_settings.sql',
			'136_report_ai_review_source_gate.sql','138_report_review_watermark_read.sql')),
		(SELECT count(*) FROM access_events WHERE event='compatibility' AND target='fixture')`).Scan(&versions, &events)
	if err != nil || versions != 3 || events != 1 {
		t.Fatalf("旧迁移记录 %d，旧审计事件 %d，查询错误 %v", versions, events, err)
	}
}
