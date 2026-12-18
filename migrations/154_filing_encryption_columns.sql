-- 填报助手域应用层信封加密的兼容新增列。默认 plaintext 且旧列保留，不破坏既有读取/回填。
-- 加密写入使用 *_ciphertext，旧明文列置 NULL；privacy.Protector 密文按记录和字段作用域认证。无密钥不在数据库保存或生成。
ALTER TABLE filing_task_revisions ALTER COLUMN content DROP NOT NULL;
ALTER TABLE filing_task_revisions ADD COLUMN content_ciphertext bytea;
ALTER TABLE filing_task_revisions ADD COLUMN encryption text NOT NULL DEFAULT 'plaintext';
ALTER TABLE filing_task_revisions ADD CONSTRAINT filing_task_revisions_encryption_shape CHECK (
    (encryption = 'plaintext' AND content IS NOT NULL AND jsonb_typeof(content) = 'object' AND content_ciphertext IS NULL)
    OR (encryption = 'encrypted_v1' AND content IS NULL AND content_ciphertext IS NOT NULL AND octet_length(content_ciphertext) BETWEEN 1 AND 33554432)
);

ALTER TABLE filing_task_imports ALTER COLUMN original_bytes DROP NOT NULL;
ALTER TABLE filing_task_imports ALTER COLUMN extraction DROP NOT NULL;
ALTER TABLE filing_task_imports ALTER COLUMN proposal DROP NOT NULL;
ALTER TABLE filing_task_imports ALTER COLUMN counts DROP NOT NULL;
ALTER TABLE filing_task_imports ADD COLUMN original_bytes_ciphertext bytea;
ALTER TABLE filing_task_imports ADD COLUMN extraction_ciphertext bytea;
ALTER TABLE filing_task_imports ADD COLUMN proposal_ciphertext bytea;
ALTER TABLE filing_task_imports ADD COLUMN counts_ciphertext bytea;
ALTER TABLE filing_task_imports ADD COLUMN original_plaintext_size integer CHECK (original_plaintext_size IS NULL OR original_plaintext_size BETWEEN 1 AND 20971520);
ALTER TABLE filing_task_imports ADD COLUMN encryption text NOT NULL DEFAULT 'plaintext';
ALTER TABLE filing_task_imports ADD CONSTRAINT filing_task_imports_encryption_shape CHECK (
    (encryption = 'plaintext' AND original_bytes IS NOT NULL AND extraction IS NOT NULL AND proposal IS NOT NULL AND counts IS NOT NULL
        AND jsonb_typeof(extraction) = 'object' AND jsonb_typeof(proposal) = 'object' AND jsonb_typeof(counts) = 'object'
        AND (original_plaintext_size IS NULL OR original_plaintext_size = octet_length(original_bytes))
        AND original_bytes_ciphertext IS NULL AND extraction_ciphertext IS NULL AND proposal_ciphertext IS NULL AND counts_ciphertext IS NULL)
    OR (encryption = 'encrypted_v1' AND original_bytes IS NULL AND extraction IS NULL AND proposal IS NULL AND counts IS NULL
        AND original_plaintext_size IS NOT NULL AND original_plaintext_size BETWEEN 1 AND 20971520
        AND original_bytes_ciphertext IS NOT NULL AND octet_length(original_bytes_ciphertext) BETWEEN 1 AND 33554432
        AND extraction_ciphertext IS NOT NULL AND octet_length(extraction_ciphertext) BETWEEN 1 AND 33554432
        AND proposal_ciphertext IS NOT NULL AND octet_length(proposal_ciphertext) BETWEEN 1 AND 33554432
        AND counts_ciphertext IS NOT NULL AND octet_length(counts_ciphertext) BETWEEN 1 AND 33554432)
);

ALTER TABLE filing_task_deep_checks ALTER COLUMN coverage DROP NOT NULL;
ALTER TABLE filing_task_deep_checks ALTER COLUMN conclusions DROP NOT NULL;
ALTER TABLE filing_task_deep_checks ALTER COLUMN issues DROP NOT NULL;
ALTER TABLE filing_task_deep_checks ADD COLUMN coverage_ciphertext bytea;
ALTER TABLE filing_task_deep_checks ADD COLUMN conclusions_ciphertext bytea;
ALTER TABLE filing_task_deep_checks ADD COLUMN issues_ciphertext bytea;
ALTER TABLE filing_task_deep_checks ADD COLUMN encryption text NOT NULL DEFAULT 'plaintext';
ALTER TABLE filing_task_deep_checks ADD CONSTRAINT filing_task_deep_checks_encryption_shape CHECK (
    (encryption = 'plaintext' AND coverage IS NOT NULL AND conclusions IS NOT NULL AND issues IS NOT NULL
        AND jsonb_typeof(coverage) = 'object' AND jsonb_typeof(conclusions) = 'array' AND jsonb_typeof(issues) = 'array'
        AND coverage_ciphertext IS NULL AND conclusions_ciphertext IS NULL AND issues_ciphertext IS NULL)
    OR (encryption = 'encrypted_v1' AND coverage IS NULL AND conclusions IS NULL AND issues IS NULL
        AND coverage_ciphertext IS NOT NULL AND octet_length(coverage_ciphertext) BETWEEN 1 AND 33554432
        AND conclusions_ciphertext IS NOT NULL AND octet_length(conclusions_ciphertext) BETWEEN 1 AND 33554432
        AND issues_ciphertext IS NOT NULL AND octet_length(issues_ciphertext) BETWEEN 1 AND 33554432)
);

ALTER TABLE filing_task_handoffs ALTER COLUMN manifest DROP NOT NULL;
ALTER TABLE filing_task_handoffs ADD COLUMN manifest_ciphertext bytea;
ALTER TABLE filing_task_handoffs ADD COLUMN encryption text NOT NULL DEFAULT 'plaintext';
ALTER TABLE filing_task_handoffs ADD CONSTRAINT filing_task_handoffs_encryption_shape CHECK (
    (encryption = 'plaintext' AND manifest IS NOT NULL AND jsonb_typeof(manifest) = 'object' AND manifest_ciphertext IS NULL)
    OR (encryption = 'encrypted_v1' AND manifest IS NULL AND manifest_ciphertext IS NOT NULL AND octet_length(manifest_ciphertext) BETWEEN 1 AND 33554432)
);

CREATE INDEX filing_task_revisions_plaintext_backfill ON filing_task_revisions(task_id, revision) WHERE encryption = 'plaintext';
CREATE INDEX filing_task_imports_plaintext_backfill ON filing_task_imports(id) WHERE encryption = 'plaintext';
CREATE INDEX filing_task_deep_checks_plaintext_backfill ON filing_task_deep_checks(id) WHERE encryption = 'plaintext';
CREATE INDEX filing_task_handoffs_plaintext_backfill ON filing_task_handoffs(id) WHERE encryption = 'plaintext';
