package precheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/jobqueue"
	"grade-business/internal/localwork"
	"io"
)

// 预读结果仅存于审核服务本地，平台复用原有租约，永不读取旧正文缓存。
const preparedContentProtocol = "reviewer-prepare-v1"

const savePreparationClaimSQL = `INSERT INTO filing_audit_preparations AS p
    (filing_id,revision,check_profile,materials,protocol,claim_token,lease_until)
SELECT filing_id,revision,$1,materials,$2,gen_random_uuid(),statement_timestamp()+interval '60 seconds'`

const acceptPreparationClaimSQL = `
ON CONFLICT (filing_id) DO UPDATE SET revision=EXCLUDED.revision,check_profile=EXCLUDED.check_profile,
    materials=EXCLUDED.materials,protocol=EXCLUDED.protocol,claim_token=EXCLUDED.claim_token,
    lease_until=EXCLUDED.lease_until,prepared_at=NULL,sealed_content=''
WHERE (p.lease_until IS NULL OR p.lease_until<=statement_timestamp()) AND
    (p.revision<EXCLUDED.revision OR (p.revision=EXCLUDED.revision AND
    (p.check_profile<>EXCLUDED.check_profile OR p.materials<>EXCLUDED.materials
     OR p.protocol<>EXCLUDED.protocol OR p.prepared_at IS NULL)))
RETURNING filing_id::text,revision,claim_token::text,materials
`

type preparationClaim struct {
	filing, token string
	revision      int64
	materials     []Material
}

// RunPreparation 用途 运行与主审隔离的两路特征领取循环，支持服务关闭与过期任务接管。
// 参数 ctx 为管理进程的生命周期上下文。
// 返回值 无，未启用时直接退出。
func (s *Service) RunPreparation(ctx context.Context) {
	if s.reviewer == nil {
		return
	}
	jobqueue.RunNotified(ctx, preparationWorkers, queuePollInterval, s.preparationWake, s.prepareOnce, func(err error) {
		if ctx.Err() == nil {
			slog.Warn("备案材料预提取暂未完成", "error_type", fmt.Sprintf("%T", err))
		}
	})
}

// prepareOnce 用途 领取可准备的快照，令牌失效后不得写回较旧原件。
// 参数 ctx 为预提取 Worker 上下文。
// 返回值 无任务时为空，或数据库、解析服务及保存错误。
func (s *Service) prepareOnce(ctx context.Context) error {
	claim, err := s.claimWarmPreparation(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("领取材料预提取: %w", err)
	}
	bounded, cancel := context.WithTimeout(localwork.LowPriority(ctx), 45*time.Second)
	defer cancel()
	files := reviewerFiles(claim.materials)
	var prepared bool
	if len(files) > 0 {
		resp, err := s.reviewer.send(bounded, "/v1/prepare", claim.filing, "", reviewerManifest{Attachments: files}, nil)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		var result struct{ Prepared bool }
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result) != nil || !result.Prepared {
			return errReviewStream
		}
		prepared = true
	}
	// 只释放本次令牌，不覆盖新版本或其他实例续领的预读。
	_, err = s.pool.Exec(ctx, `WITH settled AS (
 DELETE FROM filing_audit_preparations WHERE filing_id=$1 AND revision=$2 AND claim_token=$3 AND protocol=$4
 RETURNING filing_id,revision)
 DELETE FROM filing_audit_warm_requests w USING settled s
 WHERE w.filing_id=s.filing_id AND w.revision=s.revision`,
		claim.filing, claim.revision, claim.token, preparedContentProtocol)
	if prepared {
		s.NotifyPreparation()
	}
	return err
}

// setPreparationStatus 用途 为待处理批次查询未就绪原因及 FIFO 队列前方数量。
// 参数 ctx、query、job 为请求上下文、数据库查询入口与待返回任务。
// 返回值 读取准备及排队状态的数据库错误。
func (s *Service) setPreparationStatus(ctx context.Context,
	query func(context.Context, string, ...any) pgx.Row, job *Job,
) error {
	if job.Status != "queued" || job.Stale {
		return nil
	}
	const ahead = `SELECT count(DISTINCT pending.filing_id) FROM filing_prechecks pending
		WHERE pending.filing_id<>current.filing_id AND (pending.created_at,pending.filing_id)<(current.created_at,current.filing_id)
		AND ` + readyFilingsPredicate
	var queueAhead int
	statement := `SELECT (` + ahead + `)
 FROM filing_prechecks current WHERE current.id=$1 AND current.status='queued' AND current.cancelled_at IS NULL`
	err := query(ctx, statement, job.ID).Scan(&queueAhead)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // 查询期间可能已领取或已结束，下轮读取新阶段。
	}
	if err != nil {
		return fmt.Errorf("读取预审排队状态: %w", err)
	}
	job.QueueReason, job.QueueAhead = "capacity", &queueAhead
	return nil
}
