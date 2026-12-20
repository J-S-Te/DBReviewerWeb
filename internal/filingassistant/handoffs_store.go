package filingassistant

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// checkHandoffQuota 是冻结前的非权威门禁，只为避免满额时做无效解码/工作；权威检查在归档事务内。
func (s *postgresStore) checkHandoffQuota(ctx context.Context, unitID, ownerID, taskID string) error {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3)`, taskID, unitID, ownerID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errNotFound
	}
	var count int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM filing_task_handoffs WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3`, taskID, unitID, ownerID).Scan(&count); err != nil {
		return err
	}
	if count >= maxHandoffsPerTask {
		return quotaError(quotaDimensionHandoffs, maxHandoffsPerTask)
	}
	return nil
}

// createHandoff 在同一事务锁任务后核对当前修订/资源版本与最新同版同对象导出，再冻结公开清单和写元数据审计。
func (s *postgresStore) createHandoff(ctx context.Context, unitID, ownerID string, command handoffCreateCommand) (storedHandoff, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return storedHandoff{}, err
	}
	defer tx.Rollback(ctx)
	var current int64
	var updatedAt time.Time
	var currentVersion, status string
	err = tx.QueryRow(ctx, `SELECT current_revision, updated_at, resource_version, status FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`,
		command.TaskID, unitID, ownerID).Scan(&current, &updatedAt, &currentVersion, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedHandoff{}, errNotFound
	}
	if err != nil {
		return storedHandoff{}, err
	}
	if err := requireTaskWritable(status); err != nil {
		return storedHandoff{}, err
	}
	if current != command.Revision {
		return storedHandoff{}, &revisionConflict{CurrentRevision: current, UpdatedAt: updatedAt}
	}
	if currentVersion != command.ResourceVersion {
		return storedHandoff{}, errResourceVersionMismatch
	}
	var count int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM filing_task_handoffs WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3`, command.TaskID, unitID, ownerID).Scan(&count); err != nil {
		return storedHandoff{}, err
	}
	if count >= maxHandoffsPerTask {
		return storedHandoff{}, quotaError(quotaDimensionHandoffs, maxHandoffsPerTask)
	}
	// 只选同归属、同修订、同对象、同资源版本的最近成功导出归档；不复用旧版本或预检/深度自查。
	exported, err := scanCheck(tx.QueryRow(ctx, `SELECT `+checkColumns+` FROM filing_task_checks WHERE task_id=$1 AND unit_id=$2 AND owner_user_id=$3 AND revision=$4 AND object_index=$5 AND resource_version=$6 AND kind='export' ORDER BY created_at DESC, id DESC LIMIT 1`,
		command.TaskID, unitID, ownerID, command.Revision, command.ObjectIndex, command.ResourceVersion))
	if errors.Is(err, pgx.ErrNoRows) {
		return storedHandoff{}, errExportRequired
	}
	if err != nil {
		return storedHandoff{}, err
	}
	handoff, err := buildHandoff(command, exported)
	if err != nil {
		return storedHandoff{}, err
	}
	manifestBytes, err := json.Marshal(handoff.Manifest)
	if err != nil {
		return storedHandoff{}, err
	}
	inputDigest, err := decodeDigest(handoff.InputDigest)
	if err != nil {
		return storedHandoff{}, err
	}
	resultDigest, err := decodeDigest(handoff.ResultDigest)
	if err != nil {
		return storedHandoff{}, err
	}
	var createdAt time.Time
	var handoffID string
	if s.protector == nil {
		err = tx.QueryRow(ctx, `INSERT INTO filing_task_handoffs
			(task_id, unit_id, owner_user_id, revision, object_index, resource_version, export_check_id, input_digest, result_digest, manifest, encryption)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11) RETURNING id::text, created_at`,
			command.TaskID, unitID, ownerID, command.Revision, command.ObjectIndex, command.ResourceVersion, exported.ID, inputDigest, resultDigest, string(manifestBytes), encryptionModePlaintext).Scan(&handoffID, &createdAt)
		if err != nil {
			return storedHandoff{}, err
		}
	} else {
		handoffID, err = newUUID()
		if err != nil {
			return storedHandoff{}, errFilingEncryption
		}
		manifestCipher, encErr := s.encryptField(handoffManifestScope(command.TaskID, command.Revision, handoffID), manifestBytes)
		if encErr != nil {
			return storedHandoff{}, errFilingEncryption
		}
		err = tx.QueryRow(ctx, `INSERT INTO filing_task_handoffs
			(id, task_id, unit_id, owner_user_id, revision, object_index, resource_version, export_check_id, input_digest, result_digest, manifest, manifest_ciphertext, encryption)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULL,$11,$12) RETURNING created_at`,
			handoffID, command.TaskID, unitID, ownerID, command.Revision, command.ObjectIndex, command.ResourceVersion, exported.ID, inputDigest, resultDigest, manifestCipher, encryptionModeEncrypted).Scan(&createdAt)
		if err != nil {
			return storedHandoff{}, err
		}
	}
	// 仅元数据审计，不写任务修订、幂等回执或正式办理表。
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_audit
		(task_id, unit_id, owner_user_id, actor_user_id, action, operation_id, base_revision, result_revision, restore_from_revision, changed, source, resource_version)
		VALUES($1,$2,$3,$4,'handoff',$5,$6,$6,NULL,false,'handoff_manifest',$7)`,
		command.TaskID, unitID, ownerID, ownerID, handoffID, command.Revision, command.ResourceVersion); err != nil {
		return storedHandoff{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return storedHandoff{}, err
	}
	handoff.ID, handoff.CreatedAt = handoffID, createdAt
	return handoff, nil
}

// getHandoff 用途 读取当前账号可访问的冻结清单。
// 参数 ctx 为会话，unitID 和 ownerID 为单位及账号，taskID 和 handoffID 定位任务清单。
// 返回值 已解密的清单或归属、存储错误。
func (s *postgresStore) getHandoff(ctx context.Context, unitID, ownerID, taskID, handoffID string) (storedHandoff, error) {
	return s.readHandoff(ctx, s.pool, unitID, ownerID, taskID, handoffID)
}

type handoffReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// readHandoff 用途 在普通读取或原案提交事务内按相同规则读取和解密清单。
// 参数 ctx 是上下文，db 为连接池或事务，unitID、ownerID、taskID、handoffID 为归属与清单主键。
// 返回值 明文快照，归属不符、解密或读取失败时返回错误。
func (s *postgresStore) readHandoff(ctx context.Context, db handoffReader, unitID, ownerID, taskID, handoffID string) (storedHandoff, error) {
	var handoff storedHandoff
	var inputDigest, resultDigest []byte
	var manifestText, encryption string
	var manifestCipher []byte
	err := db.QueryRow(ctx, `SELECT id::text, task_id::text, revision, object_index, resource_version, export_check_id::text, input_digest, result_digest, COALESCE(manifest::text,''), created_at, encryption, manifest_ciphertext
		FROM filing_task_handoffs WHERE id=$1 AND task_id=$2 AND unit_id=$3 AND owner_user_id=$4`, handoffID, taskID, unitID, ownerID).Scan(
		&handoff.ID, &handoff.TaskID, &handoff.Revision, &handoff.ObjectIndex, &handoff.ResourceVersion, &handoff.ExportCheckID, &inputDigest, &resultDigest, &manifestText, &handoff.CreatedAt, &encryption, &manifestCipher)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedHandoff{}, errNotFound
	}
	if err != nil {
		return storedHandoff{}, err
	}
	manifestPlain, err := s.decryptStoredField(handoffManifestScope(handoff.TaskID, handoff.Revision, handoff.ID), []byte(manifestText), manifestCipher, encryption)
	if err != nil {
		return storedHandoff{}, errFilingDecryption
	}
	if err := json.Unmarshal(manifestPlain, &handoff.Manifest); err != nil {
		return storedHandoff{}, errFilingDecryption
	}
	handoff.InputDigest = digestHex(inputDigest)
	handoff.ResultDigest = digestHex(resultDigest)
	return handoff, nil
}
