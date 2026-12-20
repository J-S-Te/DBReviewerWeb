package cases

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/filingcontract"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/httpx"
)

const correctionReviewPath = "/api/v1/filings/{id}/correction-recheck"

type correctionReviewer func(context.Context, string, filingcontract.CorrectionRequest,
	[]filingpolicy.Material, func(filingpolicy.Material) (io.ReadCloser, error), bool) (filingcontract.CorrectionReport, error)

type recheckPage struct {
	Status           string `json:"status"`
	Version          int64  `json:"version,omitempty"`
	ReturnVersion    int64  `json:"returnVersion,omitempty"`
	PreviousRevision int64  `json:"previousRevision"`
	Revision         int64  `json:"revision"`
	CanRetry         bool   `json:"canRetry,omitempty"`
	*filingcontract.CorrectionReport
}

// WithCorrectionReview 用途 接入独立审核服务，保持原件访问权和正式流程在平台。
// 参数 review 为只读取冻结清单的单轮复审方法。
// 返回值 无。
func (s *Service) WithCorrectionReview(review correctionReviewer) { s.correctionReview = review }

// enqueueCorrection 用途 在原案重提事务内查找实际退回和此前送审，不按最近预审时间推测。
// 参数 ctx 和 tx 是当前办理事务，id 为原案，version 为本轮送审事件版本。
// 返回值 队列持久化失败时回滚送审。无退回事件的旧档不构造一轮虚假复审。
func enqueueCorrection(ctx context.Context, tx pgx.Tx, id string, version int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO filing_correction_rechecks
 (filing_id,version,return_version,previous_version,revision,previous_revision,authorized_by,authorized_at)
 SELECT n.case_id,n.version,r.version,p.version,
  (n.submission_snapshot->>'materialRevision')::bigint,(p.submission_snapshot->>'materialRevision')::bigint,
  CASE WHEN r.authorize_recheck_text THEN r.operator_id END,
  CASE WHEN r.authorize_recheck_text THEN r.occurred_at END
 FROM case_review_events n
 JOIN LATERAL (SELECT * FROM case_review_events WHERE case_id=n.case_id AND version<n.version
    AND action='return_for_correction' ORDER BY version DESC LIMIT 1) r ON r.merge_history_scope IS NULL
 LEFT JOIN LATERAL (SELECT version,submission_snapshot,merge_history_scope FROM case_review_events
    WHERE case_id=n.case_id AND version<r.version AND action='submit'
    ORDER BY version DESC LIMIT 1) p ON p.merge_history_scope IS NULL
 WHERE n.case_id=$1 AND n.version=$2 AND n.action='submit' AND n.from_status='returned'`, id, version)
	return err
}

// correctionHTTP 用途 限定辖区审核员查看本案最近一次有效重提的结果，重跑时重新确认授权。
// 参数 w 为响应，r 为本案读取或带版本的重试请求。
// 返回值 无，返回轮次状态，拒绝越权、重复运行及过期操作。
func (s *Service) correctionHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	actor, ok := issueReviewer(w, r)
	if !ok {
		return
	}
	var input struct {
		versionInput
		AuthorizeText *bool `json:"authorizeText"`
	}
	retry := r.Method == http.MethodPost
	if retry && (httpx.Decode(w, r, &input) != nil || input.ExpectedVersion <= 0 || input.AuthorizeText == nil) {
		respondError(w, ErrInvalid)
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	tx, err := s.db.Begin(ctx)
	if err != nil {
		respondError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	revision, err := materialReviewRevision(ctx, tx, id, true)
	if err != nil {
		respondError(w, err)
		return
	}
	page, err := readRecheck(ctx, tx, id, revision)
	code := http.StatusOK
	if err == nil && retry {
		code = http.StatusAccepted
		if !page.CanRetry || input.ExpectedVersion != page.Version {
			respondError(w, ErrConflict)
			return
		}
		err = restartCorrection(ctx, tx, id, page.Version, actor, *input.AuthorizeText)
		if err == nil {
			page, err = readRecheck(ctx, tx, id, revision)
		}
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	respond(w, code, page, err)
}

// readRecheck 用途 只返回仍与当前材料相符且未经单位合并转移的最近一轮原文。
// 参数 ctx、tx 为已核实辖区的读写事务，id、revision 为锁定的案件及材料版本。
// 返回值 无适用记录时给出 none，其他情况返回队列和证据或查询错误。
func readRecheck(ctx context.Context, tx pgx.Tx, id string, revision int64) (recheckPage, error) {
	var page recheckPage
	err := tx.QueryRow(ctx, `SELECT q.status,q.version,q.return_version,COALESCE(q.previous_revision,0),
 q.revision,CASE WHEN q.status='succeeded' THEN q.result END,q.status IN ('failed','succeeded') AND c.status IN ('pending_initial','pending_final')
 FROM filing_correction_rechecks q JOIN business_cases c ON c.id=q.filing_id
 WHERE q.filing_id=$1 AND q.revision=$2 AND c.cancelled_at IS NULL AND q.version=(
 SELECT max(version) FROM case_review_events WHERE case_id=$1 AND action='submit')
 AND NOT EXISTS (SELECT 1 FROM case_review_events e WHERE e.case_id=$1 AND
 e.version IN(q.version,q.return_version,q.previous_version) AND e.merge_history_scope IS NOT NULL)`, id, revision).
		Scan(&page.Status, &page.Version, &page.ReturnVersion, &page.PreviousRevision, &page.Revision, &page.CorrectionReport, &page.CanRetry)
	if errors.Is(err, pgx.ErrNoRows) {
		return recheckPage{Status: "none"}, nil
	}
	return page, err
}

// restartCorrection 用途 只允许终态任务重新排队，新的授权不继承先前的选择。
// 参数 ctx、tx 是办理事务，id、version 指明本轮，actor 是登录审核人，allow 表示本次外发许可。
// 返回值 更新冲突或数据库错误，成功时为空。
func restartCorrection(ctx context.Context, tx pgx.Tx, id string, version int64, actor access.Principal, allow bool) error {
	tag, err := tx.Exec(ctx, `UPDATE filing_correction_rechecks SET status='queued',
 recoveries=0,next_attempt=clock_timestamp(),requested_by=$3,
 authorized_by=CASE WHEN $4 THEN $3::uuid END, authorized_at=CASE WHEN $4 THEN clock_timestamp() END
 WHERE filing_id=$1 AND version=$2 AND status IN ('succeeded','failed')`, id, version, actor.ID, allow)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return err
}
