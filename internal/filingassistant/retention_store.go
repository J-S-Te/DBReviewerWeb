package filingassistant

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func nullableTimestamp(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	copied := value.Time
	return &copied
}

type taskUnarchiveResult struct {
	TaskID   string
	Revision int64
}

// requireTaskWritable 是归档保护的统一状态判定；读取/历史接口不使用它，保存等所有写事务在任务行锁下调用。
func requireTaskWritable(status string) error {
	if status == "archived" {
		return errTaskArchived
	}
	return nil
}

// unarchive 仅同归属且已归档任务在30天恢复窗口内（含边界）可恢复；不改修订/内容/updated_at，不删除旧结果。
func (s *postgresStore) unarchive(ctx context.Context, unitID, ownerID, taskID, actorID string, now time.Time) (taskUnarchiveResult, error) {
	now = now.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return taskUnarchiveResult{}, err
	}
	defer tx.Rollback(ctx)
	var status string
	var archivedAt *time.Time
	var revision int64
	var resourceVersion string
	err = tx.QueryRow(ctx, `SELECT status, archived_at, current_revision, resource_version FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, taskID, unitID, ownerID).Scan(&status, &archivedAt, &revision, &resourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return taskUnarchiveResult{}, errNotFound
	}
	if err != nil {
		return taskUnarchiveResult{}, err
	}
	if status != "archived" || archivedAt == nil {
		return taskUnarchiveResult{}, errTaskNotArchived
	}
	if archivedAt.Before(now.Add(-RetentionRestoreDays * 24 * time.Hour)) {
		return taskUnarchiveResult{}, errRestoreWindowExpired
	}
	// 恢复是当前拥有者主动活动：刷新任务活动时间，避免刚恢复的旧任务在下一次归档扫描立即再次归档；不创建修订、不改正文/资源版本。
	if _, err := tx.Exec(ctx, `UPDATE filing_tasks SET status='active', archived_at=NULL, updated_at=$4 WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 AND status='archived'`, taskID, unitID, ownerID, now); err != nil {
		return taskUnarchiveResult{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_audit (task_id, unit_id, owner_user_id, actor_user_id, action, operation_id, base_revision, result_revision, restore_from_revision, changed, source, resource_version) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULL,true,$9,$10)`,
		taskID, unitID, ownerID, actorID, actionUnarchive, "retention.unarchive", revision, revision, sourceRetentionUnarchive, resourceVersion); err != nil {
		return taskUnarchiveResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return taskUnarchiveResult{}, err
	}
	return taskUnarchiveResult{TaskID: taskID, Revision: revision}, nil
}
