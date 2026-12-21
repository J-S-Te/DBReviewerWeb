package filingassistant

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/privacy"
)

type postgresStore struct {
	pool      *pgxpool.Pool
	protector *privacy.Protector
}

type storedRequest struct {
	action         string
	digest         []byte
	taskID         string
	resultRevision int64
}

func nullableInt64(value pgtype.Int8) *int64 {
	if !value.Valid {
		return nil
	}
	number := value.Int64
	return &number
}

// lockOperation 串行化同一单位的同一操作编号；事务回滚自动释放。
func lockOperation(ctx context.Context, tx pgx.Tx, unitID, ownerID, operationID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"filing-assistant-operation:"+unitID+":"+ownerID+":"+operationID)
	return err
}

// lookupRequest 按已认证单位和操作者查询幂等记录，绝不跨归属匹配操作编号。
func lookupRequest(ctx context.Context, tx pgx.Tx, unitID, ownerID, operationID string) (storedRequest, bool, error) {
	var stored storedRequest
	err := tx.QueryRow(ctx, `SELECT action, request_digest, task_id::text, result_revision
		FROM filing_task_requests WHERE unit_id=$1 AND operator_id=$2 AND operation_id=$3`,
		unitID, ownerID, operationID).Scan(&stored.action, &stored.digest, &stored.taskID, &stored.resultRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return stored, false, nil
	}
	if err != nil {
		return stored, false, err
	}
	return stored, true, nil
}

// replay 比较动作和完整请求摘要，相同则返回原回执，不同一律视为操作编号冲突。
func replay(stored storedRequest, action string, digest [32]byte) (Receipt, error) {
	if stored.action != action || !bytes.Equal(stored.digest, digest[:]) {
		return Receipt{}, errOperationConflict
	}
	return Receipt{TaskID: stored.taskID, Revision: stored.resultRevision}, nil
}

func (s *postgresStore) create(ctx context.Context, unitID, ownerID string, cmd createCommand) (Receipt, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer tx.Rollback(ctx)
	if err := lockOperation(ctx, tx, unitID, ownerID, cmd.OperationID); err != nil {
		return Receipt{}, err
	}
	stored, found, err := lookupRequest(ctx, tx, unitID, ownerID, cmd.OperationID)
	if err != nil {
		return Receipt{}, err
	}
	if found {
		return replay(stored, actionCreate, cmd.RequestDigest)
	}
	if err := lockOwnerTaskQuota(ctx, tx, unitID, ownerID); err != nil {
		return Receipt{}, err
	}
	if err := checkOwnerTaskQuota(ctx, tx, unitID, ownerID); err != nil {
		return Receipt{}, err
	}
	var taskID string
	if s.protector == nil {
		err = tx.QueryRow(ctx, `INSERT INTO filing_tasks(unit_id, owner_user_id, title, resource_version)
			VALUES($1, $2, $3, $4) RETURNING id::text`,
			unitID, ownerID, cmd.Title, cmd.ResourceVersion).Scan(&taskID)
		if err != nil {
			return Receipt{}, err
		}
	} else {
		taskID, err = newUUID()
		if err != nil {
			return Receipt{}, errFilingEncryption
		}
		titleCipher, encErr := s.encryptField(taskTitleScope(taskID), []byte(cmd.Title))
		if encErr != nil {
			return Receipt{}, errFilingEncryption
		}
		_, err = tx.Exec(ctx, `INSERT INTO filing_tasks(id, unit_id, owner_user_id, title, title_ciphertext, resource_version, encryption)
			VALUES($1,$2,$3,NULL,$4,$5,$6)`, taskID, unitID, ownerID, titleCipher, cmd.ResourceVersion, encryptionModeEncrypted)
		if err != nil {
			return Receipt{}, err
		}
	}
	err = s.insertRevision(ctx, tx, taskID, 1, nil, ownerID, sourceCreate, "创建填报任务", cmd.Content, cmd.ContentDigest[:], unitID, ownerID)
	if err != nil {
		return Receipt{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO filing_task_requests
		(unit_id, operator_id, operation_id, action, request_digest, task_id, result_revision)
		VALUES($1, $2, $3, $4, $5, $6, 1)`,
		unitID, ownerID, cmd.OperationID, actionCreate, cmd.RequestDigest[:], taskID)
	if err != nil {
		return Receipt{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO filing_task_audit
		(task_id, unit_id, owner_user_id, actor_user_id, action, operation_id, base_revision, result_revision, restore_from_revision, changed, source, resource_version)
		VALUES($1, $2, $3, $4, $5, $6, NULL, 1, NULL, true, $7, $8)`,
		taskID, unitID, ownerID, ownerID, actionCreate, cmd.OperationID, sourceCreate, cmd.ResourceVersion)
	if err != nil {
		return Receipt{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Receipt{}, err
	}
	return Receipt{TaskID: taskID, Revision: 1}, nil
}

func (s *postgresStore) list(ctx context.Context, unitID, ownerID string, limit int, after *listPosition) ([]TaskSummary, *listPosition, error) {
	query := `SELECT id::text, COALESCE(title,''), title_ciphertext, encryption, status, archived_at, resource_version, current_revision, created_at, updated_at
		FROM filing_tasks WHERE unit_id=$1 AND owner_user_id=$2`
	args := []any{unitID, ownerID}
	if after != nil {
		query += ` AND (updated_at, id) < ($3::timestamptz, $4::uuid)`
		args = append(args, after.UpdatedAt, after.ID)
	}
	query += ` ORDER BY updated_at DESC, id DESC LIMIT $` + fmt.Sprint(len(args)+1)
	args = append(args, limit+1)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := make([]TaskSummary, 0, limit)
	for rows.Next() {
		var item TaskSummary
		var archivedAt pgtype.Timestamptz
		var titleText, titleMode string
		var titleCipher []byte
		if err := rows.Scan(&item.ID, &titleText, &titleCipher, &titleMode, &item.Status, &archivedAt, &item.ResourceVersion, &item.CurrentRevision, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, nil, err
		}
		titlePlain, decryptErr := s.decryptStoredField(taskTitleScope(item.ID), []byte(titleText), titleCipher, titleMode)
		if decryptErr != nil {
			return nil, nil, errFilingDecryption
		}
		item.Title = string(titlePlain)
		item.ArchivedAt = nullableTimestamp(archivedAt)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var next *listPosition
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		next = &listPosition{UpdatedAt: last.UpdatedAt, ID: last.ID}
	}
	return items, next, nil
}

func (s *postgresStore) get(ctx context.Context, unitID, ownerID, taskID string) (TaskDetail, error) {
	var detail TaskDetail
	var content, titleText, summaryText string
	var contentCipher, titleCipher, summaryCipher []byte
	var taskEncryption, encryption string
	var digest []byte
	var parent pgtype.Int8
	var archivedAt pgtype.Timestamptz
	err := s.pool.QueryRow(ctx, `SELECT t.id::text, COALESCE(t.title,''), t.title_ciphertext, t.encryption, t.status, t.archived_at, t.resource_version, t.current_revision,
		t.created_at, t.updated_at, COALESCE(r.content::text,''), r.content_digest, r.parent_revision, r.actor::text,
		r.source, COALESCE(r.change_summary,''), r.change_summary_ciphertext, r.created_at, r.content_ciphertext, r.encryption
		FROM filing_tasks t JOIN filing_task_revisions r
		  ON r.task_id=t.id AND r.revision=t.current_revision
		WHERE t.id=$1 AND t.unit_id=$2 AND t.owner_user_id=$3`, taskID, unitID, ownerID).Scan(
		&detail.ID, &titleText, &titleCipher, &taskEncryption, &detail.Status, &archivedAt, &detail.ResourceVersion, &detail.CurrentRevision,
		&detail.CreatedAt, &detail.UpdatedAt, &content, &digest, &parent, &detail.Actor,
		&detail.Source, &summaryText, &summaryCipher, &detail.RevisionCreatedAt, &contentCipher, &encryption)
	if errors.Is(err, pgx.ErrNoRows) {
		return TaskDetail{}, errNotFound
	}
	if err != nil {
		return TaskDetail{}, err
	}
	titlePlain, err := s.decryptStoredField(taskTitleScope(taskID), []byte(titleText), titleCipher, taskEncryption)
	if err != nil {
		return TaskDetail{}, errFilingDecryption
	}
	summaryPlain, err := s.decryptStoredField(revisionSummaryScope(taskID, detail.CurrentRevision), []byte(summaryText), summaryCipher, encryption)
	if err != nil {
		return TaskDetail{}, errFilingDecryption
	}
	plain, err := s.decryptRevisionContent(taskID, detail.CurrentRevision, []byte(content), contentCipher, encryption)
	if err != nil {
		return TaskDetail{}, err
	}
	detail.Title = string(titlePlain)
	detail.ChangeSummary = string(summaryPlain)
	detail.Content = plain
	detail.ArchivedAt = nullableTimestamp(archivedAt)
	detail.ContentDigest = digestHex(digest)
	detail.ParentRevision = nullableInt64(parent)
	return detail, nil
}

func (s *postgresStore) save(ctx context.Context, unitID, ownerID string, cmd saveCommand) (Receipt, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer tx.Rollback(ctx)
	if err := lockOperation(ctx, tx, unitID, ownerID, cmd.OperationID); err != nil {
		return Receipt{}, err
	}
	stored, found, err := lookupRequest(ctx, tx, unitID, ownerID, cmd.OperationID)
	if err != nil {
		return Receipt{}, err
	}
	if found {
		return replay(stored, actionSave, cmd.RequestDigest)
	}
	var currentRevision int64
	var updatedAt time.Time
	var currentVersion, status string
	err = tx.QueryRow(ctx, `SELECT current_revision, updated_at, resource_version, status
		FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`,
		cmd.TaskID, unitID, ownerID).Scan(&currentRevision, &updatedAt, &currentVersion, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Receipt{}, errNotFound
	}
	if err != nil {
		return Receipt{}, err
	}
	if err := requireTaskWritable(status); err != nil {
		return Receipt{}, err
	}
	if currentRevision != cmd.ExpectedRevision {
		return Receipt{}, &revisionConflict{CurrentRevision: currentRevision, UpdatedAt: updatedAt}
	}
	// 即使无变化保存也先验证当前受保护正文可解密，损坏密文不得被摘要比较悄悄绕过。
	if _, err := s.loadContentForUpdate(ctx, tx, cmd.TaskID, currentRevision); err != nil {
		return Receipt{}, err
	}
	var currentDigest []byte
	err = tx.QueryRow(ctx, `SELECT content_digest FROM filing_task_revisions WHERE task_id=$1 AND revision=$2`,
		cmd.TaskID, currentRevision).Scan(&currentDigest)
	if err != nil {
		return Receipt{}, err
	}
	if bytes.Equal(currentDigest, cmd.ContentDigest[:]) {
		// 内容未变化：不增修订、不刷新 updatedAt、不改 resourceVersion，只保留幂等回执和元数据审计。
		_, err = tx.Exec(ctx, `INSERT INTO filing_task_requests
			(unit_id, operator_id, operation_id, action, request_digest, task_id, result_revision)
			VALUES($1, $2, $3, $4, $5, $6, $7)`,
			unitID, ownerID, cmd.OperationID, actionSave, cmd.RequestDigest[:], cmd.TaskID, currentRevision)
		if err != nil {
			return Receipt{}, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO filing_task_audit
			(task_id, unit_id, owner_user_id, actor_user_id, action, operation_id, base_revision, result_revision, restore_from_revision, changed, source, resource_version)
			VALUES($1, $2, $3, $4, $5, $6, $7, $7, NULL, false, $8, $9)`,
			cmd.TaskID, unitID, ownerID, ownerID, actionSave, cmd.OperationID, currentRevision, cmd.Source, currentVersion)
		if err != nil {
			return Receipt{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return Receipt{}, err
		}
		return Receipt{TaskID: cmd.TaskID, Revision: currentRevision}, nil
	}
	if err := checkRevisionQuota(ctx, tx, cmd.TaskID); err != nil {
		return Receipt{}, err
	}
	newRevision := currentRevision + 1
	err = s.insertRevision(ctx, tx, cmd.TaskID, newRevision, &currentRevision, ownerID, cmd.Source, cmd.ChangeSummary, cmd.Content, cmd.ContentDigest[:], unitID, ownerID)
	if err != nil {
		return Receipt{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE filing_tasks SET current_revision=$4, resource_version=$5, updated_at=clock_timestamp()
		WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3`,
		cmd.TaskID, unitID, ownerID, newRevision, cmd.ResourceVersion)
	if err != nil {
		return Receipt{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO filing_task_requests
		(unit_id, operator_id, operation_id, action, request_digest, task_id, result_revision)
		VALUES($1, $2, $3, $4, $5, $6, $7)`,
		unitID, ownerID, cmd.OperationID, actionSave, cmd.RequestDigest[:], cmd.TaskID, newRevision)
	if err != nil {
		return Receipt{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO filing_task_audit
		(task_id, unit_id, owner_user_id, actor_user_id, action, operation_id, base_revision, result_revision, restore_from_revision, changed, source, resource_version)
		VALUES($1, $2, $3, $4, $5, $6, $7, $8, NULL, true, $9, $10)`,
		cmd.TaskID, unitID, ownerID, ownerID, actionSave, cmd.OperationID, currentRevision, newRevision, cmd.Source, cmd.ResourceVersion)
	if err != nil {
		return Receipt{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Receipt{}, err
	}
	return Receipt{TaskID: cmd.TaskID, Revision: newRevision}, nil
}

func (s *postgresStore) listRevisions(ctx context.Context, unitID, ownerID, taskID string) ([]RevisionSummary, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.revision, r.parent_revision, r.actor::text, r.source,
		COALESCE(r.change_summary,''), r.change_summary_ciphertext, r.encryption, r.content_digest, r.created_at
		FROM filing_task_revisions r JOIN filing_tasks t ON t.id=r.task_id AND t.unit_id=r.unit_id AND t.owner_user_id=r.owner_user_id
		WHERE t.id=$1 AND t.unit_id=$2 AND t.owner_user_id=$3 ORDER BY r.revision DESC`,
		taskID, unitID, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]RevisionSummary, 0)
	for rows.Next() {
		var item RevisionSummary
		var parent pgtype.Int8
		var digest []byte
		var summaryText, mode string
		var summaryCipher []byte
		if err := rows.Scan(&item.Revision, &parent, &item.Actor, &item.Source, &summaryText, &summaryCipher, &mode, &digest, &item.CreatedAt); err != nil {
			return nil, err
		}
		summaryPlain, decryptErr := s.decryptStoredField(revisionSummaryScope(taskID, item.Revision), []byte(summaryText), summaryCipher, mode)
		if decryptErr != nil {
			return nil, errFilingDecryption
		}
		item.ChangeSummary = string(summaryPlain)
		item.ParentRevision = nullableInt64(parent)
		item.ContentDigest = digestHex(digest)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errNotFound
	}
	return items, nil
}

func (s *postgresStore) getRevision(ctx context.Context, unitID, ownerID, taskID string, revision int64) (RevisionDetail, error) {
	var detail RevisionDetail
	var parent pgtype.Int8
	var digest []byte
	var content, summaryText string
	var contentCipher, summaryCipher []byte
	var encryption string
	err := s.pool.QueryRow(ctx, `SELECT r.revision, r.parent_revision, r.actor::text, r.source,
		COALESCE(r.change_summary,''), r.change_summary_ciphertext, COALESCE(r.content::text,''), r.content_digest, r.created_at, r.content_ciphertext, r.encryption
		FROM filing_task_revisions r JOIN filing_tasks t ON t.id=r.task_id AND t.unit_id=r.unit_id AND t.owner_user_id=r.owner_user_id
		WHERE t.id=$1 AND t.unit_id=$2 AND t.owner_user_id=$3 AND r.revision=$4`,
		taskID, unitID, ownerID, revision).Scan(&detail.Revision, &parent, &detail.Actor, &detail.Source,
		&summaryText, &summaryCipher, &content, &digest, &detail.CreatedAt, &contentCipher, &encryption)
	if errors.Is(err, pgx.ErrNoRows) {
		return RevisionDetail{}, errNotFound
	}
	if err != nil {
		return RevisionDetail{}, err
	}
	summaryPlain, err := s.decryptStoredField(revisionSummaryScope(taskID, revision), []byte(summaryText), summaryCipher, encryption)
	if err != nil {
		return RevisionDetail{}, errFilingDecryption
	}
	plain, err := s.decryptRevisionContent(taskID, revision, []byte(content), contentCipher, encryption)
	if err != nil {
		return RevisionDetail{}, err
	}
	detail.ChangeSummary = string(summaryPlain)
	detail.Content = plain
	detail.ParentRevision = nullableInt64(parent)
	detail.ContentDigest = digestHex(digest)
	return detail, nil
}

func (s *postgresStore) restore(ctx context.Context, unitID, ownerID string, cmd restoreCommand) (Receipt, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer tx.Rollback(ctx)
	if err := lockOperation(ctx, tx, unitID, ownerID, cmd.OperationID); err != nil {
		return Receipt{}, err
	}
	stored, found, err := lookupRequest(ctx, tx, unitID, ownerID, cmd.OperationID)
	if err != nil {
		return Receipt{}, err
	}
	if found {
		return replay(stored, actionRestore, cmd.RequestDigest)
	}
	var currentRevision int64
	var updatedAt time.Time
	var currentVersion, status string
	err = tx.QueryRow(ctx, `SELECT current_revision, updated_at, resource_version, status
		FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`,
		cmd.TaskID, unitID, ownerID).Scan(&currentRevision, &updatedAt, &currentVersion, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Receipt{}, errNotFound
	}
	if err != nil {
		return Receipt{}, err
	}
	if err := requireTaskWritable(status); err != nil {
		return Receipt{}, err
	}
	if currentRevision != cmd.ExpectedRevision {
		return Receipt{}, &revisionConflict{CurrentRevision: currentRevision, UpdatedAt: updatedAt}
	}
	if _, err := s.loadContentForUpdate(ctx, tx, cmd.TaskID, currentRevision); err != nil {
		return Receipt{}, err
	}
	var oldPlain string
	var oldCipher []byte
	var oldMode string
	var oldDigest []byte
	err = tx.QueryRow(ctx, `SELECT COALESCE(content::text,''), content_digest, content_ciphertext, encryption FROM filing_task_revisions WHERE task_id=$1 AND revision=$2`,
		cmd.TaskID, cmd.FromRevision).Scan(&oldPlain, &oldDigest, &oldCipher, &oldMode)
	if errors.Is(err, pgx.ErrNoRows) {
		return Receipt{}, errRevisionNotFound
	}
	if err != nil {
		return Receipt{}, err
	}
	oldContent, err := s.decryptRevisionContent(cmd.TaskID, cmd.FromRevision, []byte(oldPlain), oldCipher, oldMode)
	if err != nil {
		return Receipt{}, err
	}
	if err := checkRevisionQuota(ctx, tx, cmd.TaskID); err != nil {
		return Receipt{}, err
	}
	newRevision := currentRevision + 1
	summary := fmt.Sprintf("恢复自第 %d 版", cmd.FromRevision)
	err = s.insertRevision(ctx, tx, cmd.TaskID, newRevision, &currentRevision, ownerID, sourceRestore, summary, oldContent, oldDigest, unitID, ownerID)
	if err != nil {
		return Receipt{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE filing_tasks SET current_revision=$4, updated_at=clock_timestamp()
		WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3`,
		cmd.TaskID, unitID, ownerID, newRevision)
	if err != nil {
		return Receipt{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO filing_task_requests
		(unit_id, operator_id, operation_id, action, request_digest, task_id, result_revision)
		VALUES($1, $2, $3, $4, $5, $6, $7)`,
		unitID, ownerID, cmd.OperationID, actionRestore, cmd.RequestDigest[:], cmd.TaskID, newRevision)
	if err != nil {
		return Receipt{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO filing_task_audit
		(task_id, unit_id, owner_user_id, actor_user_id, action, operation_id, base_revision, result_revision, restore_from_revision, changed, source, resource_version)
		VALUES($1, $2, $3, $4, $5, $6, $7, $8, $9, true, $10, $11)`,
		cmd.TaskID, unitID, ownerID, ownerID, actionRestore, cmd.OperationID, currentRevision, newRevision, cmd.FromRevision, sourceRestore, currentVersion)
	if err != nil {
		return Receipt{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Receipt{}, err
	}
	return Receipt{TaskID: cmd.TaskID, Revision: newRevision}, nil
}
