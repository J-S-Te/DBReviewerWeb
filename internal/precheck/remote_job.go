package precheck

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"grade-business/internal/filingcontract"
)

// stamp 用途 将服务构建和模型配置共同绑定到批次，避免混用不同版本的回执。
// 参数 无。
// 返回值 不包含配置原文的缓存标识。
func (p reviewerProfile) stamp() string {
	sum := sha256.Sum256([]byte(p.Revision + "\x00" + p.Profile))
	return "reviewer-v1-" + hex.EncodeToString(sum[:])
}

// reviewInput 用途 从当前领取的快照生成同案续审标识和最小授权清单。
// 参数 ctx 控制读取，claim 为领取的材料、授权及可选单图目标，p 为服务能力。
// 返回值 与批次、单位及材料版本绑定的原件清单或不可继续的原因。
func (s *Service) reviewInput(ctx context.Context, claim *filingClaim, p reviewerProfile) (reviewerManifest, error) {
	run := &claim.run
	var in reviewerManifest
	if run.pdf && claim.visual == nil && !p.PDFEnabled {
		return in, run.inputSuperseded("PDF 解析服务已停用")
	}
	if run.profile != p.stamp() {
		if run.attempt != 1 || claim.visual != nil {
			return in, run.inputSuperseded("审核版本已更新，当前批次不能代为切换版本")
		}
		tag, err := s.pool.Exec(ctx, `UPDATE filing_prechecks SET check_profile=$3
 `+currentPrecheckClaim+` AND attempt=1 AND NOT EXISTS(
 SELECT 1 FROM filing_precheck_ai_usage WHERE job_id=$1)`, run.job, run.claim, p.stamp())
		if err != nil {
			return in, err
		}
		if tag.RowsAffected() != 1 {
			return in, run.inputSuperseded("审核版本已更新，但当前批次无法切换版本")
		}
		run.profile = p.stamp()
	}
	if s.unit != nil {
		unit, err := s.unit(ctx, run.filing)
		if err != nil {
			return in, err
		}
		if run.unitKey != "" && run.unitKey != unitFingerprint(unit) {
			return in, run.inputSuperseded("单位名录信息已变化")
		}
		run.unit = unit
	}
	run.unitKey = unitFingerprint(run.unit)
	run.materials = claim.materials
	if err := run.BeforeRequest(ctx); err != nil {
		return in, err
	}
	materials := claim.materials
	if claim.visual != nil {
		if !run.authorized || !run.targetImages || !p.TextEnabled || !p.ImagesEnabled {
			return in, errVisualRecheckDisabled
		}
		in.VisualRecheck = &claim.visual.Target
		i := slices.IndexFunc(materials, func(m Material) bool { return m.ID == in.VisualRecheck.AttachmentID })
		if i < 0 {
			return in, run.inputSuperseded("补审目标图已变化")
		}
		materials = materials[i : i+1]
	} else {
		directory, err := s.reviewer.files.FilingAuditDirectory(ctx, run.filing)
		if err != nil {
			return in, err
		}
		in.Directory = directory
	}
	in.Unit = &run.unit
	in.Level = filingcontract.FilingLevel(s.filingLevel(ctx, run.filing))
	in.ReviewProfile = "comprehensive"
	in.Attachments = reviewerFiles(materials)
	in.authorize(run, p)
	if in.AuthorizeText {
		key, err := run.resumeKey(ctx, in)
		if err != nil {
			return in, err
		}
		in.ResumeKey = key
	}
	return in, run.BeforeRequest(ctx)
}

// resumeKey 用途 为同一办件的完整快照复用回执，强制重审划分新的复用范围。
// 参数 ctx 为数据库读取上下文，in 为授权、单位、历史名录与附件清单。
// 返回值 不含原文的服务端检查点标识，历史查询失败时中止审核。
func (run *aiExecution) resumeKey(ctx context.Context, in reviewerManifest) (string, error) {
	generation := run.job
	materials := slices.Clone(run.materials)
	slices.SortFunc(materials, func(a, b Material) int { return cmp.Compare(a.ID, b.ID) })
	reusable := !run.force && in.VisualRecheck == nil && len(materials) > 0
	for _, item := range materials {
		raw, err := hex.DecodeString(item.Digest)
		if err != nil || len(raw) != sha256.Size {
			reusable = false
			break
		}
	}
	if reusable {
		err := run.service.pool.QueryRow(ctx, `SELECT COALESCE((SELECT id::text FROM filing_precheck_history
 WHERE filing_id=$1 AND revision=$2 AND force_ai AND visual_recheck IS NULL
 ORDER BY created_at DESC,id DESC LIMIT 1),'')`, run.filing, run.revision).Scan(&generation)
		if err != nil {
			return "", err
		}
	}
	in.Attachments = nil
	data, err := json.Marshal([]any{run.filing, run.revision, run.profile, run.policy, generation, materials, in})
	if err != nil {
		return "", err
	}
	key := sha256.Sum256(data)
	return hex.EncodeToString(key[:]), nil
}

// receive 用途 逐项保存已领取批次的初审、进度和脱敏调用记录。
// 参数 ctx 控制当前请求，e 为已校验的事件，progress 负责更新阶段与续租。
// 返回值 无法验证或持久化时终止本轮审核的错误。
func (run *aiExecution) receive(ctx context.Context, e reviewerEvent, progress filingcontract.BatchProgress) error {
	switch e.Type {
	case "progress":
		if e.Total < 0 || e.Stage == "" {
			return errReviewStream
		}
		// 只有逐份快照才替换明细。单图补审阶段的数量指本次上传，不能冲掉整批数据。
		if e.Materials == nil {
			e.Total = 0
		}
		return progress(e.Stage, e.Materials, e.Total)
	case "initial":
		if e.Coverage == nil || e.Coverage.Status == "" {
			return errReviewStream
		}
		initial := InitialReview{Findings: run.findings, Coverage: e.Coverage, ConfirmedIssues: e.ConfirmedIssues}
		return run.service.saveInitialReview(ctx, run, initial)
	case "usage", "catalogFailure":
		u := *e.Usage
		u.Content = e.Content
		if e.CatalogFailure != nil {
			if u.Trace == nil {
				u.Trace = &filingcontract.ModelCallTrace{}
			}
			u.Trace.CatalogFailure = e.CatalogFailure
		}
		return run.recordUsage(ctx, u)
	}
	return errReviewStream
}

// requestReview 用途 绑定服务版本和同版历史，仅接受相同租约与原件下的完整终态。
// 参数 ctx、claim、progress 分别控制生命周期、领取范围和进度，prior 为单图父批次。
// 返回值 本次独立审核回执或读取、传输、授权、版本冲突错误。
func (s *Service) requestReview(ctx context.Context, claim *filingClaim, progress filingcontract.BatchProgress, prior *previousReview) (reviewerReply, error) {
	run := &claim.run
	p, err := s.reviewer.inspect(ctx)
	if err != nil {
		return reviewerReply{}, err
	}
	m, err := s.reviewInput(ctx, claim, p)
	if err != nil {
		return reviewerReply{}, err
	}
	if prior == nil {
		prev := s.previousAudit(ctx, run)
		if len(prev.Conclusions) > 0 || prev.Quality != nil {
			prior = &previousReview{Coverage: prev}
		}
	}
	// 有历史结论时必须交由审核服务重新计算对比，仍复用其已核实的模型检查点。
	if prior == nil && !run.force && m.ResumeKey != "" {
		out, hit, err := run.completedReview(ctx, m, progress)
		if err != nil || hit {
			return out, err
		}
	}
	out, err := s.reviewer.audit(ctx, run.filing, p.Revision, m, prior, func(e reviewerEvent) error {
		return run.receive(ctx, e, progress)
	})
	if err != nil && out.Coverage == nil {
		return reviewerReply{}, err
	}
	streamErr := err
	if err = run.BeforeRequest(ctx); err != nil {
		return reviewerReply{}, err
	}
	if streamErr == nil && prior == nil && m.ResumeKey != "" && out.Mode == "model" &&
		out.Comprehensive != nil && out.Comprehensive.Status == "complete" && !out.Retryable &&
		len(out.Coverage.Conclusions) == 0 && out.Coverage.Quality == nil {
		if err := run.rememberReview(ctx, m.ResumeKey, out); err != nil {
			return reviewerReply{}, err
		}
	}
	return out, streamErr
}

// checkRemote 用途 仅把通过版本、授权和终态校验的服务回执交给平台发布。
// 参数 ctx 控制取消，claim 绑定当前批次，progress 记录处理进度。
// 返回值 可落库的结果或供队列重新调度的原因。
func (s *Service) checkRemote(ctx context.Context, claim *filingClaim, progress filingcontract.BatchProgress) (contentResult, error) {
	run := &claim.run
	var result contentResult
	var prior *previousReview
	if claim.visual != nil {
		var err error
		result, err = s.visualBase(ctx, claim)
		if err != nil || result.failure != "" {
			return result, err
		}
		prior = &previousReview{Checks: result.checks, Issues: result.issues, Coverage: result.coverage, IndustryType: result.industryType}
	}
	out, err := s.requestReview(ctx, claim, progress, prior)
	switch {
	case ctx.Err() != nil:
		return result, ctx.Err()
	case errors.Is(err, errAILeaseLost):
		return result, err
	case errors.Is(err, errAIInputSuperseded):
		result.coverage = nil
		result.issues = nil
		if reason := supersededReason(err); reason != "" {
			result.failure = "材料、单位或审核版本已变化（" + reason + "），请重新发起预审。"
		} else {
			result.failure = "材料、单位或审核版本已变化，请重新发起预审。"
		}
	case errors.Is(err, errVisualRecheckDisabled):
		result.failure = errVisualRecheckDisabled.Error()
	case err != nil && out.Coverage != nil:
		result.checks, result.coverage, result.issues = out.Checks, out.Coverage, out.Issues
		result.failure = "审核异常中断，已保留可核验的部分结果。"
	case err != nil && run.attempt < maxPrecheckAttempts && (!errors.Is(err, errReviewStream) || errors.Is(err, errReviewerUnavailable)):
		return result, errResumeIncompleteReview
	case err != nil:
		result.failure = "材料正文审核未收到可验证的完整回执，请重新发起预审。"
	}
	if err != nil {
		return result, nil
	}
	result.checks, result.coverage, result.issues = out.Checks, out.Coverage, out.Issues
	if len(out.Checks) == 0 && len(out.Coverage.PDFParses) > 0 {
		result.failure = "PDF 未进入规则审核，请核实解析状态后重新发起。"
		return result, nil
	}
	result.industryType = out.IndustryType
	result.source = "local_rules"
	if out.Mode != "local" {
		result.source = "deepseek"
	}
	if prior != nil {
		if !out.VisualResolved {
			result.fallback = addVisualRecheckNotice(result.fallback, visualRecheckNoEvidence)
		} else if !out.VisualCompared {
			result.fallback = addVisualRecheckNotice(result.fallback, visualRecheckNoComparison)
		}
	} else if out.Mode == "partial" {
		if out.Retryable && out.TimedOut {
			run.savedRuleProgress = out.SavedProgress
			if run.savedRuleProgress || run.aiTimeoutsWithoutProgress+1 < maxAITimeoutsWithoutProgress {
				return result, errResumeTimedOutAIReview
			}
		} else if out.Retryable && run.attempt < maxPrecheckAttempts {
			return result, errResumeIncompleteReview
		}
		result.fallback = "部分核验未完成，已保留有效结论。"
		if q := out.Coverage.Quality; q != nil && q.Status == "disabled" {
			result.fallback = "文字质量复核未启用。"
		}
		if out.Retryable {
			result.fallback = "自动补审后仍有技术缺项，已保留有效结论。"
		}
		for _, gap := range out.Coverage.Gaps {
			if gap.Kind == filingcontract.GapKindBudgetSkipped {
				result.fallback = gap.Reason
				break
			}
		}
	} else if out.Mode == "local" && run.pdf && !run.authorized {
		result.fallback = "本次已授权 PDF 解析，未授权外部模型，审核仅执行本地规则。"
	} else if out.Mode == "local" && !run.authorized {
		result.fallback = "未授权外部处理，本次仅执行本地规则。"
	} else if out.Mode == "local" && len(reviewerFiles(claim.materials)) > 0 {
		result.fallback = "审核服务未启用文本模型，本次仅执行本地规则。"
	}
	return result, nil
}

// authorize 用途 按批次授权和服务能力生成清单，图像依赖文本，OCR 依赖原件。
// 参数 run 为已领取的授权快照，p 为当前服务的解析和模型能力。
// 返回值 无，直接设置本次出站清单。
func (in *reviewerManifest) authorize(run *aiExecution, p reviewerProfile) {
	in.AuthorizePDF = run.pdf && p.PDFEnabled && in.VisualRecheck == nil &&
		slices.ContainsFunc(in.Attachments, pdfCandidate)
	in.AuthorizeOCR = in.AuthorizePDF && run.ocr
	in.AuthorizeText = run.authorized && p.TextEnabled && len(in.Attachments) > 0
	in.AuthorizeImages = in.AuthorizeText && run.targetImages && p.ImagesEnabled
}

// completedReview 用途 只复用同日、同案并且无历史比较的已验收终态，保留逐份状态且不重记账。
// 参数 ctx 控制数据库读取，m 为当前授权快照，progress 负责本批次进度。
// 返回值 通过校验的终态、是否命中及读取或租约错误。
func (run *aiExecution) completedReview(ctx context.Context, m reviewerManifest, progress filingcontract.BatchProgress) (reviewerReply, bool, error) {
	var out reviewerReply
	var items []filingcontract.MaterialReview
	var total int
	err := run.service.pool.QueryRow(ctx, `SELECT c.result,h.material_reviews,h.material_review_total
 FROM filing_precheck_ai_checkpoints c JOIN filing_precheck_history h
 ON h.id=c.job_id AND h.filing_id=c.filing_id
 WHERE c.filing_id=$1 AND c.policy_version=$2 AND c.input_key=$3
 AND h.status='succeeded' AND h.created_at >= date_trunc('day',now(),'Asia/Shanghai') AND h.check_profile=$4`,
		run.filing, run.policy, m.ResumeKey, run.profile).Scan(&out, &items, &total)
	if errors.Is(err, pgx.ErrNoRows) {
		return reviewerReply{}, false, nil
	}
	if err != nil {
		return reviewerReply{}, false, err
	}
	validated, err := out.validate(m)
	if err != nil || out.Mode != "model" || out.Calls != 0 {
		return reviewerReply{}, false, errReviewStream
	}
	if err := run.BeforeRequest(ctx); err != nil {
		return reviewerReply{}, false, err
	}
	return validated, true, progress(filingcontract.SummarizingReview, items, total)
}

// rememberReview 用途 将无需历史比较的完整回执绑定到已领取的同版任务，供无变更重提复用。
// 参数 ctx 为数据库上下文，key 为授权及材料指纹，out 是已经验收的服务结果。
// 返回值 保存错误或租约失效错误。
func (run *aiExecution) rememberReview(ctx context.Context, key string, out reviewerReply) error {
	out.Calls, out.Usage = 0, nil
	tag, err := run.service.pool.Exec(ctx, `INSERT INTO filing_precheck_ai_checkpoints
 (filing_id,policy_version,input_key,job_id,result)
 SELECT filing_id,policy_version,$3,id,$4 FROM filing_prechecks `+currentPrecheckClaim+` FOR UPDATE
 ON CONFLICT (filing_id,policy_version,input_key)
 DO UPDATE SET job_id=EXCLUDED.job_id,result=EXCLUDED.result`, run.job, run.claim, key, out)
	if err == nil && tag.RowsAffected() != 1 {
		return errAILeaseLost
	}
	return err
}
