package filingassistant

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// insertRevision 是全部任务修订写路径的唯一入口：明文模式保持旧列，启用保护器时只写带行/修订/字段作用域的信封密文并清空旧列。
func (s *postgresStore) insertRevision(ctx context.Context, tx pgx.Tx, taskID string, revision int64, parent *int64, actor, source, summary string, content []byte, digest []byte, unitID, ownerID string) error {
	if s.protector == nil {
		_, err := tx.Exec(ctx, `INSERT INTO filing_task_revisions
			(task_id, revision, parent_revision, actor, source, change_summary, content, content_digest, unit_id, owner_user_id, encryption, content_ciphertext)
			VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10,'plaintext',NULL)`,
			taskID, revision, parent, actor, source, summary, string(content), digest, unitID, ownerID)
		return err
	}
	ciphertext, err := s.encryptField(revisionContentScope(taskID, revision), content)
	if err != nil {
		return errFilingEncryption
	}
	// 变更摘要与正文同属一个不可变修订但使用不同scope；启用加密时两列都不得保留明文。
	summaryCipher, err := s.encryptField(revisionSummaryScope(taskID, revision), []byte(summary))
	if err != nil {
		return errFilingEncryption
	}
	_, err = tx.Exec(ctx, `INSERT INTO filing_task_revisions
		(task_id, revision, parent_revision, actor, source, change_summary, change_summary_ciphertext, content, content_ciphertext, encryption, content_digest, unit_id, owner_user_id)
		VALUES($1,$2,$3,$4,$5,NULL,$6,NULL,$7,$8,$9,$10,$11)`,
		taskID, revision, parent, actor, source, summaryCipher, ciphertext, encryptionModeEncrypted, digest, unitID, ownerID)
	return err
}

// decryptRevisionContent 仅按任务/修订/字段作用域验证密文并返回完整明文；明文兼容行无需钥匙。
func (s *postgresStore) decryptRevisionContent(taskID string, revision int64, plaintext []byte, ciphertext []byte, encryption string) ([]byte, error) {
	return s.decryptStoredField(revisionContentScope(taskID, revision), plaintext, ciphertext, encryption)
}
