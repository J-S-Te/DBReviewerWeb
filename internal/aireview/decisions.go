package aireview

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/httpx"
)

type decisionInput struct {
	ItemID  string `json:"item_id"`
	Value   string `json:"decision"`
	Comment string `json:"comment"`
}

type humanDecision struct {
	Value         string    `json:"decision"`
	Comment       string    `json:"comment"`
	DecidedBy     string    `json:"decided_by"`
	DecidedByName string    `json:"decided_by_name,omitempty"`
	DecidedAt     time.Time `json:"decided_at"`
}

const decisionFields = "decision,comment,decided_by::text,decided_at"

// decisionHTTP 用途：为授权批次中的正式问题和待核实项记录判定。
// 参数：w、r 为已鉴权的响应与请求，报告和批次取自服务端路由。
// 返回值：无。拒绝非完成批次、非法判定和不属于该批次的条目。
func (s *Service) decisionHTTP(w http.ResponseWriter, r *http.Request) {
	var in decisionInput
	if r.URL.RawQuery != "" || httpx.Decode(w, r, &in) != nil {
		httpx.Error(w, 400, "invalid_decision", "请选择有效的通过或不通过判定。")
		return
	}
	kind, id, _ := strings.Cut(in.ItemID, ":")
	validKind := kind == "finding" || kind == "issue" || kind == "review"
	in.Comment = strings.TrimSpace(in.Comment)
	if !validKind || id == "" || len(in.ItemID) > 512 ||
		strings.ContainsAny(in.ItemID, "\x00\r\n") ||
		(in.Value != "CONFIRMED" && in.Value != "DISMISSED") ||
		utf8.RuneCountInString(in.Comment) > 1000 || strings.ContainsRune(in.Comment, 0) {
		httpx.Error(w, 400, "invalid_decision", "请选择有效判定，复核备注最多 1000 字。")
		return
	}
	actor, ok := access.Current(r.Context())
	if !ok || (actor.Role != access.SystemAdmin && actor.Role != access.Regulator) {
		reply(w, 0, nil, ErrNotFound)
		return
	}
	job, err := s.resultReady(r.Context(), r.PathValue("id"), r.PathValue("runId"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	recorded, err := s.saveDecision(r.Context(), job, actor.ID, kind, id, in)
	reply(w, 200, recorded, err)
}

// saveDecision 用途：追加合法人工判定，保留审核结果及历史判定。
// 参数：ctx 控制事务，job 为已鉴权的完成批次，actor 为操作者。
// 参数：kind 指定所属清单，id 为清单内标识，in 包含完整条目标识、判定及备注。
// 返回值：已提交的新判定或当前相同回执，批次或发现不存在时返回 ErrNotFound。
// 事务：锁住批次，确认问题归属并序列化同批次写入。
func (s *Service) saveDecision(
	ctx context.Context, job Job, actor, kind, id string, in decisionInput,
) (humanDecision, error) {
	var recorded humanDecision
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return recorded, err
	}
	defer tx.Rollback(ctx)
	var locked string
	err = tx.QueryRow(ctx, `SELECT id::text FROM report_ai_review_runs
		WHERE id=$1 AND COALESCE(report_id,upload_id)=$2
		AND status IN ('COMPLETED','COMPLETED_WITH_GAPS')
		AND CASE WHEN result->>'contract'=$5 THEN
			($3::text='issue' AND result->'issues' @>
				jsonb_build_array(jsonb_build_object('issue_id',$4::text)))
			OR ($3='review' AND result->'review_queue' @>
				jsonb_build_array(jsonb_build_object('item_id',$4::text)))
		ELSE $3='finding' AND result->'findings' @>
			jsonb_build_array(jsonb_build_object('finding_id',$4::text))
		END
		FOR UPDATE`, job.ID, job.ReportID, kind, id, v2ReviewContract).Scan(&locked)
	if err != nil {
		return recorded, sourceError(err)
	}
	err = tx.QueryRow(ctx, `SELECT d.decision,d.comment,d.decided_by::text,COALESCE(a.display_name,''),d.decided_at
		FROM report_ai_review_decisions d LEFT JOIN access_accounts a ON a.id=d.decided_by
		WHERE d.run_id=$1 AND d.item_id=$2 ORDER BY d.id DESC LIMIT 1`, job.ID, in.ItemID).
		Scan(&recorded.Value, &recorded.Comment, &recorded.DecidedBy, &recorded.DecidedByName, &recorded.DecidedAt)
	if err == nil && recorded.Value == in.Value && recorded.Comment == in.Comment && recorded.DecidedBy == actor {
		return recorded, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return recorded, err
	}
	err = tx.QueryRow(ctx, `WITH saved AS (
		INSERT INTO report_ai_review_decisions(run_id,item_id,decision,comment,decided_by)
		VALUES($1,$2,$3,$4,$5) RETURNING `+decisionFields+`
	) SELECT s.decision,s.comment,s.decided_by,COALESCE(a.display_name,''),s.decided_at
		FROM saved s LEFT JOIN access_accounts a ON a.id=s.decided_by::uuid`, job.ID, in.ItemID, in.Value, in.Comment, actor).
		Scan(&recorded.Value, &recorded.Comment, &recorded.DecidedBy, &recorded.DecidedByName, &recorded.DecidedAt)
	if err != nil {
		return recorded, err
	}
	return recorded, tx.Commit(ctx)
}

// readDecisions 用途：按完整标识回填两类条目在该批次中的最新判定。
// 参数：ctx 控制读取，view 已完成报告归属核验并包含实际展示的发现。
// 返回值：读取或解码错误。没有判定的条目保留原始机器发现。
func (s *Service) readDecisions(ctx context.Context, view *pageView) error {
	count := len(view.Items) + len(view.ReviewQueue)
	if count == 0 {
		return nil
	}
	rows, err := s.db.Query(ctx, `SELECT DISTINCT ON (d.item_id) d.item_id,d.decision,d.comment,d.decided_by::text,
		COALESCE(a.display_name,''),d.decided_at
		FROM report_ai_review_decisions d LEFT JOIN access_accounts a ON a.id=d.decided_by
		WHERE d.run_id=$1 ORDER BY d.item_id,d.id DESC`, view.RunID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := make(map[string]*pageItem, count)
	for _, group := range [][]pageItem{view.Items, view.ReviewQueue} {
		for i := range group {
			items[group[i].ID] = &group[i]
		}
	}
	for rows.Next() {
		var id string
		var recorded humanDecision
		if err := rows.Scan(&id, &recorded.Value, &recorded.Comment, &recorded.DecidedBy, &recorded.DecidedByName, &recorded.DecidedAt); err != nil {
			return err
		}
		if item := items[id]; item != nil {
			item.Decision = &recorded
		}
	}
	return rows.Err()
}
