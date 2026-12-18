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

const deepCheckJobColumns = `id::text, task_id::text, unit_id::text, owner_user_id::text, revision, object_index, resource_version, status, cancel_requested, check_id::text, COALESCE(error_code,''), attempts, created_at, started_at, finished_at, updated_at, COALESCE(claim_token::text,'')`
const deepCheckJobColumnsJ = `j.id::text, j.task_id::text, j.unit_id::text, j.owner_user_id::text, j.revision, j.object_index, j.resource_version, j.status, j.cancel_requested, j.check_id::text, COALESCE(j.error_code,''), j.attempts, j.created_at, j.started_at, j.finished_at, j.updated_at, COALESCE(j.claim_token::text,'')`

type jobScanner interface{ Scan(dest ...any) error }

func scanDeepCheckJob(scanner jobScanner) (deepCheckJob, error) {
	var job deepCheckJob
	var checkID pgtype.Text
	var started, finished pgtype.Timestamptz
	err := scanner.Scan(&job.ID, &job.TaskID, &job.UnitID, &job.OwnerID, &job.Revision, &job.ObjectIndex, &job.ResourceVersion, &job.Status, &job.CancelRequested, &checkID, &job.ErrorCode, &job.Attempts, &job.CreatedAt, &started, &finished, &job.UpdatedAt, &job.ClaimToken)
	if err != nil {
		return deepCheckJob{}, err
	}
	if checkID.Valid {
		value := checkID.String
		job.CheckID = &value
	}
	if started.Valid {
		v := started.Time
		job.StartedAt = &v
	}
	if finished.Valid {
		v := finished.Time
		job.FinishedAt = &v
	}
	return job, nil
}

func (s *postgresStore) createDeepCheckJob(ctx context.Context, unitID, ownerID string, cmd createDeepCheckJobCommand) (deepCheckJob, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return deepCheckJob{}, false, err
	}
	defer tx.Rollback(ctx)
	var current int64
	var resourceVersion, status string
	var updated time.Time
	err = tx.QueryRow(ctx, `SELECT current_revision,resource_version,status,updated_at FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, cmd.TaskID, unitID, ownerID).Scan(&current, &resourceVersion, &status, &updated)
	if errors.Is(err, pgx.ErrNoRows) {
		return deepCheckJob{}, false, errNotFound
	}
	if err != nil {
		return deepCheckJob{}, false, err
	}
	if err := requireTaskWritable(status); err != nil {
		return deepCheckJob{}, false, err
	}
	if cmd.Revision != current {
		return deepCheckJob{}, false, &revisionConflict{CurrentRevision: current, UpdatedAt: updated}
	}
	if cmd.ResourceVersion != resourceVersion {
		return deepCheckJob{}, false, errResourceVersionMismatch
	}
	job, err := scanDeepCheckJob(tx.QueryRow(ctx, `SELECT `+deepCheckJobColumns+` FROM filing_task_deep_check_jobs WHERE task_id=$1 AND revision=$2 AND object_index=$3 AND status IN ('queued','running') FOR UPDATE`, cmd.TaskID, cmd.Revision, cmd.ObjectIndex))
	if err == nil {
		return job, false, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return deepCheckJob{}, false, err
	}
	var count int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3`, cmd.TaskID, unitID, ownerID).Scan(&count); err != nil {
		return deepCheckJob{}, false, err
	}
	if count >= maxDeepChecksPerTask {
		return deepCheckJob{}, false, quotaError(quotaDimensionDeepChecks, maxDeepChecksPerTask)
	}
	id, err := newUUID()
	if err != nil {
		return deepCheckJob{}, false, err
	}
	job, err = scanDeepCheckJob(tx.QueryRow(ctx, `INSERT INTO filing_task_deep_check_jobs(id,task_id,unit_id,owner_user_id,revision,object_index,resource_version,status,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,'queued',clock_timestamp(),clock_timestamp()) RETURNING `+deepCheckJobColumns, id, cmd.TaskID, unitID, ownerID, cmd.Revision, cmd.ObjectIndex, cmd.ResourceVersion))
	if err != nil {
		return deepCheckJob{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return deepCheckJob{}, false, err
	}
	return job, true, nil
}

func (s *postgresStore) getDeepCheckJob(ctx context.Context, unitID, ownerID, taskID, jobID string) (deepCheckJob, error) {
	job, err := scanDeepCheckJob(s.pool.QueryRow(ctx, `SELECT `+deepCheckJobColumns+` FROM filing_task_deep_check_jobs WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`, jobID, taskID, unitID, ownerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return deepCheckJob{}, errNotFound
	}
	return job, err
}

func (s *postgresStore) listDeepCheckJobs(ctx context.Context, unitID, ownerID, taskID string, limit int, after *listPosition) ([]deepCheckJob, *listPosition, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3)`, taskID, unitID, ownerID).Scan(&exists); err != nil {
		return nil, nil, err
	}
	if !exists {
		return nil, nil, errNotFound
	}
	query := `SELECT ` + deepCheckJobColumns + ` FROM filing_task_deep_check_jobs WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3`
	args := []any{taskID, unitID, ownerID}
	if after != nil {
		query += ` AND (created_at,id)<($4::timestamptz,$5::uuid)`
		args = append(args, after.UpdatedAt, after.ID)
	}
	query += ` ORDER BY created_at DESC,id DESC LIMIT $` + fmt.Sprint(len(args)+1)
	args = append(args, limit+1)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := make([]deepCheckJob, 0, limit)
	for rows.Next() {
		job, err := scanDeepCheckJob(rows)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, job)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var next *listPosition
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		next = &listPosition{UpdatedAt: last.CreatedAt, ID: last.ID}
	}
	return items, next, nil
}

func (s *postgresStore) cancelDeepCheckJob(ctx context.Context, unitID, ownerID, taskID, jobID string) (deepCheckJob, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return deepCheckJob{}, false, err
	}
	defer tx.Rollback(ctx)
	job, err := scanDeepCheckJob(tx.QueryRow(ctx, `SELECT `+deepCheckJobColumns+` FROM filing_task_deep_check_jobs WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4 FOR UPDATE`, jobID, taskID, unitID, ownerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return deepCheckJob{}, false, errNotFound
	}
	if err != nil {
		return deepCheckJob{}, false, err
	}
	switch job.Status {
	case deepCheckJobQueued:
		job, err = scanDeepCheckJob(tx.QueryRow(ctx, `UPDATE filing_task_deep_check_jobs SET status='cancelled',cancel_requested=true,finished_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1 RETURNING `+deepCheckJobColumns, jobID))
		if err != nil {
			return deepCheckJob{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return deepCheckJob{}, false, err
		}
		return job, false, nil
	case deepCheckJobRunning:
		if !job.CancelRequested {
			job, err = scanDeepCheckJob(tx.QueryRow(ctx, `UPDATE filing_task_deep_check_jobs SET cancel_requested=true,updated_at=clock_timestamp() WHERE id=$1 RETURNING `+deepCheckJobColumns, jobID))
			if err != nil {
				return deepCheckJob{}, false, err
			}
			if err := tx.Commit(ctx); err != nil {
				return deepCheckJob{}, false, err
			}
		}
		return job, true, nil
	default:
		return job, false, errDeepCheckJobNotCancellable
	}
}

func (s *postgresStore) recoverExpiredDeepCheckJobs(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE filing_task_deep_check_jobs SET status=CASE WHEN cancel_requested THEN 'cancelled' WHEN attempts>= $2 THEN 'failed' ELSE 'queued' END,error_code=CASE WHEN cancel_requested THEN NULL WHEN attempts>=$2 THEN 'worker_interrupted' ELSE NULL END,finished_at=CASE WHEN cancel_requested OR attempts>=$2 THEN $1 ELSE NULL END,started_at=CASE WHEN cancel_requested OR attempts>=$2 THEN started_at ELSE NULL END,lease_expires_at=NULL,claim_token=NULL,updated_at=$1 WHERE status='running' AND lease_expires_at < $1`, now, maxDeepCheckJobAttempts)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *postgresStore) claimDeepCheckJob(ctx context.Context, token string, lease time.Duration, now time.Time) (deepCheckJob, bool, error) {
	job, err := scanDeepCheckJob(s.pool.QueryRow(ctx, `WITH candidate AS (SELECT id FROM filing_task_deep_check_jobs WHERE status='queued' ORDER BY created_at,id FOR UPDATE SKIP LOCKED LIMIT 1) UPDATE filing_task_deep_check_jobs j SET status='running',attempts=j.attempts+1,started_at=$2,updated_at=$2,lease_expires_at=$3,claim_token=$1 FROM candidate WHERE j.id=candidate.id RETURNING `+deepCheckJobColumnsJ, token, now, now.Add(lease)))
	if errors.Is(err, pgx.ErrNoRows) {
		return deepCheckJob{}, false, nil
	}
	if err != nil {
		return deepCheckJob{}, false, err
	}
	return job, true, nil
}

func (s *postgresStore) heartbeatDeepCheckJob(ctx context.Context, jobID, token string, lease time.Duration, now time.Time) (bool, bool, error) {
	var cancel bool
	err := s.pool.QueryRow(ctx, `UPDATE filing_task_deep_check_jobs SET lease_expires_at=$3 WHERE id=$1 AND claim_token=$2 AND status='running' RETURNING cancel_requested`, jobID, token, now.Add(lease)).Scan(&cancel)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, cancel, nil
}

func (s *postgresStore) finishDeepCheckJob(ctx context.Context, unitID, ownerID, jobID, token, outcome, errorCode string) (deepCheckJob, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return deepCheckJob{}, err
	}
	defer tx.Rollback(ctx)
	job, err := scanDeepCheckJob(tx.QueryRow(ctx, `SELECT `+deepCheckJobColumns+` FROM filing_task_deep_check_jobs WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, jobID, unitID, ownerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return deepCheckJob{}, errDeepCheckJobClaimLost
	}
	if err != nil {
		return deepCheckJob{}, err
	}
	if job.Status != deepCheckJobRunning || job.ClaimToken != token {
		return deepCheckJob{}, errDeepCheckJobClaimLost
	}
	now := time.Now().UTC()
	if job.CancelRequested {
		outcome = "cancelled"
	}
	switch outcome {
	case "cancelled":
		job, err = scanDeepCheckJob(tx.QueryRow(ctx, `UPDATE filing_task_deep_check_jobs SET status='cancelled',finished_at=$2,updated_at=$2,lease_expires_at=NULL,claim_token=NULL WHERE id=$1 RETURNING `+deepCheckJobColumns, jobID, now))
	case "requeue":
		if job.Attempts >= maxDeepCheckJobAttempts {
			job, err = scanDeepCheckJob(tx.QueryRow(ctx, `UPDATE filing_task_deep_check_jobs SET status='failed',error_code='worker_interrupted',finished_at=$2,updated_at=$2,lease_expires_at=NULL,claim_token=NULL WHERE id=$1 RETURNING `+deepCheckJobColumns, jobID, now))
		} else {
			job, err = scanDeepCheckJob(tx.QueryRow(ctx, `UPDATE filing_task_deep_check_jobs SET status='queued',started_at=NULL,finished_at=NULL,updated_at=$2,lease_expires_at=NULL,claim_token=NULL,error_code=NULL WHERE id=$1 RETURNING `+deepCheckJobColumns, jobID, now))
		}
	default:
		if errorCode == "" {
			errorCode = "internal_error"
		}
		job, err = scanDeepCheckJob(tx.QueryRow(ctx, `UPDATE filing_task_deep_check_jobs SET status='failed',error_code=$2,finished_at=$3,updated_at=$3,lease_expires_at=NULL,claim_token=NULL WHERE id=$1 RETURNING `+deepCheckJobColumns, jobID, errorCode, now))
	}
	if err != nil {
		return deepCheckJob{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return deepCheckJob{}, err
	}
	return job, nil
}

// insertDeepCheckForJobTx 与同步归档保持相同的任务写锁、配额、密文/明文、摘要与审计规则，由完成作业事务调用。
func (s *postgresStore) insertDeepCheckForJobTx(ctx context.Context, tx pgx.Tx, unitID, ownerID string, record storedDeepCheck) (storedDeepCheck, error) {
	inputDigest, err := decodeDigest(record.InputDigest)
	if err != nil {
		return storedDeepCheck{}, err
	}
	resultDigest, err := decodeDigest(record.ResultDigest)
	if err != nil {
		return storedDeepCheck{}, err
	}
	if (record.Result.Status != deepCheckComplete && record.Result.Status != deepCheckPartial) || record.Result.Coverage.Status != record.Result.Status {
		return storedDeepCheck{}, errDeepAuditProtocol
	}
	coverage, err := json.Marshal(record.Result.Coverage)
	if err != nil {
		return storedDeepCheck{}, err
	}
	conclusions, err := json.Marshal(record.Result.Conclusions)
	if err != nil {
		return storedDeepCheck{}, err
	}
	issues, err := json.Marshal(record.Result.Issues)
	if err != nil {
		return storedDeepCheck{}, err
	}
	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, record.TaskID, unitID, ownerID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedDeepCheck{}, errNotFound
	}
	if err != nil {
		return storedDeepCheck{}, err
	}
	if err := requireTaskWritable(status); err != nil {
		return storedDeepCheck{}, err
	}
	var count int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3`, record.TaskID, unitID, ownerID).Scan(&count); err != nil {
		return storedDeepCheck{}, err
	}
	if count >= maxDeepChecksPerTask {
		return storedDeepCheck{}, quotaError(quotaDimensionDeepChecks, maxDeepChecksPerTask)
	}
	var createdAt time.Time
	var checkID string
	if s.protector == nil {
		err = tx.QueryRow(ctx, `INSERT INTO filing_task_deep_checks (task_id,unit_id,owner_user_id,revision,object_index,resource_version,input_digest,result_digest,status,coverage,conclusions,issues,encryption) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11::jsonb,$12::jsonb,$13) RETURNING id::text,created_at`, record.TaskID, unitID, ownerID, record.Revision, record.ObjectIndex, record.ResourceVersion, inputDigest, resultDigest, record.Result.Status, string(coverage), string(conclusions), string(issues), encryptionModePlaintext).Scan(&checkID, &createdAt)
		if err != nil {
			return storedDeepCheck{}, err
		}
	} else {
		checkID, err = newUUID()
		if err != nil {
			return storedDeepCheck{}, errFilingEncryption
		}
		coverageCipher, e := s.encryptJSONField(deepCheckFieldScope(record.TaskID, record.Revision, checkID, "coverage"), coverage)
		if e != nil {
			return storedDeepCheck{}, errFilingEncryption
		}
		conclusionsCipher, e := s.encryptJSONField(deepCheckFieldScope(record.TaskID, record.Revision, checkID, "conclusions"), conclusions)
		if e != nil {
			return storedDeepCheck{}, errFilingEncryption
		}
		issuesCipher, e := s.encryptJSONField(deepCheckFieldScope(record.TaskID, record.Revision, checkID, "issues"), issues)
		if e != nil {
			return storedDeepCheck{}, errFilingEncryption
		}
		err = tx.QueryRow(ctx, `INSERT INTO filing_task_deep_checks (id,task_id,unit_id,owner_user_id,revision,object_index,resource_version,input_digest,result_digest,status,coverage,conclusions,issues,encryption,coverage_ciphertext,conclusions_ciphertext,issues_ciphertext) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULL,NULL,NULL,$11,$12,$13,$14) RETURNING created_at`, checkID, record.TaskID, unitID, ownerID, record.Revision, record.ObjectIndex, record.ResourceVersion, inputDigest, resultDigest, record.Result.Status, encryptionModeEncrypted, coverageCipher, conclusionsCipher, issuesCipher).Scan(&createdAt)
		if err != nil {
			return storedDeepCheck{}, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_audit (task_id,unit_id,owner_user_id,actor_user_id,action,operation_id,base_revision,result_revision,restore_from_revision,changed,source,resource_version) VALUES($1,$2,$3,$4,'deep_check',$5,$6,$6,NULL,false,'deep_selfcheck',$7)`, record.TaskID, unitID, ownerID, ownerID, checkID, record.Revision, record.ResourceVersion); err != nil {
		return storedDeepCheck{}, err
	}
	record.ID = checkID
	record.CreatedAt = createdAt
	return record, nil
}

func (s *postgresStore) completeDeepCheckJob(ctx context.Context, unitID, ownerID, jobID, token string, record storedDeepCheck) (storedDeepCheck, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return storedDeepCheck{}, err
	}
	defer tx.Rollback(ctx)
	job, err := scanDeepCheckJob(tx.QueryRow(ctx, `SELECT `+deepCheckJobColumns+` FROM filing_task_deep_check_jobs WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, jobID, unitID, ownerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return storedDeepCheck{}, errDeepCheckJobClaimLost
	}
	if err != nil {
		return storedDeepCheck{}, err
	}
	if job.Status != deepCheckJobRunning || job.ClaimToken != token {
		return storedDeepCheck{}, errDeepCheckJobClaimLost
	}
	if job.CancelRequested {
		now := time.Now().UTC()
		if _, err := tx.Exec(ctx, `UPDATE filing_task_deep_check_jobs SET status='cancelled',finished_at=$2,updated_at=$2,lease_expires_at=NULL,claim_token=NULL WHERE id=$1`, jobID, now); err != nil {
			return storedDeepCheck{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return storedDeepCheck{}, err
		}
		return storedDeepCheck{}, errDeepCheckJobCancelled
	}
	if record.TaskID != job.TaskID || record.Revision != job.Revision || record.ObjectIndex != job.ObjectIndex || record.ResourceVersion != job.ResourceVersion {
		return storedDeepCheck{}, errDeepAuditProtocol
	}
	stored, err := s.insertDeepCheckForJobTx(ctx, tx, unitID, ownerID, record)
	if err != nil {
		return storedDeepCheck{}, err
	}
	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `UPDATE filing_task_deep_check_jobs SET status='succeeded',check_id=$2,finished_at=$3,updated_at=$3,lease_expires_at=NULL,claim_token=NULL WHERE id=$1`, jobID, stored.ID, now); err != nil {
		return storedDeepCheck{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return storedDeepCheck{}, err
	}
	return stored, nil
}
