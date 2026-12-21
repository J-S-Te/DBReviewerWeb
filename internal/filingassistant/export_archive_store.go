package filingassistant

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
)

type storedExportArchive struct {
	CheckID       string
	TaskID        string
	Revision      int64
	ObjectIndex   int
	ResultDigest  string
	ArchiveSize   int64
	ArchiveDigest string
	Archive       []byte
	CreatedAt     time.Time
}

// createExportCheck 在同一任务行锁事务内同时持久化导出检查元数据与归档ZIP；任何配额/加密/插入失败都不留下半成品。
// 归档原始字节只来自助手已校验临时文件，ResultDigest必须等于实际ZIP的SHA-256；原始大小用于Content-Length与容量统计。
func (s *postgresStore) createExportCheck(ctx context.Context, unitID, ownerID string, record storedCheck, archive io.Reader) (storedCheck, error) {
	if record.Kind != checkKindExport || archive == nil {
		return storedCheck{}, errors.New("invalid export archive input")
	}
	payload, err := io.ReadAll(io.LimitReader(archive, maxAssistantArchiveBytes+1))
	if err != nil || len(payload) == 0 || len(payload) > maxAssistantArchiveBytes {
		return storedCheck{}, errors.New("invalid export archive bytes")
	}
	inputDigest, err := decodeDigest(record.InputDigest)
	if err != nil {
		return storedCheck{}, err
	}
	resultDigest, err := decodeDigest(record.ResultDigest)
	if err != nil {
		return storedCheck{}, err
	}
	actualDigest := sha256.Sum256(payload)
	if !bytes.Equal(actualDigest[:], resultDigest) {
		return storedCheck{}, errors.New("export archive digest mismatch")
	}
	skipped := record.SkipItems
	if skipped == nil {
		skipped = []skipItem{}
	}
	encodedSkipped, err := json.Marshal(skipped)
	if err != nil {
		return storedCheck{}, err
	}
	archiveSize := int64(len(payload))
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return storedCheck{}, err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, record.TaskID, unitID, ownerID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedCheck{}, errNotFound
	}
	if err != nil {
		return storedCheck{}, err
	}
	if err := requireTaskWritable(status); err != nil {
		return storedCheck{}, err
	}
	var used int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(archive_size),0)::bigint FROM filing_task_export_archives WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3`, record.TaskID, unitID, ownerID).Scan(&used); err != nil {
		return storedCheck{}, err
	}
	if archiveSize > maxExportArchiveBytesPerTask || used > maxExportArchiveBytesPerTask-archiveSize {
		return storedCheck{}, quotaError(quotaDimensionExportArchiveBytes, maxExportArchiveBytesPerTask)
	}
	checkID, err := newUUID()
	if err != nil {
		return storedCheck{}, errFilingEncryption
	}
	var plainBytes, cipherBytes []byte
	archiveEncryption := encryptionModePlaintext
	if s.protector == nil {
		plainBytes = payload
	} else {
		cipherBytes, err = encryptProtectedBytesBounded(s.protector, exportArchiveScope(record.TaskID, checkID), payload, exportArchiveMaxPlaintext, exportArchiveMaxCiphertext)
		if err != nil {
			return storedCheck{}, errFilingEncryption
		}
		archiveEncryption = encryptionModeEncrypted
	}
	var createdAt time.Time
	err = tx.QueryRow(ctx, `INSERT INTO filing_task_checks
		(id, task_id, unit_id, owner_user_id, revision, object_index, kind, resource_version, input_digest, result_digest, report, skip_items)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULL,$11::jsonb) RETURNING created_at`,
		checkID, record.TaskID, unitID, ownerID, record.Revision, record.ObjectIndex, record.Kind, record.ResourceVersion, inputDigest, resultDigest, string(encodedSkipped)).Scan(&createdAt)
	if err != nil {
		return storedCheck{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_export_archives
		(check_id, task_id, unit_id, owner_user_id, archive_size, archive_digest, archive_bytes, archive_ciphertext, encryption)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		checkID, record.TaskID, unitID, ownerID, archiveSize, resultDigest, plainBytes, cipherBytes, archiveEncryption); err != nil {
		return storedCheck{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return storedCheck{}, err
	}
	record.ID = checkID
	record.CreatedAt = createdAt
	record.SkipItems = skipped
	return record, nil
}

// getExportArchive 只读同归属导出检查的归档ZIP；仅kind=export且归档存在才返回。旧无字节导出明确unavailable，其余统一notfound。
func (s *postgresStore) getExportArchive(ctx context.Context, unitID, ownerID, taskID, checkID string) (storedExportArchive, error) {
	check, err := s.getCheck(ctx, unitID, ownerID, taskID, checkID)
	if err != nil {
		return storedExportArchive{}, err
	}
	if check.Kind != checkKindExport {
		return storedExportArchive{}, errNotFound
	}
	var result storedExportArchive
	var archiveDigest, resultDigest, plainBytes, cipherBytes []byte
	var mode string
	err = s.pool.QueryRow(ctx, `SELECT check_id::text, task_id::text, archive_size, archive_digest, archive_bytes, archive_ciphertext, encryption, created_at FROM filing_task_export_archives WHERE check_id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`, checkID, taskID, unitID, ownerID).Scan(&result.CheckID, &result.TaskID, &result.ArchiveSize, &archiveDigest, &plainBytes, &cipherBytes, &mode, &result.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedExportArchive{}, errExportArchiveUnavailable
	}
	if err != nil {
		return storedExportArchive{}, err
	}
	resultDigest, err = decodeDigest(check.ResultDigest)
	if err != nil {
		return storedExportArchive{}, errFilingDecryption
	}
	var payload []byte
	switch mode {
	case encryptionModePlaintext:
		if len(cipherBytes) != 0 {
			return storedExportArchive{}, errFilingDecryption
		}
		payload = append([]byte(nil), plainBytes...)
	case encryptionModeEncrypted:
		if len(plainBytes) != 0 {
			return storedExportArchive{}, errFilingDecryption
		}
		payload, err = decryptProtectedBytesBounded(s.protector, exportArchiveScope(taskID, checkID), cipherBytes, exportArchiveMaxPlaintext, exportArchiveMaxCiphertext)
		if err != nil {
			return storedExportArchive{}, errFilingDecryption
		}
	default:
		return storedExportArchive{}, errFilingDecryption
	}
	if int64(len(payload)) != result.ArchiveSize {
		return storedExportArchive{}, errFilingDecryption
	}
	actual := sha256.Sum256(payload)
	if !bytes.Equal(actual[:], archiveDigest) || !bytes.Equal(archiveDigest, resultDigest) {
		return storedExportArchive{}, errFilingDecryption
	}
	result.CheckID = check.ID
	result.TaskID = check.TaskID
	result.Revision = check.Revision
	result.ObjectIndex = check.ObjectIndex
	result.ResultDigest = check.ResultDigest
	result.ArchiveDigest = digestHex(archiveDigest)
	result.Archive = payload
	return result, nil
}
