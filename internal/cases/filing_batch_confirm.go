package cases

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/filingcontract"
	"grade-business/internal/httpx"
	"grade-business/internal/privacy"
)

type batchConfirmation struct {
	ConclusionIDs    []string `json:"conclusionIds"`
	Comment          string   `json:"comment"`
	JobID            string   `json:"jobId,omitempty"`
	MaterialRevision *int64   `json:"materialRevision,omitempty"`
}

// batchConfirm 用途 只允许审批人员一次确认同批次未处理的常规线下查验项。
// 参数 w 为响应，r 包含办件、结论标识和统一意见。
// 返回值 无，整批成功或失败。
func (s *Service) batchConfirm(w http.ResponseWriter, r *http.Request) {
	actor, ok := issueReviewer(w, r)
	if !ok {
		return
	}
	var in batchConfirmation
	if httpx.Decode(w, r, &in) != nil || len(in.ConclusionIDs) == 0 || len(in.ConclusionIDs) > 1000 ||
		!validIssueText(in.Comment, 2000) || in.JobID != "" && !validID(in.JobID) ||
		in.MaterialRevision != nil && *in.MaterialRevision < 0 {
		respondError(w, ErrInvalid)
		return
	}
	in.Comment = privacy.MaskIdentityNumbers(strings.TrimSpace(in.Comment))
	id := r.PathValue("id")
	var page conclusionPage
	err := pgx.BeginFunc(r.Context(), s.db, func(tx pgx.Tx) error {
		var err error
		page, err = confirmCurrentBatch(r.Context(), tx, id, in, actor)
		return err
	})
	respond(w, http.StatusOK, page, err)
}

// selectedRoutineItems 用途 仅信任终审快照的结构化分类，拒绝重复、未知、冲突或技术未完成项。
// 参数 all 为完整终审快照，ids 为按前端顺序提交的结论标识。
// 返回值 待核销的唯一结论，任一目标非法则不返回部分结果。
func selectedRoutineItems(all []filingcontract.AuditConclusion, ids []string) ([]conclusionItem, error) {
	byID := make(map[string]filingcontract.AuditConclusion, len(all))
	for _, c := range all {
		if _, dup := byID[c.ID]; dup {
			return nil, ErrConflict
		}
		byID[c.ID] = c
	}
	items := make([]conclusionItem, 0, len(ids))
	for _, id := range ids {
		c, found := byID[id]
		if !found || !validText(id, 200) || c.Conclusion != "pending" || c.ReviewCategory != "routine_manual" ||
			(c.ReviewKind != "material" && c.ReviewKind != "external") ||
			c.Blocker == "execution" || c.Blocker == "object" || c.Conflict != "" {
			return nil, ErrInvalid
		}
		items = append(items, conclusionItem{AuditConclusion: c})
		delete(byID, id)
	}
	return items, nil
}

// confirmCurrentBatch 用途 按办件和预审任务顺序加锁，在同一事务核验版本与全部结论。
// 参数 ctx、tx 为事务上下文和连接，id 为办件，in 为提交数据，actor 为可信审核人。
// 返回值 已落库条目，或权限、批次、结论及并发冲突错误。
func confirmCurrentBatch(ctx context.Context, tx pgx.Tx, id string, in batchConfirmation, actor access.Principal) (conclusionPage, error) {
	var page conclusionPage
	rev, err := materialReviewRevision(ctx, tx, id, true)
	if err != nil {
		return page, err
	}
	if in.MaterialRevision != nil && rev != *in.MaterialRevision {
		return page, ErrConflict
	}
	var job, status string
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT id::text,status,audit_coverage FROM filing_prechecks
 WHERE filing_id=$1 AND revision=$2 AND cancelled_at IS NULL
 AND policy_version=(SELECT version FROM filing_material_policy WHERE singleton)
 ORDER BY created_at DESC,id DESC LIMIT 1 FOR UPDATE`, id, rev).Scan(&job, &status, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return page, ErrConflict
	}
	if err != nil {
		return page, err
	}
	if status != "succeeded" || len(raw) == 0 || in.JobID != "" && in.JobID != job {
		return page, ErrConflict
	}
	var snapshot struct {
		Conclusions []filingcontract.AuditConclusion
	}
	if err = json.Unmarshal(raw, &snapshot); err != nil {
		return page, err
	}
	page.Items, err = selectedRoutineItems(snapshot.Conclusions, in.ConclusionIDs)
	if err != nil {
		return page, err
	}
	page.MaterialRevision, page.Available = rev, true
	return page, insertBatchReviews(ctx, tx, id, job, in, actor, &page)
}

// insertBatchReviews 用途 批量写入首个复核版本并返回持久化的审核人与时间，已有意见时整批回滚。
// 参数 ctx、tx 为事务上下文和连接，id、job 为办件与批次，in、actor、page 为提交、执行人和核验结果。
// 返回值 并发冲突或数据库错误，成功时为空。
func insertBatchReviews(ctx context.Context, tx pgx.Tx, id, job string, in batchConfirmation, actor access.Principal, page *conclusionPage) error {
	rows, err := tx.Query(ctx, `INSERT INTO filing_precheck_conclusion_reviews
 (filing_id,job_id,conclusion_id,material_revision,version,decision,remark,reviewer_id,reviewer_name)
 SELECT $1,$2,key,$3,1,'checked',$4,$5,$6 FROM unnest($7::text[]) AS requested(key)
 ON CONFLICT DO NOTHING RETURNING conclusion_id,decision,remark,version,reviewer_name,reviewed_at`,
		id, job, page.MaterialRevision, in.Comment, actor.ID, actor.Name, in.ConclusionIDs)
	if err != nil {
		return err
	}
	defer rows.Close()
	saved := make(map[string]*conclusionReview, len(page.Items))
	for rows.Next() {
		var review conclusionReview
		if err := rows.Scan(&review.ConclusionID, &review.Decision, &review.Remark, &review.Version, &review.Reviewer, &review.ReviewedAt); err != nil {
			return err
		}
		saved[review.ConclusionID] = &review
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range page.Items {
		item := &page.Items[i]
		item.Review = saved[item.ID]
		if item.Review == nil {
			return ErrConflict
		}
		item.EffectiveConclusion = effectiveConclusion(item.Conclusion, item.Review)
	}
	return nil
}
