package precheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingcontract"
)

var errAIInputSuperseded = errors.New("备案预审输入版本已更新")
var errAILeaseLost = errors.New("备案预审任务租约已失效")

type aiExecution struct {
	previous                  *filingcontract.Coverage
	service                   *Service
	job, filing, claim        string
	revision, policy          int64
	unit                      filingcontract.Unit
	unitKey                   string
	findings                  []Finding
	force                     bool
	lease                     time.Duration
	summaryElapsed            time.Duration
	profile                   string
	materials                 []Material
	savedRuleProgress         bool
	aiTimeoutsWithoutProgress int
	attempt                   int
	// authorized 表示本批次已在发起时确认过外部模型处理。
	authorized        bool
	targetImages      bool
	pdf, ocr          bool
	modelStoreTimings *[modelStoreOperationCount]modelStoreTiming
	err               error
}

// BeforeRequest 用途 在复用批次和发出付费请求前核对材料版本、规则版本与执行租约。
// 参数 ctx 为当前执行上下文。
// 返回值 已过期、租约失效或查询错误。
func (run *aiExecution) BeforeRequest(ctx context.Context) error {
	defer run.noteModelStoreTime(modelInputCheck, time.Now())
	snapshot, err := run.service.source(ctx, run.filing)
	if errors.Is(err, ErrNotFound) {
		run.err = run.inputSuperseded("材料已不存在")
		return run.err
	}
	if err == nil && snapshot.Revision != run.revision {
		run.err = run.inputSuperseded("材料版本已变化")
		return run.err
	}
	if err == nil && materialDigestChanged(run.materials, snapshot.Materials) {
		run.err = run.inputSuperseded("材料内容摘要已变化")
		return run.err
	}
	if err != nil {
		run.err = err
		return err
	}
	if run.service.unit != nil {
		currentUnit, err := run.service.unit(ctx, run.filing)
		if errors.Is(err, pgx.ErrNoRows) {
			run.err = run.inputSuperseded("单位名录信息已不存在")
			return run.err
		}
		if err == nil && currentUnit != run.unit {
			run.err = run.inputSuperseded("单位名录信息已变化")
			return run.err
		}
		if err != nil {
			run.err = err
			return err
		}
	}
	run.err = run.renewRequestLease(ctx)
	return run.err
}

// unitFingerprint 用途 为预审结果标记参与模型或本地规则判断的单位名录事实。
// 参数 unit 为已读取的单位名、信用代码和行政区划。
// 返回值 名录事实的 SHA-256 指纹。
func unitFingerprint(unit filingcontract.Unit) string {
	raw, _ := json.Marshal(unit)
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

// renewRequestLease 用途 在获得模型并发配额后校验规则版本并延长请求所需租期。
// 参数 ctx 为本次检查上下文。
// 返回值 查询失败、规则更新或租约失效错误。
func (run *aiExecution) renewRequestLease(ctx context.Context) error {
	var leaseValid, policyValid bool
	err := run.service.pool.QueryRow(ctx, `WITH policy AS (
		SELECT 1 FROM filing_material_policy WHERE singleton AND version=$3
	), renewed AS (
		UPDATE filing_prechecks SET lease_until=GREATEST(lease_until, clock_timestamp()+$4::integer*interval '1 second')
		`+currentPrecheckClaim+`
			AND EXISTS (SELECT 1 FROM policy)
		RETURNING id
	)
	SELECT EXISTS (SELECT 1 FROM renewed), EXISTS (SELECT 1 FROM policy)`,
		run.job, run.claim, run.policy, int(run.lease.Seconds())).Scan(&leaseValid, &policyValid)
	if err != nil {
		return err
	}
	if !policyValid {
		return run.inputSuperseded("审核规则版本已变化")
	}
	if !leaseValid {
		return errAILeaseLost
	}
	return nil
}

// recordUsage 用途 在平台保存独立服务已核算的实际用量，不再重复扣减模型预算。
// 参数 ctx 控制写入，usage 为当前审核的物理调用和脱敏轨迹。
// 返回值 写入失败时停止接受新的结果。
func (run *aiExecution) recordUsage(ctx context.Context, usage filingcontract.Usage) error {
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	started := time.Now()
	_, err := run.service.pool.Exec(recordCtx, `INSERT INTO filing_precheck_ai_usage
		(filing_id,job_id,claim_token,stage,model,provider_request_id,outcome,usage_reported,cache_reported,
		 prompt_tokens,prompt_cache_hit_tokens,prompt_cache_miss_tokens,completion_tokens,reasoning_tokens,
		 duration_ms,http_status,finish_reason,validation_status,reasoning_effort,call_trace,call_content,
		 pruned_rules_count,saved_tokens_est)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,NULLIF($16,0),$17,$18,$19,COALESCE($20::jsonb,'{}'::jsonb),$21,$22,$23)`,
		run.filing, run.job, run.claim, usage.Stage, usage.Model, usage.RequestID, usage.Outcome,
		usage.Reported, usage.CacheReported, usage.PromptTokens, usage.CacheHitTokens,
		usage.CacheMissTokens, usage.CompletionTokens, usage.ReasoningTokens,
		usage.DurationMS, usage.HTTPStatus, usage.FinishReason, usage.Validation,
		usage.ReasoningEffort, usage.Trace, usage.Content,
		usage.PrunedRulesCount, usage.SavedTokensEst)
	run.noteModelStoreTime(modelUsageWrite, started)
	if err != nil {
		slog.Warn("备案预审模型用量暂时无法写入", "jobId", run.job,
			"stage", usage.Stage, "model", usage.Model, "outcome", usage.Outcome,
			"usageReported", usage.Reported, "cacheReported", usage.CacheReported,
			"promptTokens", usage.PromptTokens, "cacheHitTokens", usage.CacheHitTokens,
			"cacheMissTokens", usage.CacheMissTokens, "completionTokens", usage.CompletionTokens,
			"reasoningTokens", usage.ReasoningTokens, "durationMs", usage.DurationMS,
			"prunedRulesCount", usage.PrunedRulesCount, "savedTokensEst", usage.SavedTokensEst,
			"httpStatus", usage.HTTPStatus, "finishReason", usage.FinishReason,
			"validationStatus", usage.Validation, "reasoningEffort", usage.ReasoningEffort,
			"callTrace", usage.Trace)
	}
	return err
}
