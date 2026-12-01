package precheck

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/jobqueue"
)

const pollInterval = 250 * time.Millisecond

const filingLockKey = `hashtextextended('filing-precheck:'||current_schema()||':'||$1::uuid::text, 0)`

const readyFilingsSQL = `SELECT DISTINCT pending.filing_id::text FROM filing_prechecks AS pending
	WHERE (pending.status='queued' OR (pending.status='running' AND pending.lease_until<=statement_timestamp()))
	AND NOT EXISTS (SELECT 1 FROM filing_prechecks AS active
		WHERE active.filing_id=pending.filing_id AND active.status='running' AND active.lease_until>statement_timestamp())`

type filingClaim struct {
	run       aiExecution
	materials []Material
	rules     []filingpolicy.Rule
	durations map[string]int64
}

type cancellationSignal struct{ cancel context.CancelFunc }

// Run 用途 在服务生命周期内发现待办备案并分别启动审核，在关停时等待处理退出。
// 参数 ctx 控制发现循环、在途审核和数据库操作。
// 返回值 无。
func (s *Service) Run(ctx context.Context) {
	var active sync.Map
	var workers sync.WaitGroup
	jobqueue.Run(ctx, 1, pollInterval, func(ctx context.Context) error {
		return s.dispatchReadyFilings(ctx, &active, &workers)
	}, func(error) {
		slog.Warn("暂时无法读取待审核备案，将在下轮继续")
	})
	workers.Wait()
}

// dispatchReadyFilings 用途 发现有可领取任务的备案，为每个备案独立启动一次处理。
// 参数 ctx 为服务上下文，active 记录本进程在途备案，workers 跟踪处理退出。
// 返回值 查询待办备案失败时返回数据库错误。
func (s *Service) dispatchReadyFilings(ctx context.Context, active *sync.Map, workers *sync.WaitGroup) error {
	rows, err := s.pool.Query(ctx, readyFilingsSQL)
	if err != nil {
		return err
	}
	filings, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, filing := range filings {
		if _, exists := active.LoadOrStore(filing, struct{}{}); exists {
			continue
		}
		workers.Go(func() {
			defer active.Delete(filing)
			if err := s.runOne(ctx, filing); err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil {
				slog.Warn("备案预审任务暂时无法处理，将在下轮继续", "filingId", filing)
			}
		})
	}
	return nil
}

// claimFiling 用途 按备案短暂锁定领取事务，跨实例确保一个备案只有一个有效执行批次。
// 参数 ctx 控制数据库操作，filing 为独立调度的备案标识。
// 返回值 任务快照，或无可领取任务、数据库操作错误。
func (s *Service) claimFiling(ctx context.Context, filing string) (filingClaim, error) {
	claim := filingClaim{run: aiExecution{service: s, lease: 60 * time.Second}}
	if s.assessor != nil {
		claim.run.lease += s.assessor.Timeout()
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return claim, err
	}
	defer tx.Rollback(ctx)
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(`+filingLockKey+`)`, filing).
		Scan(&locked); err != nil {
		return claim, err
	}
	if !locked {
		return claim, pgx.ErrNoRows
	}
	if _, err := tx.Exec(ctx, expirePrechecksSQL, maxPrecheckAttempts, filing); err != nil {
		return claim, err
	}
	run := &claim.run
	err = tx.QueryRow(ctx, claimPrecheckSQL, maxPrecheckAttempts, int(run.lease.Seconds()), filing).
		Scan(&run.job, &run.filing, &run.revision, &run.claim, &claim.materials, &claim.rules,
			&run.policy, &run.force, &claim.durations, &run.attempt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return claim, err
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return claim, commitErr
	}
	return claim, err
}

// watchClaim 用途 检测其他进程结束或接管任务，撤销本进程对应的审核上下文。
// 参数 ctx 为审核上下文，run 提供批次与租约，cancel 仅结束本次执行。
// 返回值 无。
func (s *Service) watchClaim(ctx context.Context, run *aiExecution, cancel context.CancelFunc) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		var active bool
		err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM filing_prechecks
			`+currentPrecheckClaim+`)`, run.job, run.claim).Scan(&active)
		if err == nil && !active {
			cancel()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
