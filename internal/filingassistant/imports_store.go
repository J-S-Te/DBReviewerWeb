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

const importColumns = `id::text, task_id::text, revision, object_index, material_kind, COALESCE(file_name,''), file_name_ciphertext, file_digest,
	extraction_status, COALESCE(extraction::text,''), COALESCE(proposal::text,''), COALESCE(counts::text,''), resource_version, guide_version,
	mapping_version, reviewer_revision, created_at, encryption, extraction_ciphertext, proposal_ciphertext, counts_ciphertext, history_source::jsonb`

// scanImport 用途 读取来源快照、解密文件名和取证映射结果。
// 参数 scanner 为一条导入档案查询结果。
// 返回值 归档记录或扫描、解密错误。
func (s *postgresStore) scanImport(scanner checkScanner) (importRecord, error) {
	var record importRecord
	var digest []byte
	var extraction, proposal, counts, encryption, fileNameText string
	var extractionCipher, proposalCipher, countsCipher, fileNameCipher []byte
	if err := scanner.Scan(&record.ID, &record.TaskID, &record.Revision, &record.ObjectIndex, &record.MaterialKind,
		&fileNameText, &fileNameCipher, &digest, &record.ExtractionStatus, &extraction, &proposal, &counts, &record.ResourceVersion,
		&record.GuideVersion, &record.MappingVersion, &record.ReviewerRevision, &record.CreatedAt, &encryption, &extractionCipher, &proposalCipher, &countsCipher, &record.HistorySource); err != nil {
		return importRecord{}, err
	}
	fileNamePlain, err := s.decryptStoredField(importFieldScope(record.TaskID, record.Revision, record.ID, "file_name"), []byte(fileNameText), fileNameCipher, encryption)
	if err != nil {
		return importRecord{}, errFilingDecryption
	}
	record.FileName = string(fileNamePlain)
	record.FileDigest = digestHex(digest)
	extractionPlain, err := s.decryptStoredField(importFieldScope(record.TaskID, record.Revision, record.ID, "extraction"), []byte(extraction), extractionCipher, encryption)
	if err != nil {
		return importRecord{}, errFilingDecryption
	}
	proposalPlain, err := s.decryptStoredField(importFieldScope(record.TaskID, record.Revision, record.ID, "proposal"), []byte(proposal), proposalCipher, encryption)
	if err != nil {
		return importRecord{}, errFilingDecryption
	}
	countsPlain, err := s.decryptStoredField(importFieldScope(record.TaskID, record.Revision, record.ID, "counts"), []byte(counts), countsCipher, encryption)
	if err != nil {
		return importRecord{}, errFilingDecryption
	}
	record.Extraction = append(json.RawMessage(nil), extractionPlain...)
	record.Proposal = append(json.RawMessage(nil), proposalPlain...)
	record.Counts = append(json.RawMessage(nil), countsPlain...)
	return record, nil
}

// createImport 在任务行锁下确认上传依据仍为当前修订，再保存原件字节和完整提取/映射结果。
func (s *postgresStore) createImport(ctx context.Context, unitID, ownerID string, cmd createImportCommand) (importRecord, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return importRecord{}, err
	}
	defer tx.Rollback(ctx)
	record, err := s.createImportInTx(ctx, tx, unitID, ownerID, cmd, true, "")
	if err != nil {
		return importRecord{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return importRecord{}, err
	}
	return record, nil
}

// createImportInTx 用途 在任务锁下保存原件、取证结果和可选的历史来源。
// 参数 ctx、tx 为操作上下文和事务，unitID、ownerID 为归属，cmd 为导入数据，
// requireCurrent 限定当前修订，excludeJobID 排除本作业已预留的配额。
// 返回值 已写入的导入档案或归属、配额、加密与存储错误。
func (s *postgresStore) createImportInTx(ctx context.Context, tx pgx.Tx, unitID, ownerID string, cmd createImportCommand, requireCurrent bool, excludeJobID string) (importRecord, error) {
	var current int64
	var updatedAt time.Time
	var status string
	var err error
	err = tx.QueryRow(ctx, `SELECT current_revision, updated_at, status FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`,
		cmd.TaskID, unitID, ownerID).Scan(&current, &updatedAt, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return importRecord{}, errNotFound
	}
	if err != nil {
		return importRecord{}, err
	}
	if err := requireTaskWritable(status); err != nil {
		return importRecord{}, err
	}
	if requireCurrent && current != cmd.Revision {
		return importRecord{}, &revisionConflict{CurrentRevision: current, UpdatedAt: updatedAt}
	}
	if err := checkImportQuotaInTxExcluding(ctx, tx, unitID, ownerID, cmd.TaskID, int64(len(cmd.OriginalBytes)), excludeJobID); err != nil {
		return importRecord{}, err
	}
	var createdAt time.Time
	var importID string
	if s.protector == nil {
		err = tx.QueryRow(ctx, `INSERT INTO filing_task_imports
			(task_id, unit_id, owner_user_id, revision, object_index, material_kind, file_name, file_digest, original_bytes,
			 extraction_status, extraction, proposal, counts, resource_version, guide_version, mapping_version, reviewer_revision, encryption, history_source)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12::jsonb,$13::jsonb,$14,$15,$16,$17,$18,$19::jsonb) RETURNING id::text, created_at`,
			cmd.TaskID, unitID, ownerID, cmd.Revision, cmd.ObjectIndex, cmd.MaterialKind, cmd.FileName, cmd.FileDigest[:], cmd.OriginalBytes,
			cmd.ExtractionStatus, string(cmd.Extraction), string(cmd.Proposal), string(cmd.Counts), cmd.ResourceVersion,
			cmd.GuideVersion, cmd.MappingVersion, cmd.ReviewerRevision, encryptionModePlaintext, cmd.HistorySource).Scan(&importID, &createdAt)
		if err != nil {
			return importRecord{}, err
		}
	} else {
		importID, err = newUUID()
		if err != nil {
			return importRecord{}, errFilingEncryption
		}
		fileNameCipher, encErr := s.encryptField(importFieldScope(cmd.TaskID, cmd.Revision, importID, "file_name"), []byte(cmd.FileName))
		if encErr != nil {
			return importRecord{}, errFilingEncryption
		}
		originalCipher, encErr := s.encryptField(importFieldScope(cmd.TaskID, cmd.Revision, importID, "original_bytes"), cmd.OriginalBytes)
		if encErr != nil {
			return importRecord{}, errFilingEncryption
		}
		extractionCipher, encErr := s.encryptJSONField(importFieldScope(cmd.TaskID, cmd.Revision, importID, "extraction"), cmd.Extraction)
		if encErr != nil {
			return importRecord{}, errFilingEncryption
		}
		proposalCipher, encErr := s.encryptJSONField(importFieldScope(cmd.TaskID, cmd.Revision, importID, "proposal"), cmd.Proposal)
		if encErr != nil {
			return importRecord{}, errFilingEncryption
		}
		countsCipher, encErr := s.encryptJSONField(importFieldScope(cmd.TaskID, cmd.Revision, importID, "counts"), cmd.Counts)
		if encErr != nil {
			return importRecord{}, errFilingEncryption
		}
		err = tx.QueryRow(ctx, `INSERT INTO filing_task_imports
			(id, task_id, unit_id, owner_user_id, revision, object_index, material_kind, file_name, file_name_ciphertext, file_digest, original_bytes,
			 extraction_status, extraction, proposal, counts, resource_version, guide_version, mapping_version, reviewer_revision, original_plaintext_size, encryption,
			 original_bytes_ciphertext, extraction_ciphertext, proposal_ciphertext, counts_ciphertext, history_source)
			VALUES($1,$2,$3,$4,$5,$6,$7,NULL,$8,$9,NULL,$10,NULL,NULL,NULL,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21::jsonb) RETURNING created_at`,
			importID, cmd.TaskID, unitID, ownerID, cmd.Revision, cmd.ObjectIndex, cmd.MaterialKind, fileNameCipher, cmd.FileDigest[:],
			cmd.ExtractionStatus, cmd.ResourceVersion, cmd.GuideVersion, cmd.MappingVersion, cmd.ReviewerRevision, len(cmd.OriginalBytes), encryptionModeEncrypted,
			originalCipher, extractionCipher, proposalCipher, countsCipher, cmd.HistorySource).Scan(&createdAt)
		if err != nil {
			return importRecord{}, err
		}
	}
	return importRecord{HistorySource: cmd.HistorySource, ID: importID, TaskID: cmd.TaskID, Revision: cmd.Revision, ObjectIndex: cmd.ObjectIndex,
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

// getImport 用途 按当前归属和来源权限读取导入候选与采纳状态。
// 参数 ctx 为当前请求，unitID、ownerID 为单位账号，taskID、importID 定位任务导入。
// 返回值 可读导入详情或来源失效、越权及读取错误。
func (s *postgresStore) getImport(ctx context.Context, unitID, ownerID, taskID, importID string) (importRecord, error) {
	record, err := s.scanImport(s.pool.QueryRow(ctx, `SELECT `+importColumns+` FROM filing_task_imports`+
		` WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`, importID, taskID, unitID, ownerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return importRecord{}, errNotFound
	}
	if err != nil {
		return importRecord{}, err
	}
	if err := record.HistorySource.verify(ctx, s.pool, unitID, ownerID, record.MaterialKind,
		record.FileName, record.FileDigest); err != nil {
		return importRecord{}, err
	}
	if err := s.loadImportAdoption(ctx, &record, unitID, ownerID); err != nil {
		return importRecord{}, err
	}
	return record, nil
}

// listImports 用途 按创建时间和标识倒序读取本人任务的导入摘要及来源。
// 参数 ctx 为请求，unitID、ownerID、taskID 界定归属，limit、after 为分页，filter 为筛选条件。
// 返回值 不含原件与候选内容的摘要、下一页位置及读取错误。
func (s *postgresStore) listImports(ctx context.Context, unitID, ownerID, taskID string, limit int, after *listPosition, filter importListFilter) ([]importSummary, *listPosition, error) {
	var taskExists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3)`,
		taskID, unitID, ownerID).Scan(&taskExists); err != nil {
		return nil, nil, err
	}
	if !taskExists {
		return nil, nil, errNotFound
	}
	query := `SELECT i.id::text, i.task_id::text, i.revision, i.object_index, i.material_kind, COALESCE(i.file_name,''), i.file_name_ciphertext, i.file_digest,
		i.extraction_status, i.reviewer_revision, i.resource_version, i.guide_version, i.mapping_version, COALESCE(i.counts::text,''), i.created_at, i.encryption, i.counts_ciphertext,
		a.result_revision, a.created_at, a.undone_by_revision, a.undone_at, i.history_source::jsonb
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
	// 全部筛选是AND并位于keyset条件之后；adoptionStatus读取与响应状态相同的LATERAL最新application，不按历史批次猜测。
	addFilter := func(condition string, value any) {
		args = append(args, value)
		query += fmt.Sprintf(" AND "+condition, len(args))
	}
	if filter.MaterialKind != "" {
		addFilter("i.material_kind=$%d", filter.MaterialKind)
	}
	if filter.ExtractionStatus != "" {
		addFilter("i.extraction_status=$%d", filter.ExtractionStatus)
	}
	if filter.ObjectIndex != nil {
		addFilter("i.object_index=$%d", *filter.ObjectIndex)
	}
	switch filter.AdoptionStatus {
	case adoptionNeverApplied:
		query += " AND a.result_revision IS NULL"
	case adoptionApplied:
		query += " AND a.result_revision IS NOT NULL AND a.undone_at IS NULL"
	case adoptionUndone:
		query += " AND a.result_revision IS NOT NULL AND a.undone_at IS NOT NULL"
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
		var counts, encryption, fileNameText string
		var countsCipher, fileNameCipher []byte
		var appliedRevision, undoneRevision pgtype.Int8
		var appliedAt, undoneAt pgtype.Timestamptz
		if err := rows.Scan(&item.ImportID, &item.TaskID, &item.Revision, &item.ObjectIndex, &item.MaterialKind, &fileNameText, &fileNameCipher, &digest,
			&item.ExtractionStatus, &item.ReviewerRevision, &item.ResourceVersion, &item.GuideVersion, &item.MappingVersion, &counts, &item.CreatedAt, &encryption, &countsCipher,
			&appliedRevision, &appliedAt, &undoneRevision, &undoneAt, &item.HistorySource); err != nil {
			return nil, nil, err
		}
		item.FileDigest = digestHex(digest)
		fileNamePlain, decryptErr := s.decryptStoredField(importFieldScope(item.TaskID, item.Revision, item.ImportID, "file_name"), []byte(fileNameText), fileNameCipher, encryption)
		if decryptErr != nil {
			return nil, nil, errFilingDecryption
		}
		item.FileName = string(fileNamePlain)
		countsPlain, decryptErr := s.decryptStoredField(importFieldScope(item.TaskID, item.Revision, item.ImportID, "counts"), []byte(counts), countsCipher, encryption)
		if decryptErr != nil {
			return nil, nil, errFilingDecryption
		}
		item.Counts = append(json.RawMessage(nil), countsPlain...)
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

// getImportOriginal 用途 在释放已归档原件前重新核对来源查看权限。
// 参数 ctx 为请求，unitID、ownerID 为当前单位账号，taskID、importID 定位任务导入。
// 返回值 原件字节和摘要，或归属、来源、解密及存储错误。
func (s *postgresStore) getImportOriginal(ctx context.Context, unitID, ownerID, taskID, importID string) (importOriginal, error) {
	var original importOriginal
	var source *historySource
	var kind string
	var digest []byte
	var revision int64
	var plainBytes, cipherBytes, fileNameCipher []byte
	var encryption, fileNameText string
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(file_name,''), file_name_ciphertext, file_digest, revision, original_bytes, original_bytes_ciphertext, encryption, material_kind, history_source::jsonb FROM filing_task_imports`+
		` WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`, importID, taskID, unitID, ownerID).Scan(&fileNameText, &fileNameCipher, &digest, &revision, &plainBytes, &cipherBytes, &encryption, &kind, &source)
	if errors.Is(err, pgx.ErrNoRows) {
		return importOriginal{}, errNotFound
	}
	if err != nil {
		return importOriginal{}, err
	}
	fileNamePlain, err := s.decryptStoredField(importFieldScope(taskID, revision, importID, "file_name"), []byte(fileNameText), fileNameCipher, encryption)
	if err != nil {
		return importOriginal{}, errFilingDecryption
	}
	original.FileName = string(fileNamePlain)
	if err := source.verify(ctx, s.pool, unitID, ownerID, kind, original.FileName,
		digestHex(digest)); err != nil {
		return importOriginal{}, err
	}
	original.Data, err = s.decryptStoredField(importFieldScope(taskID, revision, importID, "original_bytes"), plainBytes, cipherBytes, encryption)
	if err != nil {
		return importOriginal{}, errFilingDecryption
	}
	original.FileDigest = digestHex(digest)
	return original, nil
}

func lockGenerationTask(ctx context.Context, tx pgx.Tx, unitID, ownerID, taskID string, expected int64) (int64, string, error) {
	var current int64
	var updatedAt time.Time
	var resourceVersion, status string
	err := tx.QueryRow(ctx, `SELECT current_revision, updated_at, resource_version, status FROM filing_tasks`+
		` WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, taskID, unitID, ownerID).Scan(&current, &updatedAt, &resourceVersion, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", errNotFound
	}
	if err != nil {
		return 0, "", err
	}
	if err := requireTaskWritable(status); err != nil {
		return 0, "", err
	}
	if current != expected {
		return 0, "", &revisionConflict{CurrentRevision: current, UpdatedAt: updatedAt}
	}
	return current, resourceVersion, nil
}

func (s *postgresStore) loadContentForUpdate(ctx context.Context, tx pgx.Tx, taskID string, revision int64) (Content, error) {
	var contentText string
	var contentCipher []byte
	var encryption string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(content::text,''), content_ciphertext, encryption FROM filing_task_revisions WHERE task_id=$1 AND revision=$2`, taskID, revision).Scan(&contentText, &contentCipher, &encryption); err != nil {
		return Content{}, err
	}
	plain, err := s.decryptRevisionContent(taskID, revision, []byte(contentText), contentCipher, encryption)
	if err != nil {
		return Content{}, err
	}
	return decodeStoredContent(plain)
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

// applyImport 用途 幂等重放既有操作，或在同一事务核查来源并写入明确选择的候选。
// 参数 ctx 为当前请求，unitID、ownerID 为单位和账号，cmd 携带修订、选择和操作标识。
// 返回值 采纳回执或来源、并发、候选及存储错误。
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
	imported, err := s.scanImport(tx.QueryRow(ctx, `SELECT `+importColumns+` FROM filing_task_imports`+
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
	if err := imported.HistorySource.verify(ctx, tx, unitID, ownerID, imported.MaterialKind,
		imported.FileName, imported.FileDigest); err != nil {
		return Receipt{}, err
	}
	proposal, err := parseProposalResponse(imported.Proposal, imported.ResourceVersion, imported.ExtractionStatus)
	if err != nil {
		return Receipt{}, err
	}
	content, err := s.loadContentForUpdate(ctx, tx, cmd.TaskID, current)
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
	if err := s.insertRevision(ctx, tx, cmd.TaskID, newRevision, &current, ownerID, actionExtractionApply, summary, canonical, digest[:], unitID, ownerID); err != nil {
		return Receipt{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE filing_tasks SET current_revision=$4, updated_at=clock_timestamp() WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3`,
		cmd.TaskID, unitID, ownerID, newRevision); err != nil {
		return Receipt{}, err
	}
	proposalJSON, _ := json.Marshal(proposalIDs)
	changesJSON, _ := json.Marshal(changes)
	applicationID, err := newUUID()
	if err != nil {
		return Receipt{}, err
	}
	var changesValue any = string(changesJSON)
	var changesCipher []byte
	applicationEncryption := encryptionModePlaintext
	if s.protector != nil {
		changesCipher, err = s.encryptField(importApplicationChangesScope(cmd.TaskID, cmd.ImportID, applicationID), changesJSON)
		if err != nil {
			return Receipt{}, errFilingEncryption
		}
		changesValue = nil
		applicationEncryption = encryptionModeEncrypted
	}
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_import_applications
		(id, import_id, task_id, unit_id, owner_user_id, actor_user_id, operation_id, proposal_ids, changes, changes_ciphertext, encryption, before_revision, result_revision)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9::jsonb,$10,$11,$12,$13)`,
		applicationID, cmd.ImportID, cmd.TaskID, unitID, ownerID, ownerID, cmd.OperationID, string(proposalJSON), changesValue, changesCipher, applicationEncryption, current, newRevision); err != nil {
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
	var proposalText, changesText, applicationEncryption string
	var changesCipher []byte
	var beforeRevision, resultRevision int64
	err = tx.QueryRow(ctx, `SELECT id::text, proposal_ids::text, COALESCE(changes::text,''), changes_ciphertext, encryption, before_revision, result_revision
		FROM filing_task_import_applications WHERE import_id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4
		AND undone_at IS NULL ORDER BY created_at DESC, id DESC LIMIT 1 FOR UPDATE`,
		cmd.ImportID, cmd.TaskID, unitID, ownerID).Scan(&applicationID, &proposalText, &changesText, &changesCipher, &applicationEncryption, &beforeRevision, &resultRevision)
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
	changesPlain, err := s.decryptStoredField(importApplicationChangesScope(cmd.TaskID, cmd.ImportID, applicationID), []byte(changesText), changesCipher, applicationEncryption)
	if err != nil {
		return Receipt{}, errFilingDecryption
	}
	if err := json.Unmarshal(changesPlain, &changes); err != nil || len(changes) == 0 {
		return Receipt{}, errors.New("invalid import application changes")
	}
	content, err := s.loadContentForUpdate(ctx, tx, cmd.TaskID, current)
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
	if err := s.insertRevision(ctx, tx, cmd.TaskID, newRevision, &current, ownerID, actionExtractionUndo, summary, canonical, digest[:], unitID, ownerID); err != nil {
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
