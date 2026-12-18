package filingassistant

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/privacy"
)

const encryptionBackfillBatch = 25

// EncryptionBackfillReport 只报告已提交完成加密的行数，不含记录 ID、明文、密文或钥匙。
type EncryptionBackfillReport struct {
	Revisions  int
	Imports    int
	DeepChecks int
	Handoffs   int
}

type revisionBackfillKey struct {
	taskID   string
	revision int64
}
type idBackfillKey struct{ id string }

// EncryptStoredFilingData 在维护窗口内按批把旧明文行转换为密文行。每批独立事务，加密、回填解密和摘要核对都通过才提交并清空旧明文；任意错误整批回滚。已加密行 SKIP LOCKED 跳过，可重入。
func EncryptStoredFilingData(ctx context.Context, pool *pgxpool.Pool, protector *privacy.Protector) (EncryptionBackfillReport, error) {
	var report EncryptionBackfillReport
	if pool == nil || protector == nil {
		return report, errors.New("填报加密回填需要有效数据库连接与保护器")
	}
	for {
		done, count, err := encryptFilingRevisionBatch(ctx, pool, protector)
		if err != nil {
			return report, fmt.Errorf("加密任务修订批次失败: %w", err)
		}
		report.Revisions += count
		if done {
			break
		}
	}
	for {
		done, count, err := encryptFilingImportBatch(ctx, pool, protector)
		if err != nil {
			return report, fmt.Errorf("加密导入归档批次失败: %w", err)
		}
		report.Imports += count
		if done {
			break
		}
	}
	for {
		done, count, err := encryptFilingDeepCheckBatch(ctx, pool, protector)
		if err != nil {
			return report, fmt.Errorf("加密深度自查批次失败: %w", err)
		}
		report.DeepChecks += count
		if done {
			break
		}
	}
	for {
		done, count, err := encryptFilingHandoffBatch(ctx, pool, protector)
		if err != nil {
			return report, fmt.Errorf("加密送审清单批次失败: %w", err)
		}
		report.Handoffs += count
		if done {
			break
		}
	}
	return report, nil
}

func verifyBackfillRoundTrip(protector *privacy.Protector, scope string, ciphertext, expected []byte) error {
	decoded, err := decryptProtectedBytes(protector, scope, ciphertext)
	if err != nil || !bytes.Equal(decoded, expected) {
		return errors.New("加密回填回读核对失败")
	}
	return nil
}

func encryptFilingRevisionBatch(ctx context.Context, pool *pgxpool.Pool, protector *privacy.Protector) (bool, int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT task_id::text, revision FROM filing_task_revisions WHERE encryption='plaintext' ORDER BY task_id, revision LIMIT $1 FOR UPDATE SKIP LOCKED`, encryptionBackfillBatch)
	if err != nil {
		return false, 0, err
	}
	keys := make([]revisionBackfillKey, 0, encryptionBackfillBatch)
	for rows.Next() {
		var key revisionBackfillKey
		if err := rows.Scan(&key.taskID, &key.revision); err != nil {
			rows.Close()
			return false, 0, err
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, 0, err
	}
	rows.Close()
	if len(keys) == 0 {
		return true, 0, nil
	}
	for _, key := range keys {
		var text string
		var digest []byte
		var mode string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(content::text,''), content_digest, encryption FROM filing_task_revisions WHERE task_id=$1 AND revision=$2 FOR UPDATE`, key.taskID, key.revision).Scan(&text, &digest, &mode); err != nil {
			return false, 0, err
		}
		if mode != encryptionModePlaintext {
			continue
		}
		var content Content
		if err := json.Unmarshal([]byte(text), &content); err != nil {
			return false, 0, err
		}
		canonical, err := json.Marshal(content)
		if err != nil {
			return false, 0, err
		}
		expected := sha256.Sum256(canonical)
		if !bytes.Equal(expected[:], digest) {
			return false, 0, errors.New("任务修订明文摘要核对失败")
		}
		scope := revisionContentScope(key.taskID, key.revision)
		cipher, err := encryptProtectedBytes(protector, scope, canonical)
		if err != nil {
			return false, 0, errFilingEncryption
		}
		if err := verifyBackfillRoundTrip(protector, scope, cipher, canonical); err != nil {
			return false, 0, err
		}
		tag, err := tx.Exec(ctx, `UPDATE filing_task_revisions SET content=NULL, content_ciphertext=$3, encryption=$4 WHERE task_id=$1 AND revision=$2 AND encryption='plaintext'`, key.taskID, key.revision, cipher, encryptionModeEncrypted)
		if err != nil || tag.RowsAffected() != 1 {
			return false, 0, errors.New("任务修订回填更新冲突")
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, 0, err
	}
	return false, len(keys), nil
}

func encryptFilingImportBatch(ctx context.Context, pool *pgxpool.Pool, protector *privacy.Protector) (bool, int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id::text FROM filing_task_imports WHERE encryption='plaintext' ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, encryptionBackfillBatch)
	if err != nil {
		return false, 0, err
	}
	keys := make([]idBackfillKey, 0, encryptionBackfillBatch)
	for rows.Next() {
		var key idBackfillKey
		if err := rows.Scan(&key.id); err != nil {
			rows.Close()
			return false, 0, err
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, 0, err
	}
	rows.Close()
	if len(keys) == 0 {
		return true, 0, nil
	}
	for _, key := range keys {
		var taskID, extractionText, proposalText, countsText, mode string
		var revision int64
		var original, digest []byte
		if err := tx.QueryRow(ctx, `SELECT task_id::text, revision, original_bytes, file_digest, COALESCE(extraction::text,''), COALESCE(proposal::text,''), COALESCE(counts::text,''), encryption FROM filing_task_imports WHERE id=$1 FOR UPDATE`, key.id).Scan(&taskID, &revision, &original, &digest, &extractionText, &proposalText, &countsText, &mode); err != nil {
			return false, 0, err
		}
		if mode != encryptionModePlaintext {
			continue
		}
		digestExpected := sha256.Sum256(original)
		if !bytes.Equal(digestExpected[:], digest) {
			return false, 0, errors.New("导入原件摘要核对失败")
		}
		originalScope := importFieldScope(taskID, revision, key.id, "original_bytes")
		originalCipher, err := encryptProtectedBytes(protector, originalScope, original)
		if err != nil {
			return false, 0, errFilingEncryption
		}
		if err := verifyBackfillRoundTrip(protector, originalScope, originalCipher, original); err != nil {
			return false, 0, err
		}
		fields := []struct {
			name, text string
			cipher     []byte
		}{{"extraction", extractionText, nil}, {"proposal", proposalText, nil}, {"counts", countsText, nil}}
		for index := range fields {
			compact, err := compactProtectedJSON([]byte(fields[index].text))
			if err != nil {
				return false, 0, err
			}
			scope := importFieldScope(taskID, revision, key.id, fields[index].name)
			cipher, err := encryptProtectedBytes(protector, scope, compact)
			if err != nil {
				return false, 0, errFilingEncryption
			}
			if err := verifyBackfillRoundTrip(protector, scope, cipher, compact); err != nil {
				return false, 0, err
			}
			fields[index].cipher = cipher
		}
		tag, err := tx.Exec(ctx, `UPDATE filing_task_imports SET original_bytes=NULL, extraction=NULL, proposal=NULL, counts=NULL, original_plaintext_size=$2, original_bytes_ciphertext=$3, extraction_ciphertext=$4, proposal_ciphertext=$5, counts_ciphertext=$6, encryption=$7 WHERE id=$1 AND encryption='plaintext'`, key.id, len(original), originalCipher, fields[0].cipher, fields[1].cipher, fields[2].cipher, encryptionModeEncrypted)
		if err != nil || tag.RowsAffected() != 1 {
			return false, 0, errors.New("导入归档回填更新冲突")
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, 0, err
	}
	return false, len(keys), nil
}

func encryptFilingDeepCheckBatch(ctx context.Context, pool *pgxpool.Pool, protector *privacy.Protector) (bool, int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id::text FROM filing_task_deep_checks WHERE encryption='plaintext' ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, encryptionBackfillBatch)
	if err != nil {
		return false, 0, err
	}
	keys := make([]idBackfillKey, 0, encryptionBackfillBatch)
	for rows.Next() {
		var key idBackfillKey
		if err := rows.Scan(&key.id); err != nil {
			rows.Close()
			return false, 0, err
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, 0, err
	}
	rows.Close()
	if len(keys) == 0 {
		return true, 0, nil
	}
	for _, key := range keys {
		var taskID, coverageText, conclusionsText, issuesText, status, mode string
		var revision int64
		var resultDigest []byte
		if err := tx.QueryRow(ctx, `SELECT task_id::text, revision, status, result_digest, COALESCE(coverage::text,''), COALESCE(conclusions::text,''), COALESCE(issues::text,''), encryption FROM filing_task_deep_checks WHERE id=$1 FOR UPDATE`, key.id).Scan(&taskID, &revision, &status, &resultDigest, &coverageText, &conclusionsText, &issuesText, &mode); err != nil {
			return false, 0, err
		}
		if mode != encryptionModePlaintext {
			continue
		}
		var result deepCheckResult
		result.Status = status
		if err := json.Unmarshal([]byte(coverageText), &result.Coverage); err != nil {
			return false, 0, err
		}
		if err := json.Unmarshal([]byte(conclusionsText), &result.Conclusions); err != nil {
			return false, 0, err
		}
		if err := json.Unmarshal([]byte(issuesText), &result.Issues); err != nil {
			return false, 0, err
		}
		coverage, err := json.Marshal(result.Coverage)
		if err != nil {
			return false, 0, err
		}
		conclusions, err := json.Marshal(result.Conclusions)
		if err != nil {
			return false, 0, err
		}
		issues, err := json.Marshal(result.Issues)
		if err != nil {
			return false, 0, err
		}
		canonicalResult, err := json.Marshal(result)
		if err != nil {
			return false, 0, err
		}
		checkDigest := sha256.Sum256(canonicalResult)
		if !bytes.Equal(checkDigest[:], resultDigest) {
			return false, 0, errors.New("深度自查明文结果摘要核对失败")
		}
		fields := []struct {
			name          string
			plain, cipher []byte
		}{{"coverage", coverage, nil}, {"conclusions", conclusions, nil}, {"issues", issues, nil}}
		for index := range fields {
			scope := deepCheckFieldScope(taskID, revision, key.id, fields[index].name)
			cipher, err := encryptProtectedBytes(protector, scope, fields[index].plain)
			if err != nil {
				return false, 0, errFilingEncryption
			}
			if err := verifyBackfillRoundTrip(protector, scope, cipher, fields[index].plain); err != nil {
				return false, 0, err
			}
			fields[index].cipher = cipher
		}
		tag, err := tx.Exec(ctx, `UPDATE filing_task_deep_checks SET coverage=NULL, conclusions=NULL, issues=NULL, coverage_ciphertext=$2, conclusions_ciphertext=$3, issues_ciphertext=$4, encryption=$5 WHERE id=$1 AND encryption='plaintext'`, key.id, fields[0].cipher, fields[1].cipher, fields[2].cipher, encryptionModeEncrypted)
		if err != nil || tag.RowsAffected() != 1 {
			return false, 0, errors.New("深度自查回填更新冲突")
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, 0, err
	}
	return false, len(keys), nil
}

func encryptFilingHandoffBatch(ctx context.Context, pool *pgxpool.Pool, protector *privacy.Protector) (bool, int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id::text FROM filing_task_handoffs WHERE encryption='plaintext' ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, encryptionBackfillBatch)
	if err != nil {
		return false, 0, err
	}
	keys := make([]idBackfillKey, 0, encryptionBackfillBatch)
	for rows.Next() {
		var key idBackfillKey
		if err := rows.Scan(&key.id); err != nil {
			rows.Close()
			return false, 0, err
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, 0, err
	}
	rows.Close()
	if len(keys) == 0 {
		return true, 0, nil
	}
	for _, key := range keys {
		var taskID, manifestText, mode string
		var revision int64
		var resultDigest []byte
		if err := tx.QueryRow(ctx, `SELECT task_id::text, revision, COALESCE(manifest::text,''), result_digest, encryption FROM filing_task_handoffs WHERE id=$1 FOR UPDATE`, key.id).Scan(&taskID, &revision, &manifestText, &resultDigest, &mode); err != nil {
			return false, 0, err
		}
		if mode != encryptionModePlaintext {
			continue
		}
		var manifest handoffManifest
		if err := json.Unmarshal([]byte(manifestText), &manifest); err != nil {
			return false, 0, err
		}
		canonical, err := json.Marshal(manifest)
		if err != nil {
			return false, 0, err
		}
		checkDigest := sha256.Sum256(canonical)
		if !bytes.Equal(checkDigest[:], resultDigest) {
			return false, 0, errors.New("送审清单明文摘要核对失败")
		}
		scope := handoffManifestScope(taskID, revision, key.id)
		cipher, err := encryptProtectedBytes(protector, scope, canonical)
		if err != nil {
			return false, 0, errFilingEncryption
		}
		if err := verifyBackfillRoundTrip(protector, scope, cipher, canonical); err != nil {
			return false, 0, err
		}
		tag, err := tx.Exec(ctx, `UPDATE filing_task_handoffs SET manifest=NULL, manifest_ciphertext=$2, encryption=$3 WHERE id=$1 AND encryption='plaintext'`, key.id, cipher, encryptionModeEncrypted)
		if err != nil || tag.RowsAffected() != 1 {
			return false, 0, errors.New("送审清单回填更新冲突")
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, 0, err
	}
	return false, len(keys), nil
}
