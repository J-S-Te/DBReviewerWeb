-- 扩展应用层加密到任务标题、修订变更摘要、导入文件名及采纳前/后变更。能力仍由运行时受保护器决定，默认明文行为不变；不改摘要、指纹、配额或归档逻辑。
-- 旧明文行保持原列与默认plaintext。PR508 已加密旧行暂保留其旧字段(change_summary/file_name)供迁移后回填转换；新写入与回填完成后encrypted_v1行旧列必须NULL。

-- 任务标题（任务行encryption仅描述title/title_ciphertext；任务正文仍由修订行独立加密）。
ALTER TABLE filing_tasks ALTER COLUMN title DROP NOT NULL;
ALTER TABLE filing_tasks ADD COLUMN title_ciphertext bytea;
ALTER TABLE filing_tasks ADD COLUMN encryption text NOT NULL DEFAULT 'plaintext';
ALTER TABLE filing_tasks ADD CONSTRAINT filing_tasks_encryption_shape CHECK (
    (encryption = 'plaintext' AND title IS NOT NULL AND char_length(title) BETWEEN 1 AND 200 AND title_ciphertext IS NULL)
    OR (encryption = 'encrypted_v1' AND title IS NULL AND title_ciphertext IS NOT NULL AND octet_length(title_ciphertext) BETWEEN 1 AND 33554432)
);

-- 修订change_summary与既有content共用修订行encryption；允许迁移前已加密旧行的摘要暂时仍为明文，回填必须补齐摘要密文并清空明文。
ALTER TABLE filing_task_revisions ALTER COLUMN change_summary DROP NOT NULL;
ALTER TABLE filing_task_revisions ADD COLUMN change_summary_ciphertext bytea;
ALTER TABLE filing_task_revisions DROP CONSTRAINT filing_task_revisions_encryption_shape;
ALTER TABLE filing_task_revisions ADD CONSTRAINT filing_task_revisions_encryption_shape CHECK (
    (encryption = 'plaintext' AND content IS NOT NULL AND jsonb_typeof(content) = 'object' AND content_ciphertext IS NULL
        AND change_summary IS NOT NULL AND char_length(change_summary) <= 500 AND change_summary_ciphertext IS NULL)
    OR (encryption = 'encrypted_v1' AND content IS NULL AND content_ciphertext IS NOT NULL AND octet_length(content_ciphertext) BETWEEN 1 AND 33554432
        AND ((change_summary IS NULL AND change_summary_ciphertext IS NOT NULL AND octet_length(change_summary_ciphertext) BETWEEN 1 AND 33554432)
             OR (change_summary IS NOT NULL AND char_length(change_summary) <= 500 AND change_summary_ciphertext IS NULL)))
);

-- 导入file_name与既有原件/提取/候选/计数共用导入行encryption；同样兼容迁移前已加密旧行的文件名待回填明文。
ALTER TABLE filing_task_imports ALTER COLUMN file_name DROP NOT NULL;
ALTER TABLE filing_task_imports ADD COLUMN file_name_ciphertext bytea;
ALTER TABLE filing_task_imports DROP CONSTRAINT filing_task_imports_encryption_shape;
ALTER TABLE filing_task_imports ADD CONSTRAINT filing_task_imports_encryption_shape CHECK (
    (encryption = 'plaintext' AND original_bytes IS NOT NULL AND extraction IS NOT NULL AND proposal IS NOT NULL AND counts IS NOT NULL
        AND jsonb_typeof(extraction) = 'object' AND jsonb_typeof(proposal) = 'object' AND jsonb_typeof(counts) = 'object'
        AND (original_plaintext_size IS NULL OR original_plaintext_size = octet_length(original_bytes))
        AND original_bytes_ciphertext IS NULL AND extraction_ciphertext IS NULL AND proposal_ciphertext IS NULL AND counts_ciphertext IS NULL
        AND file_name IS NOT NULL AND char_length(file_name) BETWEEN 1 AND 255 AND file_name_ciphertext IS NULL)
    OR (encryption = 'encrypted_v1' AND original_bytes IS NULL AND extraction IS NULL AND proposal IS NULL AND counts IS NULL
        AND original_plaintext_size IS NOT NULL AND original_plaintext_size BETWEEN 1 AND 20971520
        AND original_bytes_ciphertext IS NOT NULL AND octet_length(original_bytes_ciphertext) BETWEEN 1 AND 33554432
        AND extraction_ciphertext IS NOT NULL AND octet_length(extraction_ciphertext) BETWEEN 1 AND 33554432
        AND proposal_ciphertext IS NOT NULL AND octet_length(proposal_ciphertext) BETWEEN 1 AND 33554432
        AND counts_ciphertext IS NOT NULL AND octet_length(counts_ciphertext) BETWEEN 1 AND 33554432
        AND ((file_name IS NULL AND file_name_ciphertext IS NOT NULL AND octet_length(file_name_ciphertext) BETWEEN 1 AND 33554432)
             OR (file_name IS NOT NULL AND char_length(file_name) BETWEEN 1 AND 255 AND file_name_ciphertext IS NULL)))
);

-- 导入采纳/撤销application的before/after changes独立密文；proposal_ids/重修订号/撤销元数据保持非敏感明文。
ALTER TABLE filing_task_import_applications ALTER COLUMN changes DROP NOT NULL;
ALTER TABLE filing_task_import_applications ADD COLUMN changes_ciphertext bytea;
ALTER TABLE filing_task_import_applications ADD COLUMN encryption text NOT NULL DEFAULT 'plaintext';
ALTER TABLE filing_task_import_applications ADD CONSTRAINT filing_task_import_applications_encryption_shape CHECK (
    (encryption = 'plaintext' AND changes IS NOT NULL AND jsonb_typeof(changes) = 'array' AND jsonb_array_length(changes) > 0 AND changes_ciphertext IS NULL)
    OR (encryption = 'encrypted_v1' AND changes IS NULL AND changes_ciphertext IS NOT NULL AND octet_length(changes_ciphertext) BETWEEN 1 AND 33554432)
);
