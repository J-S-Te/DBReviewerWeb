package cases

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingcontract"
	"grade-business/internal/filingpolicy"
)

type recheckSource struct {
	before  *filingSubmissionSnapshot
	after   filingSubmissionSnapshot
	at      time.Time
	request filingcontract.CorrectionRequest
}

// compareSubmission 用途 根据两次实际送审内容复核正式退回意见和上轮问题，旧记录不推测原件。
// 参数 ctx 为受限的内部任务，job 为已领取的版本及授权主体。
// 返回值 本次比对结果或无法校验材料及调用失败的错误。
func (s *Service) compareSubmission(ctx context.Context, job reviewClaim) (*filingcontract.CorrectionReport, error) {
	source, err := s.recheckSource(ctx, job)
	if err != nil {
		return nil, err
	}
	if source.before == nil || len(source.before.Attachments) == 0 {
		report := &filingcontract.CorrectionReport{Mode: "local", Warnings: []string{"上轮未留存送审清单，无法还原补正前原件。"}}
		for _, r := range source.request.Requirements {
			report.Items = append(report.Items, filingcontract.CorrectionItem{Source: "requirement", Title: r.Target + " · " + r.Requirement,
				Status: "unverified", ReviewKind: "missing_evidence",
				Reason: "缺少上轮送审清单，无法判定修改情况。"})
		}
		return report, nil
	}
	if err = s.correctionIssues(ctx, job.id, &source); err != nil {
		return nil, err
	}
	files, open, err := s.correctionFiles(ctx, job.id, &source)
	if err != nil {
		return nil, err
	}
	allowed := s.allowCorrectionText(ctx, job, source.after.MaterialRevision)
	report, err := s.correctionReview(ctx, job.id, source.request, files, open, allowed)
	if err != nil {
		return nil, err
	}
	if job.authorizer != "" && !allowed {
		report.Warnings = append(report.Warnings, "任务恢复或原授权已失效，仅执行本地核对。")
	}
	if !source.request.PreviousReviewed {
		report.Warnings = append(report.Warnings, "上轮没有同版的已完成预审记录，原有和新增问题按相同规则重新比对。")
	}
	return &report, nil
}

// recheckSource 用途 固定送审、退回、重提三个事件，排除撤销、移交或过期的任务。
// 参数 ctx 是调度上下文，job 是任务版本与租约。
// 返回值 冻结快照和退回时点，任一版本不匹配则不再读取原件。
func (s *Service) recheckSource(ctx context.Context, job reviewClaim) (recheckSource, error) {
	var source recheckSource
	var comment string
	err := s.db.QueryRow(ctx, `SELECT p.submission_snapshot,n.submission_snapshot,r.correction_items,r.comment,r.occurred_at
 FROM filing_correction_rechecks q JOIN business_cases c ON c.id=q.filing_id
 JOIN case_review_events n ON n.case_id=c.id AND n.version=q.version AND n.action='submit'
 JOIN case_review_events r ON r.case_id=c.id AND r.version=q.return_version AND r.action='return_for_correction'
 LEFT JOIN case_review_events p ON p.case_id=c.id AND p.version=q.previous_version
 WHERE q.filing_id=$1 AND q.version=$2 AND q.claim_token=$3 AND c.material_revision=q.revision
 AND c.kind='filing' AND c.cancelled_at IS NULL AND c.discarded_at IS NULL
 AND n.merge_history_scope IS NULL AND r.merge_history_scope IS NULL AND p.merge_history_scope IS NULL
 AND (p.action='submit' OR q.previous_version IS NULL)
 AND NOT EXISTS(SELECT 1 FROM case_review_events WHERE case_id=c.id AND version>n.version AND action='submit')`,
		job.id, job.version, job.token).Scan(&source.before, &source.after, &source.request.Requirements, &comment, &source.at)
	if err != nil {
		return source, err
	}
	if len(source.request.Requirements) == 0 {
		source.request.Requirements = []filingcontract.CorrectionRequirement{{Target: "退回意见", Requirement: comment}}
	}
	return source, nil
}

// correctionIssues 用途 仅取退回当时已完成且材料版本完全一致的一次预审，包含当时有效的手工问题。
// 参数 ctx 为任务上下文，id 为原案，source 为快照和退回时点。
// 返回值 无对应批次时保留按原件重算模式，读取异常时返回错误。
func (s *Service) correctionIssues(ctx context.Context, id string, source *recheckSource) error {
	var batch string
	var issues []filingcontract.Issue
	err := s.db.QueryRow(ctx, `SELECT id::text,audit_issues FROM (
 SELECT id,audit_issues,finished_at FROM filing_prechecks WHERE filing_id=$1 AND revision=$2
 AND status='succeeded' AND cancelled_at IS NULL AND audit_issues IS NOT NULL
 UNION ALL SELECT id,audit_issues,finished_at FROM filing_precheck_history WHERE filing_id=$1 AND revision=$2
 AND status='succeeded' AND cancelled_at IS NULL AND audit_issues IS NOT NULL
 ) b WHERE finished_at<=$3 ORDER BY finished_at DESC,id DESC LIMIT 1`,
		id, source.before.MaterialRevision, source.at).Scan(&batch, &issues)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	opinions, manual, err := issueOpinionsAt(ctx, s.db, id, batch, &source.at)
	if err != nil {
		return err
	}
	source.request.PreviousReviewed = true
	for _, issue := range append(consolidateReviewedIssues(issues, opinions), manual...) {
		if opinion := opinions[issue.ID]; opinion != nil {
			if opinion.Decision != "confirmed" {
				continue
			}
			issue.Status = "confirmed"
		}
		source.request.PriorIssues = append(source.request.PriorIssues, issue)
	}
	return nil
}

// correctionFiles 用途 仅在本次任务内放行冻结的旧件，替换件不得通过普通附件接口重新读取。
// 参数 ctx 是任务上下文，id 是同一原案，source 保存前后两轮送审清单。
// 返回值 去重原件、带身份和摘要校验的打开方法，缺件或串案时返回错误。
func (s *Service) correctionFiles(ctx context.Context, id string, source *recheckSource) (
	[]filingpolicy.Material, func(filingpolicy.Material) (io.ReadCloser, error), error) {
	kinds := make(map[string]string)
	current := make(map[string]bool)
	var ids []string
	for index, snapshot := range []*filingSubmissionSnapshot{source.before, &source.after} {
		for _, a := range snapshot.Attachments {
			if kinds[a.ID] == "" {
				ids = append(ids, a.ID)
			} else if kinds[a.ID] != a.Kind {
				return nil, nil, ErrConflict
			}
			kinds[a.ID] = a.Kind
			if index == 0 {
				source.request.BeforeIDs = append(source.request.BeforeIDs, a.ID)
			} else {
				source.request.AfterIDs = append(source.request.AfterIDs, a.ID)
				current[a.ID] = true
			}
		}
	}
	rows, err := s.db.Query(ctx, `SELECT id::text,kind,file_name,size_bytes,file_key,COALESCE(upload_digest,''),superseded_at IS NOT NULL
 FROM case_attachments WHERE case_id=$1 AND id=ANY($2::uuid[]) AND merge_history_scope IS NULL ORDER BY kind,id`, id, ids)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var files []filingpolicy.Material
	allowed := make(map[filingpolicy.Material]attachmentRow, len(ids))
	for rows.Next() {
		var a attachmentRow
		var replaced bool
		if err := rows.Scan(&a.ID, &a.Kind, &a.FileName, &a.Size, &a.fileKey, &a.Digest, &replaced); err != nil {
			return nil, nil, err
		}
		if kinds[a.ID] != a.Kind || replaced && current[a.ID] {
			return nil, nil, ErrConflict
		}
		file := filingpolicy.Material{ID: a.ID, Kind: a.Kind, FileName: a.FileName, Digest: a.Digest}
		files = append(files, file)
		allowed[file] = a
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(allowed) != len(ids) {
		return nil, nil, ErrNotFound
	}
	return files, func(m filingpolicy.Material) (io.ReadCloser, error) {
		a, ok := allowed[m]
		if !ok {
			return nil, ErrNotFound
		}
		return openReviewFile(s.attachmentDir, a)
	}, nil
}
