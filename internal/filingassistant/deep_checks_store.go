package filingassistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// checkDeepCheckQuota 上传前/审核前的非权威门禁，避免记录已满时仍调用外部服务；权威检查仍在归档事务内。
func (s *postgresStore) checkDeepCheckQuota(ctx context.Context, unitID, ownerID, taskID string) error {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3)`, taskID, unitID, ownerID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errNotFound
	}
	var count int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3`, taskID, unitID, ownerID).Scan(&count); err != nil {
		return err
	}
	if count >= maxDeepChecksPerTask {
		return quotaError(quotaDimensionDeepChecks, maxDeepChecksPerTask)
	}
	return nil
}

// createDeepCheck 只插入一次性检查归档和元数据审计，不修改任务、修订、草稿、导入、正式案件或预审表。
func (s *postgresStore) createDeepCheck(ctx context.Context, unitID, ownerID string, record storedDeepCheck) (storedDeepCheck, error) {
	inputDigest, err := decodeDigest(record.InputDigest)
	if err != nil {
		return storedDeepCheck{}, err
	}
	resultDigest, err := decodeDigest(record.ResultDigest)
	if err != nil {
		return storedDeepCheck{}, err
	}
	if record.Result.Status != deepCheckComplete && record.Result.Status != deepCheckPartial || record.Result.Coverage.Status != record.Result.Status {
		return storedDeepCheck{}, errDeepAuditProtocol
	}
	coverage, err := json.Marshal(record.Result.Coverage)
	if err != nil {
		return storedDeepCheck{}, err
	}
	conclusions, err := json.Marshal(record.Result.Conclusions)
	if err != nil {
		return storedDeepCheck{}, err
	}
	issues, err := json.Marshal(record.Result.Issues)
	if err != nil {
		return storedDeepCheck{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return storedDeepCheck{}, err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, record.TaskID, unitID, ownerID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedDeepCheck{}, errNotFound
	}
	if err != nil {
		return storedDeepCheck{}, err
	}
	if err := requireTaskWritable(status); err != nil {
		return storedDeepCheck{}, err
	}
	// 任务行锁串行化同一任务的归档计数与插入；检查绑定的是请求开始时的不可变修订，允许审核期间任务前进。
	var count int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM filing_task_deep_checks WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3`, record.TaskID, unitID, ownerID).Scan(&count); err != nil {
		return storedDeepCheck{}, err
	}
	if count >= maxDeepChecksPerTask {
		return storedDeepCheck{}, quotaError(quotaDimensionDeepChecks, maxDeepChecksPerTask)
	}
	var createdAt time.Time
	var checkID string
	if s.protector == nil {
		err = tx.QueryRow(ctx, `INSERT INTO filing_task_deep_checks
			(task_id, unit_id, owner_user_id, revision, object_index, resource_version, input_digest, result_digest, status, coverage, conclusions, issues, encryption)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11::jsonb,$12::jsonb,$13) RETURNING id::text, created_at`,
			record.TaskID, unitID, ownerID, record.Revision, record.ObjectIndex, record.ResourceVersion, inputDigest, resultDigest, record.Result.Status, string(coverage), string(conclusions), string(issues), encryptionModePlaintext).Scan(&checkID, &createdAt)
		if err != nil {
			return storedDeepCheck{}, err
		}
	} else {
		checkID, err = newUUID()
		if err != nil {
			return storedDeepCheck{}, errFilingEncryption
		}
		coverageCipher, encErr := s.encryptJSONField(deepCheckFieldScope(record.TaskID, record.Revision, checkID, "coverage"), coverage)
		if encErr != nil {
			return storedDeepCheck{}, errFilingEncryption
		}
		conclusionsCipher, encErr := s.encryptJSONField(deepCheckFieldScope(record.TaskID, record.Revision, checkID, "conclusions"), conclusions)
		if encErr != nil {
			return storedDeepCheck{}, errFilingEncryption
		}
		issuesCipher, encErr := s.encryptJSONField(deepCheckFieldScope(record.TaskID, record.Revision, checkID, "issues"), issues)
		if encErr != nil {
			return storedDeepCheck{}, errFilingEncryption
		}
		err = tx.QueryRow(ctx, `INSERT INTO filing_task_deep_checks
			(id, task_id, unit_id, owner_user_id, revision, object_index, resource_version, input_digest, result_digest, status, coverage, conclusions, issues, encryption, coverage_ciphertext, conclusions_ciphertext, issues_ciphertext)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULL,NULL,NULL,$11,$12,$13,$14) RETURNING created_at`,
			checkID, record.TaskID, unitID, ownerID, record.Revision, record.ObjectIndex, record.ResourceVersion, inputDigest, resultDigest, record.Result.Status, encryptionModeEncrypted, coverageCipher, conclusionsCipher, issuesCipher).Scan(&createdAt)
		if err != nil {
			return storedDeepCheck{}, err
		}
	}
	// 审计仅绑定查询快照与执行者，不记为一次任务修订，不写幂等请求表。
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_audit
		(task_id, unit_id, owner_user_id, actor_user_id, action, operation_id, base_revision, result_revision, restore_from_revision, changed, source, resource_version)
		VALUES($1,$2,$3,$4,'deep_check',$5,$6,$6,NULL,false,'deep_selfcheck',$7)`,
		record.TaskID, unitID, ownerID, ownerID, checkID, record.Revision, record.ResourceVersion); err != nil {
		return storedDeepCheck{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return storedDeepCheck{}, err
	}
	record.ID, record.CreatedAt = checkID, createdAt
	return record, nil
}

// listDeepChecks 仅投影历史发现元数据，按 (created_at,id) 稳定降序 keyset 分页。
// 关键保密边界：不选择任何 *_ciphertext，不调用保护器、不解密 coverage/conclusions/issues；仅明文 legacy 行的 coverage 数字可作可选摘要。
func (s *postgresStore) listDeepChecks(ctx context.Context, unitID, ownerID, taskID string, limit int, after *listPosition) ([]deepCheckSummary, *listPosition, error) {
	var taskExists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3)`, taskID, unitID, ownerID).Scan(&taskExists); err != nil {
		return nil, nil, err
	}
	if !taskExists {
		return nil, nil, errNotFound
	}
	query := `SELECT id::text, revision, object_index, resource_version, status, created_at,
		CASE WHEN encryption = 'plaintext' AND coverage->>'reviewed' ~ '^[0-9]{1,9}$' THEN (coverage->>'reviewed')::integer END,
		CASE WHEN encryption = 'plaintext' AND coverage->>'unresolved' ~ '^[0-9]{1,9}$' THEN (coverage->>'unresolved')::integer END,
		CASE WHEN encryption = 'plaintext' AND jsonb_typeof(coverage->'gaps') = 'array' THEN jsonb_array_length(coverage->'gaps') END,
		CASE WHEN encryption = 'plaintext' AND jsonb_typeof(coverage->'limitations') = 'array' THEN jsonb_array_length(coverage->'limitations') END
		FROM filing_task_deep_checks WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3`
	args := []any{taskID, unitID, ownerID}
	if after != nil {
		query += ` AND (created_at, id) < ($4::timestamptz, $5::uuid)`
		args = append(args, after.UpdatedAt, after.ID)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT $` + fmt.Sprint(len(args)+1)
	args = append(args, limit+1)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := make([]deepCheckSummary, 0, limit)
	for rows.Next() {
		var item deepCheckSummary
		var reviewed, unresolved, gapCount, limitationCount pgtype.Int4
		if err := rows.Scan(&item.CheckID, &item.Revision, &item.ObjectIndex, &item.ResourceVersion, &item.Status, &item.CreatedAt, &reviewed, &unresolved, &gapCount, &limitationCount); err != nil {
			return nil, nil, err
		}
		item.Kind = deepCheckKind
		item.Coverage.Status = item.Status
		if reviewed.Valid {
			value := int(reviewed.Int32)
			item.Coverage.Reviewed = &value
		}
		if unresolved.Valid {
			value := int(unresolved.Int32)
			item.Coverage.Unresolved = &value
		}
		if gapCount.Valid {
			value := int(gapCount.Int32)
			item.Coverage.GapCount = &value
		}
		if limitationCount.Valid {
			value := int(limitationCount.Int32)
			item.Coverage.LimitationCount = &value
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var next *listPosition
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		next = &listPosition{UpdatedAt: last.CreatedAt, ID: last.CheckID}
	}
	return items, next, nil
}

func (s *postgresStore) getDeepCheck(ctx context.Context, unitID, ownerID, taskID, checkID string) (storedDeepCheck, error) {
	var check storedDeepCheck
	var inputDigest, resultDigest []byte
	var coverageText, conclusionsText, issuesText, encryption string
	var coverageCipher, conclusionsCipher, issuesCipher []byte
	err := s.pool.QueryRow(ctx, `SELECT id::text, task_id::text, revision, object_index, resource_version, input_digest, result_digest, status, COALESCE(coverage::text,''), COALESCE(conclusions::text,''), COALESCE(issues::text,''), created_at, encryption, coverage_ciphertext, conclusions_ciphertext, issues_ciphertext
		FROM filing_task_deep_checks WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`, checkID, taskID, unitID, ownerID).Scan(
		&check.ID, &check.TaskID, &check.Revision, &check.ObjectIndex, &check.ResourceVersion, &inputDigest, &resultDigest, &check.Result.Status,
		&coverageText, &conclusionsText, &issuesText, &check.CreatedAt, &encryption, &coverageCipher, &conclusionsCipher, &issuesCipher)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedDeepCheck{}, errNotFound
	}
	if err != nil {
		return storedDeepCheck{}, err
	}
	coveragePlain, err := s.decryptStoredField(deepCheckFieldScope(check.TaskID, check.Revision, check.ID, "coverage"), []byte(coverageText), coverageCipher, encryption)
	if err != nil {
		return storedDeepCheck{}, errFilingDecryption
	}
	conclusionsPlain, err := s.decryptStoredField(deepCheckFieldScope(check.TaskID, check.Revision, check.ID, "conclusions"), []byte(conclusionsText), conclusionsCipher, encryption)
	if err != nil {
		return storedDeepCheck{}, errFilingDecryption
	}
	issuesPlain, err := s.decryptStoredField(deepCheckFieldScope(check.TaskID, check.Revision, check.ID, "issues"), []byte(issuesText), issuesCipher, encryption)
	if err != nil {
		return storedDeepCheck{}, errFilingDecryption
	}
	coverageText, conclusionsText, issuesText = string(coveragePlain), string(conclusionsPlain), string(issuesPlain)
	if err := json.Unmarshal([]byte(coverageText), &check.Result.Coverage); err != nil {
		return storedDeepCheck{}, err
	}
	if err := json.Unmarshal([]byte(conclusionsText), &check.Result.Conclusions); err != nil {
		return storedDeepCheck{}, err
	}
	if err := json.Unmarshal([]byte(issuesText), &check.Result.Issues); err != nil {
		return storedDeepCheck{}, err
	}
	if check.Result.Coverage.Gaps == nil {
		check.Result.Coverage.Gaps = []deepCheckGap{}
	}
	if check.Result.Coverage.Limitations == nil {
		check.Result.Coverage.Limitations = []string{}
	}
	if check.Result.Conclusions == nil {
		check.Result.Conclusions = []deepCheckConclusion{}
	}
	if check.Result.Issues == nil {
		check.Result.Issues = []deepCheckIssue{}
	}
	check.InputDigest = digestHex(inputDigest)
	check.ResultDigest = digestHex(resultDigest)
	return check, nil
}
