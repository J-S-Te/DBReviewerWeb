package precheck

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"grade-business/internal/filingcontract"
	"grade-business/internal/httpx"
)

var errVisualRecheckConflict = errors.New("当前预审批次或图像缺口已变化，请刷新后再试")
var errVisualRecheckDisabled = errors.New("当前未启用图像补审")

const visualRecheckNoEvidence = "此次图像补审仍未取得可复核的原图依据，已保留前序结论和待核范围。"
const visualRecheckUnreadable = "暂时无法读取该图的原件，已保留前序审核结果。"
const visualRecheckNoComparison = "已补齐此处图像观察，未能独立复算的资产图文事项沿用前序待核结论。"

type visualRecheck struct {
	BaseJobID string                             `json:"baseJobId"`
	Target    filingcontract.VisualRecheckTarget `json:"target"`
}

// visualRecheckHTTP 用途 接收监管端选择的单个批准拓扑缺口，排队后沿用标准状态查询。
// 参数 w、r 为响应及包含备案、父批次和目标位置的请求。
// 返回值 无；无资格或失效的目标返回可理解的业务错误。
func (s *Service) visualRecheckHTTP(w http.ResponseWriter, r *http.Request) {
	var target filingcontract.VisualRecheckTarget
	if err := httpx.Decode(w, r, &target); err != nil || !validVisualRecheckTarget(target) {
		httpx.Error(w, 400, "invalid_input", "请选择原预审记录中的一个拓扑图裁切位置")
		return
	}
	job, err := s.startVisualRecheck(r.Context(), r.PathValue("id"), r.PathValue("jobId"), target)
	switch {
	case errors.Is(err, errPrecheckInProgress):
		httpx.Error(w, 409, "precheck_in_progress", "该备案已有预审任务，完成后可复核图像")
	case errors.Is(err, errVisualRecheckConflict):
		httpx.Error(w, 409, "visual_recheck_conflict", errVisualRecheckConflict.Error())
	case errors.Is(err, errVisualRecheckDisabled):
		httpx.Error(w, 409, "visual_recheck_disabled", errVisualRecheckDisabled.Error())
	default:
		reply(w, 202, job, err)
	}
}

// validVisualRecheckTarget 用途 限制外部请求为真实附件标识和有界的精确位置。
// 参数 target 为客户端提交的定位信息，最终归属还须按原批次和原件核对。
// 返回值 基础格式正确时为真。
func validVisualRecheckTarget(target filingcontract.VisualRecheckTarget) bool {
	var attachment pgtype.UUID
	return len(target.AttachmentID) == 36 && attachment.Scan(target.AttachmentID) == nil &&
		attachment.Valid && len(target.FileName) <= 2048 && len(target.Location) <= 2048 &&
		len(target.ScopeID) <= 128 && strings.Contains(target.Location, " · assets 图像区域 (")
}

// startVisualRecheck 用途 对同一备案锁定最新批次并归档，创建继承原结论的单图队列项。
// 参数 ctx、filing、jobID、target 为用户范围内的备案、父批次及精确缺口。
// 返回值 新建或已受理的同一子批次，或材料、权限、批次冲突错误。
func (s *Service) startVisualRecheck(ctx context.Context, filing, jobID string,
	target filingcontract.VisualRecheckTarget,
) (Job, error) {
	if s.reviewer == nil {
		return Job{}, errVisualRecheckDisabled
	}
	profile, err := s.reviewer.inspect(ctx)
	if err != nil {
		return Job{}, err
	}
	if !profile.ImagesEnabled || !profile.TextEnabled {
		return Job{}, errVisualRecheckDisabled
	}
	parent, err := s.Get(ctx, filing, jobID)
	if err != nil {
		return Job{}, err
	}
	if parent.Status != "succeeded" || parent.Source != "deepseek" || parent.Stale ||
		parent.Coverage == nil || !slices.ContainsFunc(parent.Coverage.Gaps, target.MatchesGap) {
		return Job{}, errVisualRecheckConflict
	}
	recheck := visualRecheck{BaseJobID: parent.ID, Target: target}
	var child string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(`+filingLockKey+`)`, filing); err != nil {
			return err
		}
		var err error
		child, err = lockAndQueueVisualRecheck(ctx, tx, filing, recheck, s.profile())
		if err != nil {
			return err
		}
		return notifyQueueOnCommit(ctx, tx, "review")
	})
	if err != nil {
		return Job{}, err
	}
	s.notifyReview()
	return s.Get(ctx, filing, child)
}

// lockAndQueueVisualRecheck 用途 在备案锁下保证只有当前同版本批次可衍生补审。
// 参数 ctx、tx、filing、plan、profile 为事务、备案、目标和当前配置。
// 返回值 子批次标识，若其他任务在途或原批次已失效则返回冲突。
func lockAndQueueVisualRecheck(ctx context.Context, tx pgx.Tx, filing string, plan visualRecheck,
	profile string,
) (string, error) {
	var revision, policy int64
	// 文档复核也先锁备案再锁批次，避免复制人工记录时倒序等待其外键。
	err := tx.QueryRow(ctx, `SELECT material_revision FROM business_cases
		WHERE id=$1 AND kind='filing' AND discarded_at IS NULL FOR NO KEY UPDATE`, filing).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errVisualRecheckConflict
	}
	if err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, `SELECT version FROM filing_material_policy WHERE singleton FOR SHARE`).Scan(&policy); err != nil {
		return "", err
	}
	var latest, status string
	var inDate bool
	var active *visualRecheck
	err = tx.QueryRow(ctx, `SELECT id::text,status,visual_recheck,
		revision=$3 AND check_profile=$2 AND policy_version=$4 AND authorized_by IS NOT NULL AND target_images_authorized
		FROM filing_prechecks WHERE filing_id=$1
		ORDER BY created_at DESC,id DESC LIMIT 1 FOR UPDATE`, filing, profile, revision, policy).
		Scan(&latest, &status, &active, &inDate)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errVisualRecheckConflict
	}
	if err != nil {
		return "", err
	}
	if status == "queued" || status == "running" {
		if inDate && active != nil && *active == plan {
			return latest, nil
		}
		return "", errPrecheckInProgress
	}
	if latest != plan.BaseJobID || status != "succeeded" || !inDate {
		return "", errVisualRecheckConflict
	}
	var otherActive bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM filing_prechecks
		WHERE filing_id=$1 AND status IN ('queued','running'))`, filing).Scan(&otherActive); err != nil {
		return "", err
	}
	if otherActive {
		return "", errPrecheckInProgress
	}
	if err := archiveBatch(ctx, tx, latest); err != nil {
		return "", err
	}
	var child string
	err = tx.QueryRow(ctx, `INSERT INTO filing_prechecks
		(filing_id,revision,materials,policy_version,policy_rules,check_profile,findings,check_results,
		check_source,fallback_reason,unit_fingerprint,material_reviews,material_review_total,
		audit_coverage,audit_issues,industry_type,visual_recheck,authorized_by,authorized_at,target_images_authorized)
		SELECT filing_id,revision,materials,policy_version,policy_rules,check_profile,findings,check_results,
		check_source,fallback_reason,unit_fingerprint,material_reviews,material_review_total,
		audit_coverage,audit_issues,industry_type,$2,authorized_by,authorized_at,target_images_authorized
		FROM filing_precheck_history WHERE id=$1
		RETURNING id::text`, latest, plan).Scan(&child)
	if err != nil {
		return "", err
	}
	return child, inheritVisualRecheckOpinions(ctx, tx, filing, latest, child, revision)
}

// inheritVisualRecheckOpinions 用途 将同一材料版本的原问题意见和人工补录保留到单图补审批次。
// 参数 ctx、tx、filing、parent、child、revision 为事务、备案、父子批次及已冻结的材料版本。
// 返回值 数据库错误，父批次原始意见不受修改。
func inheritVisualRecheckOpinions(ctx context.Context, tx pgx.Tx, filing, parent, child string, revision int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO filing_precheck_issue_reviews
		(filing_id,job_id,issue_id,material_revision,version,decision,remark,issue,reviewer_id,reviewer_name,reviewed_at)
		SELECT filing_id,$3,issue_id,material_revision,version,decision,remark,issue,reviewer_id,reviewer_name,reviewed_at
		FROM filing_precheck_issue_reviews WHERE filing_id=$1 AND job_id=$2 AND material_revision=$4`,
		filing, parent, child, revision)
	return err
}

// visualBase 用途 读取同版父批次的精确图像缺口及保留意见。
// 参数 ctx 为授权上下文，claim 为当前子批次领取快照。
// 返回值 继承的审核结果，或读取错误。
func (s *Service) visualBase(ctx context.Context, claim *filingClaim) (contentResult, error) {
	run, target := &claim.run, claim.visual.Target
	base, err := s.Get(ctx, run.filing, run.job)
	if err != nil {
		return contentResult{}, err
	}
	result := contentResult{checks: base.Checks, source: base.Source,
		coverage: base.Coverage, issues: base.Issues, industryType: base.IndustryType}
	var wasVisualRecheck bool
	if err := s.pool.QueryRow(ctx, `SELECT fallback_reason,visual_recheck IS NOT NULL FROM filing_precheck_history
		WHERE filing_id=$1 AND id=$2`, run.filing, claim.visual.BaseJobID).
		Scan(&result.fallback, &wasVisualRecheck); err != nil {
		return result, err
	}
	if wasVisualRecheck {
		result.fallback = inheritedVisualRecheckFallback(result.fallback)
	}
	if base.Stale || result.coverage == nil || !slices.ContainsFunc(result.coverage.Gaps, target.MatchesGap) {
		result.failure = errVisualRecheckConflict.Error()
		return result, nil
	}
	return result, nil
}

// addVisualRecheckNotice 用途 保留原批次的退回原因并添加当前补审结果。
// 参数 prior、notice 为原有提示及本次补审提示。
// 返回值 去重后同时保留两者的展示文案。
func addVisualRecheckNotice(prior, notice string) string {
	if strings.Contains(prior, notice) {
		return prior
	}
	return strings.TrimSpace(prior + "\n" + notice)
}

// inheritedVisualRecheckFallback 用途 保留全案的历史说明，去掉上一轮单图补审的临时提示。
// 参数 prior 为已归档的上一次单图补审提示。
// 返回值 可以继续随新一轮补审保留的全案说明。
func inheritedVisualRecheckFallback(prior string) string {
	lines := strings.Split(prior, "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool {
		return line == visualRecheckNoEvidence || line == visualRecheckUnreadable || line == visualRecheckNoComparison
	})
	return strings.Join(lines, "\n")
}
