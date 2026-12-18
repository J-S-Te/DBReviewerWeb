package filingassistant

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// lockOwnerTaskQuota 串行化同一单位、同一所有者的任务创建，保证“计数后插入”在并发下不突破上限。
// 其他修改不创建任务，不需要获取该锁；锁按事务自动释放。
func lockOwnerTaskQuota(ctx context.Context, tx pgx.Tx, unitID, ownerID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"filing-assistant-task-quota:"+unitID+":"+ownerID)
	return err
}

// checkOwnerTaskQuota 在独立创建事务中调用，调用方必须已持有 lockOwnerTaskQuota 的事务锁。
func checkOwnerTaskQuota(ctx context.Context, tx pgx.Tx, unitID, ownerID string) error {
	var count int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM filing_tasks WHERE unit_id=$1 AND owner_user_id=$2`, unitID, ownerID).Scan(&count); err != nil {
		return err
	}
	if count >= maxTasksPerOwner {
		return quotaError(quotaDimensionTasks, maxTasksPerOwner)
	}
	return nil
}

// checkRevisionQuota 在任务行 FOR UPDATE 锁内、插入新修订之前执行；历史只增不删，因此并发新增不会绕过检查。
func checkRevisionQuota(ctx context.Context, tx pgx.Tx, taskID string) error {
	var count int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, taskID).Scan(&count); err != nil {
		return err
	}
	if count >= maxRevisionsPerTask {
		return quotaError(quotaDimensionRevisions, maxRevisionsPerTask)
	}
	return nil
}

// importQuotaError 根据已提交的导入计数和字节数判断新增原件是否超限；优先返回记录数维度。
func importQuotaError(count, bytes, incoming int64) error {
	if count >= maxImportsPerTask {
		return quotaError(quotaDimensionImports, maxImportsPerTask)
	}
	if incoming > maxImportBytesPerTask || bytes > maxImportBytesPerTask-incoming {
		return quotaError(quotaDimensionImportBytes, maxImportBytesPerTask)
	}
	return nil
}

// checkImportQuotaInTx 在任务行锁内同时统计已归档导入与活动导入作业预留的原件数量/原始字节；失败/取消释放，成功转换不重复计。
func checkImportQuotaInTx(ctx context.Context, tx pgx.Tx, unitID, ownerID, taskID string, incoming int64) error {
	return checkImportQuotaInTxExcluding(ctx, tx, unitID, ownerID, taskID, incoming, "")
}
func checkImportQuotaInTxExcluding(ctx context.Context, tx pgx.Tx, unitID, ownerID, taskID string, incoming int64, excludeJobID string) error {
	var count, bytes int64
	var exclude any
	if excludeJobID != "" {
		exclude = excludeJobID
	}
	if err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM filing_task_imports WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3) + (SELECT count(*) FROM filing_task_import_jobs WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3 AND status IN ('queued','running') AND ($4::uuid IS NULL OR id<>$4::uuid)),
		(SELECT COALESCE(sum(COALESCE(octet_length(original_bytes), original_plaintext_size, 0)),0)::bigint FROM filing_task_imports WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3) + (SELECT COALESCE(sum(original_plaintext_size),0)::bigint FROM filing_task_import_jobs WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3 AND status IN ('queued','running') AND ($4::uuid IS NULL OR id<>$4::uuid))`,
		taskID, unitID, ownerID, exclude).Scan(&count, &bytes); err != nil {
		return err
	}
	return importQuotaError(count, bytes, incoming)
}

// checkImportQuota 为上传入口提供不写库的早期容量门禁，避免已满时调用取证和映射；权威检查仍在 createImport 锁内重做。
func (s *postgresStore) checkImportQuota(ctx context.Context, unitID, ownerID, taskID string, incoming int64) error {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3)`,
		taskID, unitID, ownerID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errNotFound
	}
	var count, bytes int64
	if err := s.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM filing_task_imports WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3) + (SELECT count(*) FROM filing_task_import_jobs WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3 AND status IN ('queued','running')),
		(SELECT COALESCE(sum(COALESCE(octet_length(original_bytes), original_plaintext_size, 0)),0)::bigint FROM filing_task_imports WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3) + (SELECT COALESCE(sum(original_plaintext_size),0)::bigint FROM filing_task_import_jobs WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3 AND status IN ('queued','running'))`,
		taskID, unitID, ownerID).Scan(&count, &bytes); err != nil {
		return err
	}
	return importQuotaError(count, bytes, incoming)
}
