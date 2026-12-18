package filingassistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const importColumns = `id::text, task_id::text, revision, object_index, material_kind, file_name, file_digest,
	extraction_status, extraction::text, proposal::text, counts::text, resource_version, guide_version,
	mapping_version, reviewer_revision, created_at`

func scanImport(scanner checkScanner) (importRecord, error) {
	var record importRecord
	var digest []byte
	var extraction, proposal, counts string
	if err := scanner.Scan(&record.ID, &record.TaskID, &record.Revision, &record.ObjectIndex, &record.MaterialKind,
		&record.FileName, &digest, &record.ExtractionStatus, &extraction, &proposal, &counts, &record.ResourceVersion,
		&record.GuideVersion, &record.MappingVersion, &record.ReviewerRevision, &record.CreatedAt); err != nil {
		return importRecord{}, err
	}
	record.FileDigest = digestHex(digest)
	record.Extraction = append(json.RawMessage(nil), extraction...)
	record.Proposal = append(json.RawMessage(nil), proposal...)
	record.Counts = append(json.RawMessage(nil), counts...)
	return record, nil
}

// createImport 在任务行锁下确认上传依据仍为当前修订，再保存原件字节和完整提取/映射结果。
func (s *postgresStore) createImport(ctx context.Context, unitID, ownerID string, cmd createImportCommand) (importRecord, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return importRecord{}, err
	}
	defer tx.Rollback(ctx)
	var current int64
	var updatedAt time.Time
	err = tx.QueryRow(ctx, `SELECT current_revision, updated_at FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`,
		cmd.TaskID, unitID, ownerID).Scan(&current, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return importRecord{}, errNotFound
	}
	if err != nil {
		return importRecord{}, err
	}
	if current != cmd.Revision {
		return importRecord{}, &revisionConflict{CurrentRevision: current, UpdatedAt: updatedAt}
	}
	if err := checkImportQuotaInTx(ctx, tx, unitID, ownerID, cmd.TaskID, int64(len(cmd.OriginalBytes))); err != nil {
		return importRecord{}, err
	}
	var createdAt time.Time
	var importID string
	err = tx.QueryRow(ctx, `INSERT INTO filing_task_imports
		(task_id, unit_id, owner_user_id, revision, object_index, material_kind, file_name, file_digest, original_bytes,
		 extraction_status, extraction, proposal, counts, resource_version, guide_version, mapping_version, reviewer_revision)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12::jsonb,$13::jsonb,$14,$15,$16,$17) RETURNING id::text, created_at`,
		cmd.TaskID, unitID, ownerID, cmd.Revision, cmd.ObjectIndex, cmd.MaterialKind, cmd.FileName, cmd.FileDigest[:], cmd.OriginalBytes,
		cmd.ExtractionStatus, string(cmd.Extraction), string(cmd.Proposal), string(cmd.Counts), cmd.ResourceVersion,
		cmd.GuideVersion, cmd.MappingVersion, cmd.ReviewerRevision).Scan(&importID, &createdAt)
	if err != nil {
		return importRecord{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return importRecord{}, err
	}
	return importRecord{ID: importID, TaskID: cmd.TaskID, Revision: cmd.Revision, ObjectIndex: cmd.ObjectIndex,
		MaterialKind: cmd.MaterialKind, FileName: cmd.FileName, FileDigest: digestHex(cmd.FileDigest[:]),
		ExtractionStatus: cmd.ExtractionStatus, Extraction: append(json.RawMessage(nil), cmd.Extraction...),
		Proposal: append(json.RawMessage(nil), cmd.Proposal...), Counts: append(json.RawMessage(nil), cmd.Counts...),
		ResourceVersion: cmd.ResourceVersion, GuideVersion: cmd.GuideVersion, MappingVersion: cmd.MappingVersion,
		ReviewerRevision: cmd.ReviewerRevision, CreatedAt: createdAt}, nil
}

func adoptionPointers(appliedRevision pgtype.Int8, appliedAt pgtype.Timestamptz, undoneRevision pgtype.Int8, undoneAt pgtype.Timestamptz) (string, *int64, *time.Time, *int64, *time.Time) {
	if !appliedRevision.Valid {
		return adoptionNeverApplied, nil, nil, nil, nil
	}
	revision := appliedRevision.Int64
	var applied *time.Time
	if appliedAt.Valid {
		value := appliedAt.Time.UTC()
		applied = &value
	}
	if !undoneAt.Valid {
		return adoptionApplied, &revision, applied, nil, nil
	}
	undone := undoneAt.Time.UTC()
	var undoneByRevision *int64
	if undoneRevision.Valid {
		value := undoneRevision.Int64
		undoneByRevision = &value
	}
	return adoptionUndone, &revision, applied, undoneByRevision, &undone
}

func (s *postgresStore) loadImportAdoption(ctx context.Context, record *importRecord, unitID, ownerID string) error {
	var appliedRevision, undoneRevision pgtype.Int8
	var appliedAt, undoneAt pgtype.Timestamptz
	err := s.pool.QueryRow(ctx, `SELECT result_revision, created_at, undone_by_revision, undone_at
		FROM filing_task_import_applications WHERE import_id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4
		ORDER BY created_at DESC, id DESC LIMIT 1`, record.ID, record.TaskID, unitID, ownerID).Scan(&appliedRevision, &appliedAt, &undoneRevision, &undoneAt)
	if errors.Is(err, pgx.ErrNoRows) {
		record.AdoptionStatus = adoptionNeverApplied
		return nil
	}
	if err != nil {
		return err
	}
	record.AdoptionStatus, record.AppliedRevision, record.AppliedAt, record.UndoneRevision, record.UndoneAt = adoptionPointers(appliedRevision, appliedAt, undoneRevision, undoneAt)
	return nil
}

func (s *postgresStore) getImport(ctx context.Context, unitID, ownerID, taskID, importID string) (importRecord, error) {
	record, err := scanImport(s.pool.QueryRow(ctx, `SELECT `+importColumns+` FROM filing_task_imports`+
		` WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`, importID, taskID, unitID, ownerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return importRecord{}, errNotFound
	}
	if err != nil {
		return importRecord{}, err
	}
	if err := s.loadImportAdoption(ctx, &record, unitID, ownerID); err != nil {
		return importRecord{}, err
	}
	return record, nil
}

// listImports 只返回当前任务且同账号同单位的导入安全摘要，并按 (created_at,id) 降序做不透明游标分页。
func (s *postgresStore) listImports(ctx context.Context, unitID, ownerID, taskID string, limit int, after *listPosition) ([]importSummary, *listPosition, error) {
	var taskExists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3)`,
		taskID, unitID, ownerID).Scan(&taskExists); err != nil {
		return nil, nil, err
	}
	if !taskExists {
		return nil, nil, errNotFound
	}
	query := `SELECT i.id::text, i.task_id::text, i.revision, i.object_index, i.material_kind, i.file_name, i.file_digest,
		i.extraction_status, i.reviewer_revision, i.resource_version, i.guide_version, i.mapping_version, i.counts::text, i.created_at,
		a.result_revision, a.created_at, a.undone_by_revision, a.undone_at
		FROM filing_task_imports i
		LEFT JOIN LATERAL (
			SELECT ap.result_revision, ap.created_at, ap.undone_by_revision, ap.undone_at
			FROM filing_task_import_applications ap
			WHERE ap.import_id=i.id AND ap.task_id=i.task_id AND ap.unit_id=i.unit_id AND ap.owner_user_id=i.owner_user_id
			ORDER BY ap.created_at DESC, ap.id DESC LIMIT 1
		) a ON true
		WHERE i.task_id=$1 AND i.unit_id=$2 AND i.owner_user_id=$3`
	args := []any{taskID, unitID, ownerID}
	if after != nil {
		query += ` AND (i.created_at, i.id) < ($4::timestamptz, $5::uuid)`
		args = append(args, after.UpdatedAt, after.ID)
	}
	query += ` ORDER BY i.created_at DESC, i.id DESC LIMIT $` + fmt.Sprint(len(args)+1)
	args = append(args, limit+1)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := make([]importSummary, 0, limit)
	for rows.Next() {
		var item importSummary
		var digest []byte
		var counts string
		var appliedRevision, undoneRevision pgtype.Int8
		var appliedAt, undoneAt pgtype.Timestamptz
		if err := rows.Scan(&item.ImportID, &item.TaskID, &item.Revision, &item.ObjectIndex, &item.MaterialKind, &item.FileName, &digest,
			&item.ExtractionStatus, &item.ReviewerRevision, &item.ResourceVersion, &item.GuideVersion, &item.MappingVersion, &counts, &item.CreatedAt,
			&appliedRevision, &appliedAt, &undoneRevision, &undoneAt); err != nil {
			return nil, nil, err
		}
		item.FileDigest = digestHex(digest)
		item.Counts = append(json.RawMessage(nil), counts...)
		item.AdoptionStatus, item.AppliedRevision, item.AppliedAt, item.UndoneRevision, item.UndoneAt = adoptionPointers(appliedRevision, appliedAt, undoneRevision, undoneAt)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var next *listPosition
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		next = &listPosition{UpdatedAt: last.CreatedAt, ID: last.ImportID}
	}
	return items, next, nil
}

func (s *postgresStore) getImportOriginal(ctx context.Context, unitID, ownerID, taskID, importID string) (importOriginal, error) {
	var original importOriginal
	var digest []byte
	err := s.pool.QueryRow(ctx, `SELECT file_name, file_digest, original_bytes FROM filing_task_imports`+
		` WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`, importID, taskID, unitID, ownerID).Scan(&original.FileName, &digest, &original.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return importOriginal{}, errNotFound
	}
	if err != nil {
		return importOriginal{}, err
	}
	original.Data = append([]byte(nil), original.Data...)
	original.FileDigest = digestHex(digest)
	return original, nil
}

func lockGenerationTask(ctx context.Context, tx pgx.Tx, unitID, ownerID, taskID string, expected int64) (int64, string, error) {
	var current int64
	var updatedAt time.Time
	var resourceVersion string
	err := tx.QueryRow(ctx, `SELECT current_revision, updated_at, resource_version FROM filing_tasks`+
		` WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, taskID, unitID, ownerID).Scan(&current, &updatedAt, &resourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", errNotFound
	}
	if err != nil {
		return 0, "", err
	}
	if current != expected {
		return 0, "", &revisionConflict{CurrentRevision: current, UpdatedAt: updatedAt}
	}
	return current, resourceVersion, nil
}

func loadContentForUpdate(ctx context.Context, tx pgx.Tx, taskID string, revision int64) (Content, error) {
	var contentText string
	if err := tx.QueryRow(ctx, `SELECT content::text FROM filing_task_revisions WHERE task_id=$1 AND revision=$2`, taskID, revision).Scan(&contentText); err != nil {
		return Content{}, err
	}
	return decodeStoredContent([]byte(contentText))
}

// normalizeUpdatedContent 复用持久化时的同一结构与大小约束，返回可入库规范字节及摘要。
func normalizeUpdatedContent(content Content) ([]byte, [32]byte, error) {
	var empty [32]byte
	raw, err := json.Marshal(content)
	if err != nil {
		return nil, empty, errInvalidInput
	}
	parsed, err := parseJSONObject(raw)
	if err != nil {
		return nil, empty, errInvalidInput
	}
	_, canonical, digest, err := normalizeContent(parsed)
	if err != nil {
		return nil, empty, errInvalidInput
	}
	return canonical, digest, nil
}

func (s *postgresStore) applyImport(ctx context.Context, unitID, ownerID string, cmd importApplyCommand) (Receipt, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer tx.Rollback(ctx)
	if err := lockOperation(ctx, tx, unitID, ownerID, cmd.OperationID); err != nil {
		return Receipt{}, err
	}
	if stored, found, err := lookupRequest(ctx, tx, unitID, ownerID, cmd.OperationID); err != nil {
		return Receipt{}, err
	} else if found {
		return replay(stored, actionExtractionApply, cmd.RequestDigest)
	}
	current, resourceVersion, err := lockGenerationTask(ctx, tx, unitID, ownerID, cmd.TaskID, cmd.ExpectedRevision)
	if err != nil {
		return Receipt{}, err
	}
	imported, err := scanImport(tx.QueryRow(ctx, `SELECT `+importColumns+` FROM filing_task_imports`+
		` WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`, cmd.ImportID, cmd.TaskID, unitID, ownerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Receipt{}, errNotFound
	}
	if err != nil {
		return Receipt{}, err
	}
	if imported.Revision != current {
		return Receipt{}, errImportStale
	}
	proposal, err := parseProposalResponse(imported.Proposal, imported.ResourceVersion, imported.ExtractionStatus)
	if err != nil {
		return Receipt{}, err
	}
	content, err := loadContentForUpdate(ctx, tx, cmd.TaskID, current)
	if err != nil {
		return Receipt{}, err
	}
	changes, proposalIDs, err := planImportApply(&content, imported, proposal, cmd.Selections)
	if err != nil {
		return Receipt{}, err
	}
	updated, err := applyChangesToContent(content, changes, false)
	if err != nil {
		return Receipt{}, err
	}
	canonical, digest, err := normalizeUpdatedContent(updated)
	if err != nil {
		return Receipt{}, err
	}
	if err := checkRevisionQuota(ctx, tx, cmd.TaskID); err != nil {
		return Receipt{}, err
	}
	newRevision := current + 1
	summary := fmt.Sprintf("采纳提取候选（%d 项）", len(proposalIDs))
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_revisions
		(task_id, revision, parent_revision, actor, source, change_summary, content, content_digest, unit_id, owner_user_id)
		VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10)`,
		cmd.TaskID, newRevision, current, ownerID, actionExtractionApply, summary, string(canonical), digest[:], unitID, ownerID); err != nil {
		return Receipt{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE filing_tasks SET current_revision=$4, updated_at=clock_timestamp() WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3`,
		cmd.TaskID, unitID, ownerID, newRevision); err != nil {
		return Receipt{}, err
	}
	proposalJSON, _ := json.Marshal(proposalIDs)
	changesJSON, _ := json.Marshal(changes)
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_import_applications
		(import_id, task_id, unit_id, owner_user_id, actor_user_id, operation_id, proposal_ids, changes, before_revision, result_revision)
		VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8::jsonb,$9,$10)`,
		cmd.ImportID, cmd.TaskID, unitID, ownerID, ownerID, cmd.OperationID, string(proposalJSON), string(changesJSON), current, newRevision); err != nil {
		return Receipt{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_requests
		(unit_id, operator_id, operation_id, action, request_digest, task_id, result_revision) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		unitID, ownerID, cmd.OperationID, actionExtractionApply, cmd.RequestDigest[:], cmd.TaskID, newRevision); err != nil {
		return Receipt{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_audit
		(task_id, unit_id, owner_user_id, actor_user_id, action, operation_id, base_revision, result_revision, restore_from_revision, changed, source, resource_version)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULL,true,$9,$10)`,
		cmd.TaskID, unitID, ownerID, ownerID, actionExtractionApply, cmd.OperationID, current, newRevision, actionExtractionApply, resourceVersion); err != nil {
		return Receipt{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Receipt{}, err
	}
	return Receipt{TaskID: cmd.TaskID, Revision: newRevision}, nil
}

func (s *postgresStore) undoImport(ctx context.Context, unitID, ownerID string, cmd importUndoCommand) (Receipt, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer tx.Rollback(ctx)
	if err := lockOperation(ctx, tx, unitID, ownerID, cmd.OperationID); err != nil {
		return Receipt{}, err
	}
	if stored, found, err := lookupRequest(ctx, tx, unitID, ownerID, cmd.OperationID); err != nil {
		return Receipt{}, err
	} else if found {
		return replay(stored, actionExtractionUndo, cmd.RequestDigest)
	}
	current, resourceVersion, err := lockGenerationTask(ctx, tx, unitID, ownerID, cmd.TaskID, cmd.ExpectedRevision)
	if err != nil {
		return Receipt{}, err
	}
	var importExists int
	err = tx.QueryRow(ctx, `SELECT 1 FROM filing_task_imports WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`,
		cmd.ImportID, cmd.TaskID, unitID, ownerID).Scan(&importExists)
	if errors.Is(err, pgx.ErrNoRows) {
		return Receipt{}, errNotFound
	}
	if err != nil {
		return Receipt{}, err
	}
	var applicationID string
	var proposalText, changesText string
	var beforeRevision, resultRevision int64
	err = tx.QueryRow(ctx, `SELECT id::text, proposal_ids::text, changes::text, before_revision, result_revision
		FROM filing_task_import_applications WHERE import_id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4
		AND undone_at IS NULL ORDER BY created_at DESC, id DESC LIMIT 1 FOR UPDATE`,
		cmd.ImportID, cmd.TaskID, unitID, ownerID).Scan(&applicationID, &proposalText, &changesText, &beforeRevision, &resultRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Receipt{}, errNothingToUndo
	}
	if err != nil {
		return Receipt{}, err
	}
	var proposalIDs []string
	var changes []fieldChange
	if err := json.Unmarshal([]byte(proposalText), &proposalIDs); err != nil || len(proposalIDs) == 0 {
		return Receipt{}, errors.New("invalid import application proposals")
	}
	if err := json.Unmarshal([]byte(changesText), &changes); err != nil || len(changes) == 0 {
		return Receipt{}, errors.New("invalid import application changes")
	}
	content, err := loadContentForUpdate(ctx, tx, cmd.TaskID, current)
	if err != nil {
		return Receipt{}, err
	}
	if conflicts := undoConflictLocators(content, changes); len(conflicts) > 0 {
		return Receipt{}, &undoConflict{Fields: conflicts}
	}
	updated, err := applyChangesToContent(content, changes, true)
	if err != nil {
		return Receipt{}, err
	}
	canonical, digest, err := normalizeUpdatedContent(updated)
	if err != nil {
		return Receipt{}, err
	}
	if err := checkRevisionQuota(ctx, tx, cmd.TaskID); err != nil {
		return Receipt{}, err
	}
	newRevision := current + 1
	summary := fmt.Sprintf("撤销提取候选采纳（%d 项）", len(proposalIDs))
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_revisions
		(task_id, revision, parent_revision, actor, source, change_summary, content, content_digest, unit_id, owner_user_id)
		VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10)`,
		cmd.TaskID, newRevision, current, ownerID, actionExtractionUndo, summary, string(canonical), digest[:], unitID, ownerID); err != nil {
		return Receipt{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE filing_tasks SET current_revision=$4, updated_at=clock_timestamp() WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3`,
		cmd.TaskID, unitID, ownerID, newRevision); err != nil {
		return Receipt{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE filing_task_import_applications SET undone_at=clock_timestamp(), undone_by_revision=$2, undone_by_actor=$3, undone_operation_id=$4 WHERE id=$1 AND undone_at IS NULL`,
		applicationID, newRevision, ownerID, cmd.OperationID); err != nil {
		return Receipt{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_requests
		(unit_id, operator_id, operation_id, action, request_digest, task_id, result_revision) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		unitID, ownerID, cmd.OperationID, actionExtractionUndo, cmd.RequestDigest[:], cmd.TaskID, newRevision); err != nil {
		return Receipt{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_audit
		(task_id, unit_id, owner_user_id, actor_user_id, action, operation_id, base_revision, result_revision, restore_from_revision, changed, source, resource_version)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULL,true,$9,$10)`,
		cmd.TaskID, unitID, ownerID, ownerID, actionExtractionUndo, cmd.OperationID, current, newRevision, actionExtractionUndo, resourceVersion); err != nil {
		return Receipt{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Receipt{}, err
	}
	return Receipt{TaskID: cmd.TaskID, Revision: newRevision}, nil
}
