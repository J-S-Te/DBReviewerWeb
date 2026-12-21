package filingassistant

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const importJobColumns = `id::text,task_id::text,unit_id::text,owner_user_id::text,revision,object_index,resource_version,material_kind,file_name,file_name_ciphertext,file_digest,original_plaintext_size,original_bytes,original_bytes_ciphertext,encryption,status,cancel_requested,import_id::text,COALESCE(error_code,''),attempts,created_at,started_at,finished_at,updated_at,COALESCE(claim_token::text,''),history_source::jsonb`
const importJobColumnsJ = `j.id::text,j.task_id::text,j.unit_id::text,j.owner_user_id::text,j.revision,j.object_index,j.resource_version,j.material_kind,j.file_name,j.file_name_ciphertext,j.file_digest,j.original_plaintext_size,j.original_bytes,j.original_bytes_ciphertext,j.encryption,j.status,j.cancel_requested,j.import_id::text,COALESCE(j.error_code,''),j.attempts,j.created_at,j.started_at,j.finished_at,j.updated_at,COALESCE(j.claim_token::text,''),j.history_source::jsonb`

// scanImportJob 用途 读取作业状态、暂存字段和可选的来源快照。
// 参数 row 为作业查询或状态变更返回行。
// 返回值 尚未解密的作业记录或扫描错误。
func scanImportJob(row jobScanner) (importJob, error) {
	var j importJob
	var fnCipher, origCipher []byte
	var origPlain []byte
	var fileName pgtype.Text
	var digest []byte
	var importID pgtype.Text
	var started, finished pgtype.Timestamptz
	err := row.Scan(&j.ID, &j.TaskID, &j.UnitID, &j.OwnerID, &j.Revision, &j.ObjectIndex, &j.ResourceVersion, &j.MaterialKind, &fileName, &fnCipher, &digest, &j.rawPlaintextSize, &origPlain, &origCipher, &j.rawEncryption, &j.Status, &j.CancelRequested, &importID, &j.ErrorCode, &j.Attempts, &j.CreatedAt, &started, &finished, &j.UpdatedAt, &j.ClaimToken, &j.HistorySource)
	if err != nil {
		return importJob{}, err
	}
	if fileName.Valid {
		j.rawFileName = fileName.String
	}
	j.rawFileNameCipher = append([]byte(nil), fnCipher...)
	j.rawOriginal = append([]byte(nil), origPlain...)
	j.rawOriginalCipher = append([]byte(nil), origCipher...)
	j.FileDigest = digestHex(digest)
	if importID.Valid {
		v := importID.String
		j.ImportID = &v
	}
	if started.Valid {
		v := started.Time
		j.StartedAt = &v
	}
	if finished.Valid {
		v := finished.Time
		j.FinishedAt = &v
	}
	return j, nil
}
func (s *postgresStore) hydrateImportJobName(j *importJob) error {
	plain, err := s.decryptStoredField(importJobFieldScope(j.TaskID, j.ID, "file_name"), []byte(j.rawFileName), j.rawFileNameCipher, j.rawEncryption)
	if err != nil {
		return errFilingDecryption
	}
	j.FileName = string(plain)
	return nil
}
func importJobMatchesDigest(j importJob, payload []byte) bool {
	d, err := decodeImportJobDigest(j.FileDigest)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(payload)
	return bytes.Equal(sum[:], d[:]) && int64(len(payload)) == j.rawPlaintextSize
}

// createImportJob 用途 在任务锁下重新核验来源并按修订、对象、原件与来源去重。
// 参数 ctx 为请求，unitID、ownerID 为当前单位和账号，cmd 携带已核验原件与来源。
// 返回值 活跃作业、是否新建和权限、并发或持久化错误。
func (s *postgresStore) createImportJob(ctx context.Context, unitID, ownerID string, cmd createImportJobCommand) (importJob, bool, error) {
	if cmd.MaterialKind != "filing_form" && cmd.MaterialKind != "classification_report" || len(cmd.Original) == 0 || len(cmd.Original) > maxOriginalDocumentBytes || importJobMatchesDigest(importJob{FileDigest: digestHex(cmd.FileDigest[:]), rawPlaintextSize: int64(len(cmd.Original))}, cmd.Original) == false {
		return importJob{}, false, errors.New("invalid import job material")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return importJob{}, false, err
	}
	defer tx.Rollback(ctx)
	var current int64
	var resource, status string
	var updated time.Time
	err = tx.QueryRow(ctx, `SELECT current_revision,resource_version,status,updated_at FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, cmd.TaskID, unitID, ownerID).Scan(&current, &resource, &status, &updated)
	if errors.Is(err, pgx.ErrNoRows) {
		return importJob{}, false, errNotFound
	}
	if err != nil {
		return importJob{}, false, err
	}
	if err := requireTaskWritable(status); err != nil {
		return importJob{}, false, err
	}
	if current != cmd.Revision {
		return importJob{}, false, &revisionConflict{CurrentRevision: current, UpdatedAt: updated}
	}
	if resource != cmd.ResourceVersion {
		return importJob{}, false, errResourceVersionMismatch
	}
	if err := cmd.HistorySource.verify(ctx, tx, unitID, ownerID, cmd.MaterialKind,
		cmd.FileName, digestHex(cmd.FileDigest[:])); err != nil {
		return importJob{}, false, err
	}
	existing, err := scanImportJob(tx.QueryRow(ctx, `SELECT `+importJobColumns+`
		FROM filing_task_import_jobs
		WHERE task_id=$1 AND revision=$2 AND object_index=$3 AND material_kind=$4 AND file_digest=$5
		  AND COALESCE(history_source - 'selectedAt','{}'::jsonb)
		      = COALESCE($6::jsonb - 'selectedAt','{}'::jsonb)
		  AND status IN ('queued','running')`, cmd.TaskID, cmd.Revision, cmd.ObjectIndex,
		cmd.MaterialKind, cmd.FileDigest[:], cmd.HistorySource))
	if err == nil {
		if err := s.hydrateImportJobName(&existing); err != nil {
			return importJob{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return importJob{}, false, err
		}
		return existing, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return importJob{}, false, err
	}
	if err := checkImportQuotaInTxExcluding(ctx, tx, unitID, ownerID, cmd.TaskID, int64(len(cmd.Original)), ""); err != nil {
		return importJob{}, false, err
	}
	id, err := newUUID()
	if err != nil {
		return importJob{}, false, err
	}
	var storedName []byte
	var origPlain, origCipher []byte
	mode := encryptionModePlaintext
	size := int64(len(cmd.Original))
	if s.protector == nil {
		storedName = []byte(cmd.FileName)
		origPlain = cmd.Original
	} else {
		storedName, err = s.encryptField(importJobFieldScope(cmd.TaskID, id, "file_name"), []byte(cmd.FileName))
		if err != nil {
			return importJob{}, false, errFilingEncryption
		}
		origCipher, err = s.encryptField(importJobFieldScope(cmd.TaskID, id, "original_bytes"), cmd.Original)
		if err != nil {
			return importJob{}, false, errFilingEncryption
		}
		mode = encryptionModeEncrypted
	}
	var nameValue *string
	if mode == encryptionModePlaintext {
		v := string(storedName)
		nameValue = &v
		storedName = nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO filing_task_import_jobs
		(id,task_id,unit_id,owner_user_id,revision,object_index,resource_version,material_kind,
		 file_name,file_name_ciphertext,file_digest,original_plaintext_size,original_bytes,
		 original_bytes_ciphertext,encryption,history_source,status,created_at,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16::jsonb,
		 'queued',clock_timestamp(),clock_timestamp())`, id, cmd.TaskID, unitID, ownerID,
		cmd.Revision, cmd.ObjectIndex, cmd.ResourceVersion, cmd.MaterialKind, nameValue,
		storedName, cmd.FileDigest[:], size, origPlain, origCipher, mode, cmd.HistorySource)
	if err != nil {
		return importJob{}, false, err
	}
	job, err := scanImportJob(tx.QueryRow(ctx, `SELECT `+importJobColumns+` FROM filing_task_import_jobs WHERE id=$1`, id))
	if err != nil {
		return importJob{}, false, err
	}
	if err := s.hydrateImportJobName(&job); err != nil {
		return importJob{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return importJob{}, false, err
	}
	return job, true, nil
}

func (s *postgresStore) getImportJob(ctx context.Context, unitID, ownerID, taskID, jobID string) (importJob, error) {
	j, e := scanImportJob(s.pool.QueryRow(ctx, `SELECT `+importJobColumns+` FROM filing_task_import_jobs WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`, jobID, taskID, unitID, ownerID))
	if errors.Is(e, pgx.ErrNoRows) {
		return importJob{}, errNotFound
	}
	if e != nil {
		return importJob{}, e
	}
	if e = s.hydrateImportJobName(&j); e != nil {
		return importJob{}, e
	}
	return j, nil
}
func (s *postgresStore) listImportJobs(ctx context.Context, unitID, ownerID, taskID string, limit int, after *listPosition) ([]importJob, *listPosition, error) {
	var exists bool
	if e := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3)`, taskID, unitID, ownerID).Scan(&exists); e != nil {
		return nil, nil, e
	}
	if !exists {
		return nil, nil, errNotFound
	}
	q := `SELECT ` + importJobColumns + ` FROM filing_task_import_jobs WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3`
	args := []any{taskID, unitID, ownerID}
	if after != nil {
		q += ` AND (created_at,id)<($4::timestamptz,$5::uuid)`
		args = append(args, after.UpdatedAt, after.ID)
	}
	q += ` ORDER BY created_at DESC,id DESC LIMIT $` + fmt.Sprint(len(args)+1)
	args = append(args, limit+1)
	rows, e := s.pool.Query(ctx, q, args...)
	if e != nil {
		return nil, nil, e
	}
	defer rows.Close()
	items := make([]importJob, 0, limit)
	for rows.Next() {
		j, e := scanImportJob(rows)
		if e != nil {
			return nil, nil, e
		}
		if e = s.hydrateImportJobName(&j); e != nil {
			return nil, nil, e
		}
		items = append(items, j)
	}
	if e = rows.Err(); e != nil {
		return nil, nil, e
	}
	var next *listPosition
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		next = &listPosition{UpdatedAt: last.CreatedAt, ID: last.ID}
	}
	return items, next, nil
}
func (s *postgresStore) cancelImportJob(ctx context.Context, unitID, ownerID, taskID, jobID string) (importJob, bool, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return importJob{}, false, e
	}
	defer tx.Rollback(ctx)
	j, e := scanImportJob(tx.QueryRow(ctx, `SELECT `+importJobColumns+` FROM filing_task_import_jobs WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4 FOR UPDATE`, jobID, taskID, unitID, ownerID))
	if errors.Is(e, pgx.ErrNoRows) {
		return importJob{}, false, errNotFound
	}
	if e != nil {
		return importJob{}, false, e
	}
	switch j.Status {
	case importJobQueued:
		j, e = scanImportJob(tx.QueryRow(ctx, `UPDATE filing_task_import_jobs SET status='cancelled',cancel_requested=true,finished_at=clock_timestamp(),updated_at=clock_timestamp(),original_plaintext_size=0,original_bytes=NULL,original_bytes_ciphertext=NULL WHERE id=$1 RETURNING `+importJobColumns, jobID))
		if e == nil {
			e = tx.Commit(ctx)
		}
		if e != nil {
			return importJob{}, false, e
		}
		if e = s.hydrateImportJobName(&j); e != nil {
			return importJob{}, false, e
		}
		return j, false, nil
	case importJobRunning:
		if !j.CancelRequested {
			j, e = scanImportJob(tx.QueryRow(ctx, `UPDATE filing_task_import_jobs SET cancel_requested=true,updated_at=clock_timestamp() WHERE id=$1 RETURNING `+importJobColumns, jobID))
			if e == nil {
				e = tx.Commit(ctx)
			}
			if e != nil {
				return importJob{}, false, e
			}
		}
		if e = s.hydrateImportJobName(&j); e != nil {
			return importJob{}, false, e
		}
		return j, true, nil
	default:
		return j, false, errImportJobNotCancellable
	}
}
func (s *postgresStore) recoverExpiredImportJobs(ctx context.Context, now time.Time) (int64, error) {
	tag, e := s.pool.Exec(ctx, `UPDATE filing_task_import_jobs SET status=CASE WHEN cancel_requested THEN 'cancelled' WHEN attempts>=$2 THEN 'failed' ELSE 'queued' END,error_code=CASE WHEN cancel_requested THEN NULL WHEN attempts>=$2 THEN 'worker_interrupted' ELSE NULL END,finished_at=CASE WHEN cancel_requested OR attempts>=$2 THEN $1 ELSE NULL END,started_at=CASE WHEN cancel_requested OR attempts>=$2 THEN started_at ELSE NULL END,original_plaintext_size=CASE WHEN cancel_requested OR attempts>=$2 THEN 0 ELSE original_plaintext_size END,original_bytes=CASE WHEN cancel_requested OR attempts>=$2 THEN NULL ELSE original_bytes END,original_bytes_ciphertext=CASE WHEN cancel_requested OR attempts>=$2 THEN NULL ELSE original_bytes_ciphertext END,lease_expires_at=NULL,claim_token=NULL,updated_at=$1 WHERE status='running' AND lease_expires_at<$1`, now, maxImportJobAttempts)
	if e != nil {
		return 0, e
	}
	return tag.RowsAffected(), nil
}
func (s *postgresStore) claimImportJob(ctx context.Context, token string, lease time.Duration, now time.Time) (importJob, bool, error) {
	j, e := scanImportJob(s.pool.QueryRow(ctx, `WITH candidate AS (SELECT id FROM filing_task_import_jobs WHERE status='queued' ORDER BY created_at,id FOR UPDATE SKIP LOCKED LIMIT 1) UPDATE filing_task_import_jobs j SET status='running',attempts=j.attempts+1,started_at=$2,updated_at=$2,lease_expires_at=$3,claim_token=$1 FROM candidate WHERE j.id=candidate.id RETURNING `+importJobColumnsJ, token, now, now.Add(lease)))
	if errors.Is(e, pgx.ErrNoRows) {
		return importJob{}, false, nil
	}
	if e != nil {
		return importJob{}, false, e
	}
	return j, true, nil
}
func (s *postgresStore) heartbeatImportJob(ctx context.Context, jobID, token string, lease time.Duration, now time.Time) (bool, bool, error) {
	var cancel bool
	e := s.pool.QueryRow(ctx, `UPDATE filing_task_import_jobs SET lease_expires_at=$3 WHERE id=$1 AND claim_token=$2 AND status='running' RETURNING cancel_requested`, jobID, token, now.Add(lease)).Scan(&cancel)
	if errors.Is(e, pgx.ErrNoRows) {
		return false, false, nil
	}
	return e == nil, cancel, e
}

// materializeImportJob 用途 在异步取证前复核来源和作业归属，校验解密原件。
// 参数 ctx 为作业上下文，unitID、ownerID 为任务单位和所有者，jobID 为作业标识。
// 返回值 带原件的作业或来源失效、读取与校验错误。
func (s *postgresStore) materializeImportJob(ctx context.Context, unitID, ownerID, jobID string) (importJob, error) {
	j, e := scanImportJob(s.pool.QueryRow(ctx, `SELECT `+importJobColumns+` FROM filing_task_import_jobs WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3`, jobID, unitID, ownerID))
	if errors.Is(e, pgx.ErrNoRows) {
		return importJob{}, errNotFound
	}
	if e != nil {
		return importJob{}, e
	}
	if e = s.hydrateImportJobName(&j); e != nil {
		return importJob{}, e
	}
	if j.rawPlaintextSize <= 0 {
		return importJob{}, errImportJobClaimLost
	}
	if e = j.HistorySource.verify(ctx, s.pool, unitID, ownerID, j.MaterialKind,
		j.FileName, j.FileDigest); e != nil {
		return importJob{}, e
	}
	plain, e := s.decryptStoredField(importJobFieldScope(j.TaskID, j.ID, "original_bytes"), j.rawOriginal, j.rawOriginalCipher, j.rawEncryption)
	if e != nil {
		return importJob{}, errFilingDecryption
	}
	j.Original = append([]byte(nil), plain...)
	if !importJobMatchesDigest(j, j.Original) {
		return importJob{}, errFilingDecryption
	}
	return j, nil
}
func importJobTerminalClear(outcome string) bool {
	return outcome == "cancelled" || outcome == "failed" || outcome == "exhausted"
}
func (s *postgresStore) finishImportJob(ctx context.Context, unitID, ownerID, jobID, token, outcome, errorCode string) (importJob, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return importJob{}, e
	}
	defer tx.Rollback(ctx)
	j, e := scanImportJob(tx.QueryRow(ctx, `SELECT `+importJobColumns+` FROM filing_task_import_jobs WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, jobID, unitID, ownerID))
	if errors.Is(e, pgx.ErrNoRows) {
		return importJob{}, errImportJobClaimLost
	}
	if e != nil {
		return importJob{}, e
	}
	if j.Status != importJobRunning || j.ClaimToken != token {
		return importJob{}, errImportJobClaimLost
	}
	now := time.Now().UTC()
	if j.CancelRequested {
		outcome = "cancelled"
	}
	switch outcome {
	case "cancelled":
		j, e = scanImportJob(tx.QueryRow(ctx, `UPDATE filing_task_import_jobs SET status='cancelled',finished_at=$2,updated_at=$2,lease_expires_at=NULL,claim_token=NULL,original_plaintext_size=0,original_bytes=NULL,original_bytes_ciphertext=NULL WHERE id=$1 RETURNING `+importJobColumns, jobID, now))
	case "requeue":
		if j.Attempts >= maxImportJobAttempts {
			j, e = scanImportJob(tx.QueryRow(ctx, `UPDATE filing_task_import_jobs SET status='failed',error_code='worker_interrupted',finished_at=$2,updated_at=$2,lease_expires_at=NULL,claim_token=NULL,original_plaintext_size=0,original_bytes=NULL,original_bytes_ciphertext=NULL WHERE id=$1 RETURNING `+importJobColumns, jobID, now))
		} else {
			j, e = scanImportJob(tx.QueryRow(ctx, `UPDATE filing_task_import_jobs SET status='queued',started_at=NULL,finished_at=NULL,updated_at=$2,lease_expires_at=NULL,claim_token=NULL,error_code=NULL WHERE id=$1 RETURNING `+importJobColumns, jobID, now))
		}
	default:
		if errorCode == "" {
			errorCode = "internal_error"
		}
		j, e = scanImportJob(tx.QueryRow(ctx, `UPDATE filing_task_import_jobs SET status='failed',error_code=$2,finished_at=$3,updated_at=$3,lease_expires_at=NULL,claim_token=NULL,original_plaintext_size=0,original_bytes=NULL,original_bytes_ciphertext=NULL WHERE id=$1 RETURNING `+importJobColumns, jobID, errorCode, now))
	}
	if e != nil {
		return importJob{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return importJob{}, e
	}
	if e = s.hydrateImportJobName(&j); e != nil {
		return importJob{}, e
	}
	_ = importJobTerminalClear(outcome)
	return j, nil
}

// completeImportJob 用途 同事务归档固定修订导入和来源，再清除暂存原件并完成作业。
// 参数 ctx 为上下文，unitID、ownerID 为归属，jobID、token 标识领取权，prepared 为取证结果。
// 返回值 归档记录或取消、来源变化、领取失效及事务错误。
func (s *postgresStore) completeImportJob(ctx context.Context, unitID, ownerID, jobID, token string, prepared createImportCommand) (importRecord, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return importRecord{}, e
	}
	defer tx.Rollback(ctx)
	j, e := scanImportJob(tx.QueryRow(ctx, `SELECT `+importJobColumns+` FROM filing_task_import_jobs WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, jobID, unitID, ownerID))
	if errors.Is(e, pgx.ErrNoRows) {
		return importRecord{}, errImportJobClaimLost
	}
	if e != nil {
		return importRecord{}, e
	}
	if j.Status != importJobRunning || j.ClaimToken != token {
		return importRecord{}, errImportJobClaimLost
	}
	now := time.Now().UTC()
	if j.CancelRequested {
		if _, e = tx.Exec(ctx, `UPDATE filing_task_import_jobs SET status='cancelled',finished_at=$2,updated_at=$2,lease_expires_at=NULL,claim_token=NULL,original_plaintext_size=0,original_bytes=NULL,original_bytes_ciphertext=NULL WHERE id=$1`, jobID, now); e != nil {
			return importRecord{}, e
		}
		if e = tx.Commit(ctx); e != nil {
			return importRecord{}, e
		}
		return importRecord{}, errImportJobCancelled
	}
	if prepared.TaskID != j.TaskID || prepared.Revision != j.Revision || prepared.ResourceVersion != j.ResourceVersion || prepared.ObjectIndex != j.ObjectIndex || prepared.MaterialKind != j.MaterialKind || prepared.FileDigest != mustJobDigest(j.FileDigest) {
		return importRecord{}, errExtractionFailed
	}
	if e = j.HistorySource.verify(ctx, tx, unitID, ownerID, j.MaterialKind,
		prepared.FileName, j.FileDigest); e != nil {
		return importRecord{}, e
	}
	prepared.HistorySource = j.HistorySource
	record, e := s.createImportInTx(ctx, tx, unitID, ownerID, prepared, false, jobID)
	if e != nil {
		return importRecord{}, e
	}
	if _, e = tx.Exec(ctx, `UPDATE filing_task_import_jobs SET status='succeeded',import_id=$2,finished_at=$3,updated_at=$3,lease_expires_at=NULL,claim_token=NULL,original_plaintext_size=0,original_bytes=NULL,original_bytes_ciphertext=NULL WHERE id=$1`, jobID, record.ID, now); e != nil {
		return importRecord{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return importRecord{}, e
	}
	return record, nil
}
func mustJobDigest(value string) [32]byte { d, _ := decodeImportJobDigest(value); return d }
