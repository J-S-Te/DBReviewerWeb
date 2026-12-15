package precheck

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sync/atomic"

	"grade-business/internal/filingaudit"
)

// auditSnapshotKey 用途 生成与附件排列顺序无关的整案模型回执缓存键。
// 参数 materials、unit、profile、targetImages 为原件、名录、模型档案及本批整图授权。
// 返回值 SHA-256 键。历史附件缺少原件摘要时返回空，沿用细粒度检查点。
func auditSnapshotKey(materials []Material, unit filingaudit.Unit, profile string, targetImages bool) string {
	if len(materials) == 0 {
		return ""
	}
	ordered := slices.Clone(materials)
	slices.SortFunc(ordered, func(a, b Material) int { return cmp.Compare(a.ID, b.ID) })
	for _, item := range ordered {
		if item.ID == "" || len(item.Digest) != 2*sha256.Size {
			return ""
		}
		if _, err := hex.DecodeString(item.Digest); err != nil {
			return ""
		}
	}
	input, _ := json.Marshal([]any{"llm_deterministic_cache_v2", ordered, filingaudit.AuditMatrixDigest(),
		unitFingerprint(unit), profile, targetImages})
	digest := sha256.Sum256(input)
	return hex.EncodeToString(digest[:])
}

// snapshotWork 用途 独立判断同版质量和跨章窗口能否继续执行，缺少材料本身不会触发补审。
// 参数 result 为已验收快照或当前首轮结果，hit 表示本轮命中同版快照。
// 返回值 依次为需运行的文字质量和跨章复核标志。
func snapshotWork(result filingaudit.BatchResult, hit bool) (bool, bool) {
	quality := result.Quality
	retryQuality := !hit || quality == nil || quality.Status == "partial" &&
		(len(quality.UnfinishedRanges) == 0 || slices.ContainsFunc(quality.UnfinishedRanges,
			func(item filingaudit.QualityRange) bool { return item.Retryable }))
	return retryQuality, result.Relations == nil || result.Relations.RelationRetryable
}

// assessAuditSnapshot 用途 持久化整个输入快照的模型回执，不能替代本轮 Go 验证和结果发布。
// 参数 ctx、model、docs、materials、unit 为本批执行环境和输入，progress 为任务进度。
// 返回值 已保存或本次取得的结构化回执及执行错误。
func (run *aiExecution) assessAuditSnapshot(ctx context.Context, model checkpointedAssessor,
	docs []filingaudit.Document, materials []Material, unit filingaudit.Unit, progress filingaudit.BatchProgress,
) (filingaudit.BatchResult, error) {
	key := auditSnapshotKey(materials, unit, run.service.profile(), run.targetImages)
	var result filingaudit.BatchResult
	var hit bool
	var err error
	if key != "" {
		result, hit, err = run.Load(ctx, key)
		if err != nil {
			return result, err
		}
	}
	if hit {
		if result.Relations != nil {
			result.Relations.SecondaryCalls = 0
		}
		err = progress(filingaudit.ReviewingMaterials, result.Materials, len(docs))
	} else {
		result, err = model.AssessWithCheckpoints(ctx, docs, unit, progress, run)
	}
	qualityWork, relationWork := snapshotWork(result, hit)
	cacheable := (qualityWork || relationWork) && key != "" && err == nil && result.RecoverableReviewGap() == nil && len(result.Checks) > 0
	if cacheable && !hit {
		if err := run.BeforeRequest(ctx); err != nil {
			return result, err
		}
	}
	if run.err == nil && ctx.Err() == nil && (!hit || err == nil) {
		if qualityWork {
			run.service.attachSemanticQuality(ctx, &result, docs)
		}
		client, supported := model.(interface {
			ReviewRelations(context.Context, []filingaudit.Document, *filingaudit.Coverage) *filingaudit.ComprehensiveReview
		})
		if supported && run.authorized && err == nil && relationWork && ctx.Err() == nil {
			var calls atomic.Int64
			measured := filingaudit.WithUsageObserver(ctx, func(callCtx context.Context, usage filingaudit.Usage) {
				if usage.HTTPStatus != 0 || usage.Trace != nil && usage.Trace.RequestSentUnixMS != 0 {
					calls.Add(1)
				}
				run.recordUsage(callCtx, usage)
			})
			if resume, ok := model.(interface {
				ReviewRelationsResuming(context.Context, []filingaudit.Document, *filingaudit.Coverage,
					*filingaudit.ComprehensiveReview) *filingaudit.ComprehensiveReview
			}); ok && result.Relations != nil {
				result.Relations = resume.ReviewRelationsResuming(measured, docs, result.Coverage, result.Relations)
			} else {
				result.Relations = client.ReviewRelations(measured, docs, result.Coverage)
			}
			if result.Relations != nil {
				result.Relations.SecondaryCalls = calls.Load()
			}
		}
	}
	// 成功窗口仅供同版续审，发布层只需要合并后的问题清单。
	if cacheable && run.err == nil && (ctx.Err() == nil || ctx.Err() == context.DeadlineExceeded && result.Quality != nil) {
		err = run.Save(ctx, key, result)
	}
	if result.Relations != nil {
		result.Relations.RelationWindows = nil
	}
	if result.Quality != nil {
		result.Quality.CompletedWindows = nil
	}
	return result, err
}
