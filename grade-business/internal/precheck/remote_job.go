package precheck

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
)

// reviewerFiles 用途 按原件 ID 选择审核范围，ZIP 中多个成员只传一次原包。
// 参数 materials 为当前材料版本，docs 为本机按权限读到的分类材料。
// 返回值 与审核 API 契约匹配的原件列表，不转发无关附件。
func reviewerFiles(materials []Material, docs []filingaudit.Document) []reviewerFile {
	kinds := map[string]string{}
	for _, doc := range docs {
		kinds[doc.AttachmentID] = doc.Kind
	}
	var files []reviewerFile
	for _, m := range materials {
		kind := m.Kind
		switch kind {
		case "filing_form", "classification_report", filingpolicy.DirectDocumentKind, filingpolicy.PackageKind, filingaudit.ExpertOpinion, filingaudit.AuthorizationLetter:
		default:
			kind = kinds[m.ID]
			if kind != "filing_form" && kind != "classification_report" && !filingaudit.IsSupplementalMaterial(kind) {
				continue
			}
		}
		files = append(files, reviewerFile{ID: m.ID, Kind: kind, Name: m.FileName})
	}
	return files
}

// checkRemote 用途 在已领取任务内调用独立服务，回执直接进入平台终审存储，失败不切回本地模型。
// 参数 ctx 为任务上下文，materials 为原件快照，docs 为分类文本，level 为保护等级，progress 记录进度。
// 返回值 可写入的终态结果，或任务租约与持久化错误。
func (run *aiExecution) checkRemote(ctx context.Context, materials []Material, docs []filingaudit.Document,
	level int, progress filingaudit.BatchProgress) (contentResult, error) {
	s := run.service
	result := contentResult{checks: []filingaudit.Result{}}
	registry, err := s.reviewer.files.FilingAuditDirectory(ctx, run.filing, docs)
	if err != nil {
		return result, err
	}
	in := reviewerManifest{
		Level: level, Unit: run.unit, Directory: registry, Attachments: reviewerFiles(materials, docs),
		AuthorizeText: run.authorized, AuthorizeImages: run.authorized && run.targetImages,
	}
	if len(in.Attachments) == 0 {
		result.failure = "未找到可供独立审核的原件，请检查材料。"
		return result, nil
	}
	if err := progress(filingaudit.ReviewingMaterials, nil, len(in.Attachments)); err != nil {
		return result, err
	}
	// 同步审核服务最长处理十分钟，一次续租覆盖传输与计量。取消仍由领取监视器通知。
	run.lease = max(run.lease, 12*time.Minute)
	if err := run.BeforeRequest(ctx); err != nil {
		return result, err
	}
	reply, err := run.remoteSnapshot(ctx, materials, in)
	if err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		slog.Warn("独立备案审核未完成", "jobId", run.job, "revision", run.route.revision, "error", err)
		result.failure = "独立备案审核未取得有效回执，请检查审核服务版本、可用性和材料范围。"
		return result, nil
	}
	if err := progress(filingaudit.SummarizingReview, nil, 0); err != nil {
		return result, err
	}
	result.checks, result.issues, result.coverage = reply.Checks, reply.Issues, reply.Coverage
	if reply.Mode == "model" {
		result.industryType = reply.IndustryType
	}
	result.source = "deepseek"
	switch reply.Mode {
	case "local":
		result.source = "local_rules"
		result.fallback = "未授权外部处理，本次仅执行本地规则。"
	case "partial":
		result.fallback = "独立审核部分检查未完成，请复核未覆盖的事项。"
	}
	return result, nil
}

// remoteSnapshot 用途 复用同案检查点，按真实审核版本、名录、等级、授权及材料摘要隔离。
// 参数 ctx 为任务上下文，materials 为原件快照，in 为审核清单。
// 返回值 通过校验的回执或错误，缓存不复写模型账单，部分失败不作为可复用回执。
func (run *aiExecution) remoteSnapshot(ctx context.Context, materials []Material, in reviewerManifest) (reviewerReply, error) {
	s := run.service
	var reply reviewerReply
	profile, err := json.Marshal([]any{run.route.profile(s.profile()), in.Directory, in.Level, in.AuthorizeText})
	if err != nil {
		return reply, err
	}
	key := auditSnapshotKey(materials, in.Unit, string(profile), in.AuthorizeImages)
	if key != "" {
		err = s.pool.QueryRow(ctx, loadAuditCheckpointSQL, run.filing, run.policy, key, run.force, run.job).Scan(&reply)
		if err == nil {
			return reply.validated(in.AuthorizeText)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return reply, err
		}
	}
	reply, err = s.reviewer.audit(ctx, run.route, run.filing, in)
	if err != nil {
		return reply, err
	}
	for _, usage := range reply.Usage {
		run.recordUsage(ctx, usage)
	}
	if err := run.BeforeRequest(ctx); err != nil {
		return reply, err
	}
	if key != "" && reply.Mode != "partial" {
		reply.Usage = nil
		reply.Calls = 0
		var saved bool
		err = s.pool.QueryRow(ctx, saveAuditCheckpointSQL, run.job, run.claim, key, reply, true).Scan(&saved)
		if err == nil && !saved {
			err = errAILeaseLost
		}
	}
	return reply, err
}
