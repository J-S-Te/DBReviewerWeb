package filingassistant

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// refreshResourceVersion 复用操作幂等域、任务行锁、修订配额、修订加密插入与审计，仅将同一内容绑定到助手最新资源版本。
func (s *postgresStore) refreshResourceVersion(ctx context.Context, unitID, ownerID string, command resourceRefreshCommand) (resourceRefreshResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return resourceRefreshResult{}, err
	}
	defer tx.Rollback(ctx)
	if err := lockOperation(ctx, tx, unitID, ownerID, command.OperationID); err != nil {
		return resourceRefreshResult{}, err
	}
	stored, found, err := lookupRequest(ctx, tx, unitID, ownerID, command.OperationID)
	if err != nil {
		return resourceRefreshResult{}, err
	}
	if found {
		receipt, err := replay(stored, actionSave, command.RequestDigest)
		if err != nil {
			return resourceRefreshResult{}, err
		}
		var newVersion, previousVersion string
		if err := tx.QueryRow(ctx, `SELECT resource_version FROM filing_task_audit WHERE task_id=$1 AND operation_id=$2 AND action='save' AND source=$3 AND result_revision=$4 ORDER BY id DESC LIMIT 1`,
			command.TaskID, command.OperationID, sourceResourceRefresh, receipt.Revision).Scan(&newVersion); err != nil {
			return resourceRefreshResult{}, err
		}
		if err := tx.QueryRow(ctx, `SELECT resource_version FROM filing_task_audit WHERE task_id=$1 AND result_revision=$2 ORDER BY id DESC LIMIT 1`,
			command.TaskID, receipt.Revision-1).Scan(&previousVersion); err != nil {
			return resourceRefreshResult{}, err
		}
		return resourceRefreshResult{TaskID: receipt.TaskID, Revision: receipt.Revision, PreviousResourceVersion: previousVersion, ResourceVersion: newVersion, Changed: true}, nil
	}
	var currentRevision int64
	var updatedAt time.Time
	var currentVersion, status string
	err = tx.QueryRow(ctx, `SELECT current_revision, updated_at, resource_version, status FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`,
		command.TaskID, unitID, ownerID).Scan(&currentRevision, &updatedAt, &currentVersion, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return resourceRefreshResult{}, errNotFound
	}
	if err != nil {
		return resourceRefreshResult{}, err
	}
	if err := requireTaskWritable(status); err != nil {
		return resourceRefreshResult{}, err
	}
	if currentRevision != command.ExpectedRevision {
		return resourceRefreshResult{}, &revisionConflict{CurrentRevision: currentRevision, UpdatedAt: updatedAt}
	}
	// 已是助手最新版本：按明确约定不增版、不写回执/审计；changed=false 自身已是可重复的无副作用结果。
	if currentVersion == command.LatestResourceVersion {
		return resourceRefreshResult{TaskID: command.TaskID, Revision: currentRevision, PreviousResourceVersion: currentVersion, ResourceVersion: currentVersion, Changed: false}, nil
	}
	if err := checkRevisionQuota(ctx, tx, command.TaskID); err != nil {
		return resourceRefreshResult{}, err
	}
	var plaintext string
	var ciphertext []byte
	var digest []byte
	var encryption string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(content::text,''), content_ciphertext, content_digest, encryption FROM filing_task_revisions WHERE task_id=$1 AND revision=$2`, command.TaskID, currentRevision).Scan(&plaintext, &ciphertext, &digest, &encryption); err != nil {
		return resourceRefreshResult{}, err
	}
	content, err := s.decryptRevisionContent(command.TaskID, currentRevision, []byte(plaintext), ciphertext, encryption)
	if err != nil {
		return resourceRefreshResult{}, err
	}
	newRevision := currentRevision + 1
	if err := s.insertRevision(ctx, tx, command.TaskID, newRevision, &currentRevision, ownerID, sourceResourceRefresh, refreshSummary, content, digest, unitID, ownerID); err != nil {
		return resourceRefreshResult{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE filing_tasks SET current_revision=$4, resource_version=$5, updated_at=clock_timestamp() WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3`,
		command.TaskID, unitID, ownerID, newRevision, command.LatestResourceVersion); err != nil {
		return resourceRefreshResult{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_requests (unit_id, operator_id, operation_id, action, request_digest, task_id, result_revision) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		unitID, ownerID, command.OperationID, actionSave, command.RequestDigest[:], command.TaskID, newRevision); err != nil {
		return resourceRefreshResult{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_audit (task_id, unit_id, owner_user_id, actor_user_id, action, operation_id, base_revision, result_revision, restore_from_revision, changed, source, resource_version) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULL,true,$9,$10)`,
		command.TaskID, unitID, ownerID, ownerID, actionSave, command.OperationID, currentRevision, newRevision, sourceResourceRefresh, command.LatestResourceVersion); err != nil {
		return resourceRefreshResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return resourceRefreshResult{}, err
	}
	return resourceRefreshResult{TaskID: command.TaskID, Revision: newRevision, PreviousResourceVersion: currentVersion, ResourceVersion: command.LatestResourceVersion, Changed: true}, nil
}
