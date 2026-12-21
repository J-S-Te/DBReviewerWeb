package filingassistant

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 审批默认保留规则仅作为可审计统计/可逆归档依据；除满足180天无活动的活动任务外不修改任何记录。
const (
	RetentionInactivityDays = 180
	RetentionRestoreDays    = 30
	RetentionImportsDays    = 90
	RetentionVersionsDays   = 180
	RetentionAuditDays      = 365
)

const (
	actionArchive             = "archive"
	actionUnarchive           = "unarchive"
	sourceRetentionArchive    = "retention_archive"
	sourceRetentionUnarchive  = "retention_unarchive"
	systemArchiveActorID      = "00000000-0000-0000-0000-000000000000"
	retentionArchiveOperation = "retention.archive"
)

var (
	errTaskArchived         = errors.New("filing assistant task archived")
	errTaskNotArchived      = errors.New("filing assistant task not archived")
	errRestoreWindowExpired = errors.New("filing assistant restore window expired")
)

// RetentionReport 是 dry-run/apply 的稳定元数据报告，不含任务标题、正文、字段值或导入原件。
type RetentionReport struct {
	GeneratedAt                time.Time `json:"generatedAt"`
	Mode                       string    `json:"mode"`
	TasksDueForArchive         int64     `json:"tasksDueForArchive"`
	ArchivedInRecoveryWindow   int64     `json:"archivedInRecoveryWindow"`
	ArchivedPastRecoveryWindow int64     `json:"archivedPastRecoveryWindow"`
	ImportsPast90Days          int64     `json:"importsPast90Days"`
	VersionsPast180Days        int64     `json:"versionsPast180Days"`
	AuditsPast365Days          int64     `json:"auditsPast365Days"`
	ArchivedThisRun            int64     `json:"archivedThisRun"`
}

// RunFilingRetention 默认只报告到期统计；apply=true 仅归档180天无活动的active任务，绝不删除任何数据或处理已过期归档。
// 时间在调用开始时固定一次并以UTC传给同一事务，避免各统计使用不同now或受服务器时区影响。
func RunFilingRetention(ctx context.Context, pool *pgxpool.Pool, apply bool) (RetentionReport, error) {
	return runFilingRetention(ctx, pool, apply, time.Now().UTC())
}

func runFilingRetention(ctx context.Context, pool *pgxpool.Pool, apply bool, now time.Time) (RetentionReport, error) {
	if pool == nil {
		return RetentionReport{}, errors.New("missing retention database pool")
	}
	now = now.UTC()
	report := RetentionReport{GeneratedAt: now, Mode: "dry_run"}
	if apply {
		report.Mode = "apply"
	}
	txOptions := pgx.TxOptions{IsoLevel: pgx.ReadCommitted}
	if !apply {
		txOptions.AccessMode = pgx.ReadOnly
		txOptions.IsoLevel = pgx.RepeatableRead
	}
	tx, err := pool.BeginTx(ctx, txOptions)
	if err != nil {
		return RetentionReport{}, err
	}
	defer tx.Rollback(ctx)
	inactivityCutoff := now.Add(-RetentionInactivityDays * 24 * time.Hour)
	restoreCutoff := now.Add(-RetentionRestoreDays * 24 * time.Hour)
	importsCutoff := now.Add(-RetentionImportsDays * 24 * time.Hour)
	versionsCutoff := now.Add(-RetentionVersionsDays * 24 * time.Hour)
	auditCutoff := now.Add(-RetentionAuditDays * 24 * time.Hour)
	// 活动只取任务更新时间及版本/导入/预检导出检查/深度自查/送审清单的创建时间；审计、查询、回执本身不算活动。
	activity := `GREATEST(t.updated_at,
		COALESCE((SELECT max(r.created_at) FROM filing_task_revisions r WHERE r.task_id=t.id), t.updated_at),
		COALESCE((SELECT max(i.created_at) FROM filing_task_imports i WHERE i.task_id=t.id), t.updated_at),
		COALESCE((SELECT max(c.created_at) FROM filing_task_checks c WHERE c.task_id=t.id), t.updated_at),
		COALESCE((SELECT max(d.created_at) FROM filing_task_deep_checks d WHERE d.task_id=t.id), t.updated_at),
		COALESCE((SELECT max(h.created_at) FROM filing_task_handoffs h WHERE h.task_id=t.id), t.updated_at))`
	dueQuery := `SELECT t.id::text FROM filing_tasks t WHERE t.status='active' AND ` + activity + ` <= $1 ORDER BY t.id`
	if apply {
		dueQuery += ` FOR UPDATE OF t`
	}
	rows, err := tx.Query(ctx, dueQuery, inactivityCutoff)
	if err != nil {
		return RetentionReport{}, err
	}
	due := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return RetentionReport{}, err
		}
		due = append(due, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return RetentionReport{}, err
	}
	rows.Close()
	report.TasksDueForArchive = int64(len(due))
	if apply {
		for _, taskID := range due {
			var currentRevision int64
			var resourceVersion, unitID, ownerID string
			err := tx.QueryRow(ctx, `UPDATE filing_tasks SET status='archived', archived_at=$2 WHERE id=$1 AND status='active' RETURNING current_revision, resource_version, unit_id::text, owner_user_id::text`, taskID, now).Scan(&currentRevision, &resourceVersion, &unitID, &ownerID)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return RetentionReport{}, err
			}
			// 归档不新增修订，审计以当前修订为base/result；仅状态/来源/版本等元数据，无标题、正文或字段值。
			if _, err := tx.Exec(ctx, `INSERT INTO filing_task_audit (task_id, unit_id, owner_user_id, actor_user_id, action, operation_id, base_revision, result_revision, restore_from_revision, changed, source, resource_version) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULL,true,$9,$10)`,
				taskID, unitID, ownerID, systemArchiveActorID, actionArchive, retentionArchiveOperation, currentRevision, currentRevision, sourceRetentionArchive, resourceVersion); err != nil {
				return RetentionReport{}, err
			}
			report.ArchivedThisRun++
		}
	}
	count := func(query string, args ...any) (int64, error) {
		var value int64
		if err := tx.QueryRow(ctx, query, args...).Scan(&value); err != nil {
			return 0, err
		}
		return value, nil
	}
	if report.ArchivedInRecoveryWindow, err = count(`SELECT count(*) FROM filing_tasks WHERE status='archived' AND archived_at >= $1`, restoreCutoff); err != nil {
		return RetentionReport{}, err
	}
	if report.ArchivedPastRecoveryWindow, err = count(`SELECT count(*) FROM filing_tasks WHERE status='archived' AND archived_at < $1`, restoreCutoff); err != nil {
		return RetentionReport{}, err
	}
	if report.ImportsPast90Days, err = count(`SELECT count(*) FROM filing_task_imports WHERE created_at < $1`, importsCutoff); err != nil {
		return RetentionReport{}, err
	}
	if report.VersionsPast180Days, err = count(`SELECT count(*) FROM filing_task_revisions WHERE created_at < $1`, versionsCutoff); err != nil {
		return RetentionReport{}, err
	}
	if report.AuditsPast365Days, err = count(`SELECT count(*) FROM filing_task_audit WHERE created_at < $1`, auditCutoff); err != nil {
		return RetentionReport{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return RetentionReport{}, err
	}
	return report, nil
}
