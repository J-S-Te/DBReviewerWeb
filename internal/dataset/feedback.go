package dataset

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/privacy"
)

type feedback struct {
	Revision int64     `json:"revision"`
	Decision string    `json:"decision"`
	Remark   string    `json:"remark"`
	At       time.Time `json:"at"`
}
type syncStats struct {
	Imported int `json:"imported"`
	Updated  int `json:"updated"`
	Added    int `json:"added"`
}

// feedbackHTTP 复用已授权业务批次的原始身份，禁止导入包或盲审批次回收意见。
func feedbackHTTP(_ http.ResponseWriter, r *http.Request, tx pgx.Tx, actor string) (any, error) {
	var batch string
	if err := tx.QueryRow(r.Context(), "SELECT id::text FROM dataset_batches WHERE id=$1 AND revoked_at IS NULL AND partition<>'blind' AND NOT external FOR UPDATE", r.PathValue("id")).Scan(&batch); err != nil {
		return nil, err
	}
	rows, err := tx.Query(r.Context(), "SELECT "+sourceFields+sourceJoin+` WHERE b.id=$1 AND b.revoked_at IS NULL AND NOT b.external AND b.partition<>'blind' AND b.revision=s.revision AND b.resource_id=s.resource_id AND b.source_digest=s.source_digest`, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	s, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[source])
	if err != nil {
		return nil, err
	}
	return collectFeedback(r.Context(), tx, s, actor, true)
}

// collectFeedback 按审核运行、修订、正式条目标识回收当前留存意见，撤销同步清除旧参考，不写入专家标签。
func collectFeedback(ctx context.Context, tx pgx.Tx, s source, actor string, resync bool) (syncStats, error) {
	var stats syncStats
	if resync && s.Kind == "filing" {
		candidates, err := filingTasks(ctx, tx, s)
		if err != nil {
			return stats, err
		}
		var start int
		if err = tx.QueryRow(ctx, "SELECT coalesce(max(ordinal),-1)+1 FROM dataset_tasks WHERE batch_id=$1", s.Batch).Scan(&start); err != nil {
			return stats, err
		}
		var extra []candidate
		for _, c := range candidates {
			if c.Kind != "manual" {
				continue
			}
			var exists bool
			if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM dataset_tasks WHERE batch_id=$1 AND item_key=$2)", s.Batch, c.Key).Scan(&exists); err != nil {
				return stats, err
			}
			if !exists {
				extra = append(extra, c)
			}
		}
		if len(extra) > 0 {
			if err = insertTasks(ctx, tx, s.Batch, "train", extra, start); err != nil {
				return stats, err
			}
			stats.Added = len(extra)
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM dataset_feedback f USING dataset_tasks t WHERE f.task_id=t.id AND t.batch_id=$1", s.Batch); err != nil {
		return stats, err
	}
	query := `SELECT item_id,id,decision,comment,decided_at FROM report_ai_review_decisions WHERE run_id=$1 ORDER BY id`
	args := []any{s.Job}
	if s.Kind == "filing" {
		query = `SELECT 'issue:'||issue_id,version,decision,remark,reviewed_at FROM filing_precheck_issue_reviews WHERE job_id=$1 AND filing_id=$2 AND material_revision=$3
  UNION ALL SELECT 'conclusion:'||conclusion_id,version,decision,remark,reviewed_at FROM filing_precheck_conclusion_reviews WHERE job_id=$1 AND filing_id=$2 AND material_revision=$3 ORDER BY 2`
		args = append(args, s.Resource, s.Revision)
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return stats, err
	}
	history := map[string][]feedback{}
	for rows.Next() {
		var k string
		var f feedback
		if err = rows.Scan(&k, &f.Revision, &f.Decision, &f.Remark, &f.At); err != nil {
			rows.Close()
			return stats, err
		}
		history[k] = append(history[k], f)
	}
	if err = rows.Err(); err != nil {
		return stats, err
	}
	rows, err = tx.Query(ctx, `SELECT id::text,item_key,kind,payload,stage FROM dataset_tasks WHERE batch_id=$1 AND kind IN ('issue','review','conclusion','manual','gap') AND (item_key LIKE 'issue:%' OR item_key LIKE 'review:%' OR item_key LIKE 'conclusion:%')`, s.Batch)
	if err != nil {
		return stats, err
	}
	type item struct{ ID, Key, Kind, Raw, Stage string }
	tasks, err := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
	if err != nil {
		return stats, err
	}
	var records [][]any
	for _, t := range tasks {
		prior := ""
		for _, op := range history[t.Key] {
			prior = op.Decision
			note, e := privacy.SealText(ctx, "dataset.feedback", op.Remark)
			if e != nil {
				return stats, e
			}
			records = append(records, []any{t.ID, op.Revision, op.Decision, note, op.At, actor})
		}
		if !resync {
			continue
		}
		c := candidate{Kind: t.Kind}
		if err = openCandidate(ctx, t.Raw, &c); err != nil {
			return stats, err
		}
		if c.Prior == prior {
			continue
		}
		c.Prior = prior
		raw, e := sealCandidate(ctx, c)
		if e != nil {
			return stats, e
		}
		if _, err = tx.Exec(ctx, "UPDATE dataset_tasks SET lane=$2,payload=$3 WHERE id=$1", t.ID, c.lane("train"), raw); err != nil {
			return stats, err
		}
		stats.Updated++
	}
	if len(records) > 0 {
		_, err = tx.CopyFrom(ctx, pgx.Identifier{"dataset_feedback"}, []string{"task_id", "revision", "decision", "remark", "recorded_at", "collected_by"}, pgx.CopyFromRows(records))
	}
	stats.Imported = len(records)
	return stats, err
}

// loadHints 读取绑定当前任务的意见和本版教师预标，内部备注不提供给教师模型。
func loadHints(ctx context.Context, tx pgx.Tx, t *task) error {
	rows, err := tx.Query(ctx, "SELECT revision,decision,remark,recorded_at FROM dataset_feedback WHERE task_id=$1 ORDER BY revision DESC", t.ID)
	if err != nil {
		return err
	}
	t.Feedback, err = pgx.CollectRows(rows, pgx.RowToStructByPos[feedback])
	if err != nil {
		return err
	}
	for i := range t.Feedback {
		f := &t.Feedback[i]
		if f.Remark, err = privacy.OpenText(ctx, "dataset.feedback", f.Remark); err != nil {
			return err
		}
	}
	var raw string
	err = tx.QueryRow(ctx, "SELECT opinions FROM dataset_predictions WHERE task_id=$1 AND version=$2", t.ID, t.Version).Scan(&raw)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	raw, err = privacy.OpenText(ctx, "dataset.teacher", raw)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), &t.Prediction)
}
