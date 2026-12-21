package cases

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/filingcontract"
)

type reviewClaim struct {
	id, token, authorizer string
	version               int64
	recoveries            int
}

// RunCorrectionReviews 用途 独立消费原案重提任务，不阻塞受理，也不自动变更审批状态。
// 参数 ctx 为管理进程生命周期。
// 返回值 无，关闭时停止领取，由下一实例恢复逾期任务。
func (s *Service) RunCorrectionReviews(ctx context.Context) {
	if s.correctionReview == nil {
		return
	}
	for ctx.Err() == nil {
		err := s.processCorrection(ctx)
		if err == nil {
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			slog.Warn("补正复审任务未完成，已保留人工办理入口")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(4 * time.Second):
		}
	}
}

// claimCorrection 用途 独占领取一个可执行任务，过期重领只做本地核对，防止重复外发。
// 参数 ctx 为调度上下文。
// 返回值 版本和租约凭据，无任务返回 pgx.ErrNoRows，留痕失败回滚领取。
func (s *Service) claimCorrection(ctx context.Context) (reviewClaim, error) {
	var job reviewClaim
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return job, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `WITH candidate AS (
 SELECT filing_id,version FROM filing_correction_rechecks
 WHERE status IN ('queued','running') AND next_attempt<=clock_timestamp()
 ORDER BY next_attempt FOR UPDATE SKIP LOCKED LIMIT 1)
 UPDATE filing_correction_rechecks q SET status='running',attempt=attempt+1,
 recoveries=recoveries+CASE WHEN status='running' THEN 1 ELSE 0 END,
 claim_token=gen_random_uuid(),next_attempt=clock_timestamp()+interval '11 minutes'
 FROM candidate c WHERE (q.filing_id,q.version)=(c.filing_id,c.version)
 RETURNING q.filing_id::text,q.version,q.claim_token::text,COALESCE(authorized_by::text,''),recoveries`).
		Scan(&job.id, &job.version, &job.token, &job.authorizer, &job.recoveries)
	if err != nil {
		return job, err
	}
	_, err = tx.Exec(ctx, `UPDATE filing_recheck_attempts SET outcome='expired',finished_at=clock_timestamp()
 WHERE filing_id=$1 AND version=$2 AND outcome IS NULL`, job.id, job.version)
	if err != nil {
		return job, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO filing_recheck_attempts
 (filing_id,version,attempt,requested_by,authorized_by,authorize_text)
 SELECT filing_id,version,attempt,requested_by,authorized_by,false
 FROM filing_correction_rechecks WHERE filing_id=$1 AND version=$2`, job.id, job.version)
	if err != nil {
		return job, err
	}
	return job, tx.Commit(ctx)
}

// processCorrection 用途 在租约内完成一次核验，无法取得有效结果时显式标记失败，保留旧回执。
// 参数 ctx 为任务调度上下文。
// 返回值 领取、审核或持久化错误，空闲时返回 pgx.ErrNoRows。
func (s *Service) processCorrection(ctx context.Context) error {
	job, err := s.claimCorrection(ctx)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(access.InternalTaskContext(ctx), 9*time.Minute)
	defer cancel()
	var report *filingcontract.CorrectionReport
	if job.recoveries > 1 {
		err = ErrConflict
	} else {
		report, err = s.compareSubmission(bounded, job)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		report = nil
	}
	finish, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	tag, saveErr := s.db.Exec(finish, `WITH done AS (
 UPDATE filing_correction_rechecks q SET status=CASE WHEN $4::jsonb IS NULL THEN 'failed' ELSE 'succeeded' END,
 claim_token=NULL,result=COALESCE($4::jsonb,result)
 WHERE q.filing_id=$1 AND q.version=$2 AND q.claim_token=$3 AND q.status='running'
 RETURNING filing_id,version,attempt,status)
 UPDATE filing_recheck_attempts a SET outcome=d.status,finished_at=clock_timestamp(),
 calls=($4::jsonb->>'calls')::bigint,tokens=($4::jsonb->>'tokens')::bigint FROM done d
 WHERE (a.filing_id,a.version,a.attempt)=(d.filing_id,d.version,d.attempt)`,
		job.id, job.version, job.token, report)
	if saveErr != nil {
		return saveErr
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return err
}

// allowCorrectionText 用途 核验授权人仍能审核该案，记录本次调用许可，失效时退回本地核验。
// 参数 ctx 为本次复审，job 为已领取任务，revision 为当前快照的版本。
// 返回值 仅未过期、辖区匹配且首次领取的文本授权有效。
func (s *Service) allowCorrectionText(ctx context.Context, job reviewClaim, revision int64) bool {
	if job.authorizer == "" || job.recoveries != 0 {
		return false
	}
	districts, err := access.ReviewTaskDistricts(ctx, s.db, job.authorizer)
	if err != nil {
		return false
	}
	tag, err := s.db.Exec(ctx, `UPDATE filing_recheck_attempts a SET authorize_text=true
 FROM filing_correction_rechecks q JOIN business_cases c ON c.id=q.filing_id
 LEFT JOIN business_cases f ON f.id=c.filing_id
 WHERE (a.filing_id,a.version,a.attempt)=(q.filing_id,q.version,q.attempt)
 AND q.filing_id=$1 AND q.version=$2 AND q.claim_token=$3 AND c.material_revision=$4
 AND c.status IN ('pending_initial','pending_final') AND c.discarded_at IS NULL
 AND c.cancelled_at IS NULL`+caseDistrictScope("$5"), job.id, job.version, job.token, revision, districts)
	return err == nil && tag.RowsAffected() == 1
}
