package filingassistant

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/cases"
)

// BindFilingSubmission 用途 在原案送审事务内确认同一账号的有效清单、正式对象和送审事件。
// 参数 ctx 为登录请求，tx 为锁定原案的事务，ref 为任务清单，id 为原案编号，version 为本次提交版本。
// 返回值 绑定成功返回空，过期、错配或越权返回办理错误，失败时由调用方回滚本轮所有写入。
func (s *Service) BindFilingSubmission(ctx context.Context, tx pgx.Tx, ref cases.FilingHandoffRef, id string, version int64) error {
	owner, unit, subject, err := s.formalOperator(ctx)
	store, ok := s.store.(*postgresStore)
	if !ok || err != nil || subject == "" {
		return cases.ErrNotFound
	}
	var revision int64
	var resource, status string
	err = tx.QueryRow(ctx, `SELECT current_revision,resource_version,status FROM filing_tasks
 WHERE id=$1 AND owner_user_id=$2 AND unit_id=$3 FOR UPDATE`, ref.TaskID, owner, unit).Scan(&revision, &resource, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return cases.ErrNotFound
	}
	if err != nil {
		return err
	}
	handoff, err := store.readHandoff(ctx, tx, unit, owner, ref.TaskID, ref.HandoffID)
	if errors.Is(err, errNotFound) {
		return cases.ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != "active" || revision != handoff.Revision || resource != handoff.ResourceVersion {
		return cases.ErrConflict
	}
	var name, level string
	err = tx.QueryRow(ctx, `SELECT system_name,level FROM business_cases
  WHERE id=$1 AND organization_name COLLATE "C"=$2 AND kind='filing'
    AND (directory_unit_id=$3 OR (directory_unit_id IS NULL AND operator_origin))
    AND version=$4 AND status='pending_initial' AND discarded_at IS NULL`, id, subject, unit, version).Scan(&name, &level)
	if errors.Is(err, pgx.ErrNoRows) {
		return cases.ErrNotFound
	}
	if err != nil {
		return err
	}
	if !matchesHandoff(handoff.Manifest, name, level) {
		return cases.ErrConflict
	}
	return recordSubmissionLink(ctx, tx, handoff, owner, unit, id, version)
}

// matchesHandoff 用途 校验清单与正式表单对象和明确等级，未确定等级时由申报人选取。
// 参数 manifest 为后端读取的清单，name 和 level 为原案实际名称和等级代码。
// 返回值 对象不明、名称不同、明确等级不符时返回否。
func matchesHandoff(manifest handoffManifest, name, level string) bool {
	if name == "" || strings.TrimSpace(manifest.ObjectName) != name || manifest.ContractVersion != handoffContractVersion {
		return false
	}
	if manifest.ConfirmedLevel == "" {
		return true
	}
	levels := map[string]string{"第一级": "1", "第二级": "2", "第三级": "3", "第四级": "4", "第五级": "5"}
	return level != "" && levels[manifest.ConfirmedLevel] == level
}

// recordSubmissionLink 用途 在已锁定任务内建立不可覆盖的原案关联，并将清单绑定到本次实际送审。
// 参数 ctx、tx 是办理上下文和事务，h 是清单，owner、unit 是账号和单位，id、version 为原案及事件版本。
// 返回值 已关联其他办件或清单已被使用时返回冲突，其他写入失败返回原始错误。
func recordSubmissionLink(ctx context.Context, tx pgx.Tx, h storedHandoff, owner, unit, id string, version int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO filing_task_formal_links
 (id,task_id,unit_id,owner_user_id,object_index,filing_id,created_by)
 VALUES(gen_random_uuid(),$1,$2,$3,$4,$5,$3)
 ON CONFLICT (task_id,unit_id,owner_user_id,object_index) DO NOTHING`, h.TaskID, unit, owner, h.ObjectIndex, id)
	if err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `INSERT INTO filing_handoff_submissions(handoff_id,link_id,case_id,event_version)
 SELECT $1,id,filing_id,$2 FROM filing_task_formal_links WHERE task_id=$3 AND unit_id=$4
 AND owner_user_id=$5 AND object_index=$6 AND filing_id=$7
 ON CONFLICT DO NOTHING`, h.ID, version, h.TaskID, unit, owner, h.ObjectIndex, id)
	if err == nil && result.RowsAffected() != 1 {
		return cases.ErrConflict
	}
	return err
}
