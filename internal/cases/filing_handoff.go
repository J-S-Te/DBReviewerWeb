package cases

import (
	"context"
	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
)

// FilingHandoffRef 仅传递用户明确选定的任务和清单，归属、版本、对象从库中读取。
type FilingHandoffRef struct {
	TaskID    string `json:"taskId,omitempty"`
	HandoffID string `json:"handoffId,omitempty"`
}

// FilingHandoffBinder 在办理事务中核实清单版本、任务所有权并登记首次或补正提交。
type FilingHandoffBinder interface {
	BindFilingSubmission(context.Context, pgx.Tx, FilingHandoffRef, string, int64) error
}

// SetFilingHandoffBinder 用途 在路由装配时注入任务域对正式提交的绑定能力。
// 参数 binder 为平台填报任务服务，未启用时拒绝携带清单的提交。
// 返回值 无。
func (s *Service) SetFilingHandoffBinder(binder FilingHandoffBinder) {
	s.handoffs = binder
}

// checkSubmissionReplay 用途 仅允许同一清单及其所有者重放同一次首报，避免新清单误认旧回执。
// 参数 ctx 为运营者会话，tx 为持有请求锁的事务，fields 为重试的已校验字段。
// 返回值 首报未关联且本次也未传清单时兼容旧重试，不一致返回冲突。
func checkSubmissionReplay(ctx context.Context, tx pgx.Tx, fields saveFields) error {
	actor, _ := access.Current(ctx)
	var matches bool
	err := tx.QueryRow(ctx, `SELECT COALESCE((
    SELECT h.id::text=$2 AND h.task_id::text=$3 AND h.unit_id::text=$4 AND h.owner_user_id::text=$5
    FROM filing_handoff_submissions s JOIN filing_task_handoffs h ON h.id=s.handoff_id
    WHERE s.case_id=$1 AND s.event_version=(
      SELECT min(version) FROM case_review_events WHERE case_id=$1 AND action='submit')
    ),$2='')`, fields.requestedID, fields.handoff.HandoffID, fields.handoff.TaskID, actor.SubjectID, actor.ID).Scan(&matches)
	if err == nil && !matches {
		return ErrConflict
	}
	return err
}
