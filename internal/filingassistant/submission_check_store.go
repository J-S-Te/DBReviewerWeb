package filingassistant

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// readLatestExport 用途 统一清单冻结和送审核验的导出来源，不跨版本或对象取件。
// 参数 ctx、db 为查询上下文和连接或事务，unitID、ownerID 为归属，target 指定任务对象版本。
// 返回值 最近一份成功导出，无符合条件的归档时返回缺少导出。
func readLatestExport(ctx context.Context, db handoffReader, unitID, ownerID string, target handoffCreateCommand) (storedCheck, error) {
	check, err := scanCheck(db.QueryRow(ctx, `SELECT `+checkColumns+` FROM filing_task_checks
 WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3
 AND revision=$4 AND object_index=$5 AND resource_version=$6 AND kind='export'
 ORDER BY created_at DESC, id DESC LIMIT 1`,
		target.TaskID, unitID, ownerID, target.Revision, target.ObjectIndex, target.ResourceVersion))
	if errors.Is(err, pgx.ErrNoRows) {
		return storedCheck{}, errExportRequired
	}
	return check, err
}

// latestExport 用途 在只读核验中确定当前对象对应的导出。
// 参数 ctx 为请求，unitID、ownerID 为归属，target 指定任务对象版本。
// 返回值 同版最近导出或缺少导出、存储错误。
func (s *postgresStore) latestExport(ctx context.Context, unitID, ownerID string, target handoffCreateCommand) (storedCheck, error) {
	return readLatestExport(ctx, s.pool, unitID, ownerID, target)
}

// submissionLink 用途 从原办件进入时，只有本人单位下唯一关联能确定导出来源。
// 参数 ctx 为请求，unitID、ownerID 为归属，filingID 为原办件编号。
// 返回值 唯一任务对象，未关联或多义时拒绝猜测。
func (s *postgresStore) submissionLink(ctx context.Context, unitID, ownerID, filingID string) (formalLink, error) {
	rows, err := s.pool.Query(ctx, `SELECT task_id::text,object_index FROM filing_task_formal_links
 WHERE unit_id=$1 AND owner_user_id=$2 AND filing_id=$3 LIMIT 2`, unitID, ownerID, filingID)
	if err != nil {
		return formalLink{}, err
	}
	link, err := pgx.CollectExactlyOneRow(rows, func(row pgx.CollectableRow) (formalLink, error) {
		var result formalLink
		err := row.Scan(&result.TaskID, &result.ObjectIndex)
		return result, err
	})
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, pgx.ErrTooManyRows) {
		return formalLink{}, errNotFound
	}
	return link, err
}
