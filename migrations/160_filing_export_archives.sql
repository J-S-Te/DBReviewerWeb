-- 平台实际生成导出ZIP的不可变归档，按check_id关联同归属导出检查；不保存任务正文、提示词或密钥。
CREATE TABLE filing_task_export_archives (
    check_id uuid PRIMARY KEY,
    task_id uuid NOT NULL,
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    archive_size bigint NOT NULL CHECK (archive_size BETWEEN 1 AND 67108864),
    archive_digest bytea NOT NULL CHECK (octet_length(archive_digest) = 32),
    archive_bytes bytea,
    archive_ciphertext bytea,
    encryption text NOT NULL DEFAULT 'plaintext',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT filing_task_export_archives_check_fk FOREIGN KEY (check_id, task_id, unit_id, owner_user_id)
        REFERENCES filing_task_checks(id, task_id, unit_id, owner_user_id),
    CONSTRAINT filing_task_export_archives_encryption_shape CHECK (
        (encryption = 'plaintext' AND archive_bytes IS NOT NULL AND octet_length(archive_bytes) = archive_size AND archive_ciphertext IS NULL)
        OR (encryption = 'encrypted_v1' AND archive_bytes IS NULL AND archive_ciphertext IS NOT NULL AND octet_length(archive_ciphertext) BETWEEN 1 AND 75497472)
    )
);
CREATE INDEX filing_task_export_archives_task_scope ON filing_task_export_archives(task_id, unit_id, owner_user_id);

-- 归档写入后只能读取；唯一允许的内部转换是回填把plaintext原字节转为encrypted_v1密文，禁止DELETE或任何其他UPDATE/改写元数据。
CREATE FUNCTION filing_task_export_archives_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE'
       AND OLD.encryption = 'plaintext' AND NEW.encryption = 'encrypted_v1'
       AND OLD.archive_bytes IS NOT NULL AND NEW.archive_bytes IS NULL AND NEW.archive_ciphertext IS NOT NULL
       AND NEW.check_id = OLD.check_id AND NEW.task_id = OLD.task_id AND NEW.unit_id = OLD.unit_id AND NEW.owner_user_id = OLD.owner_user_id
       AND NEW.archive_size = OLD.archive_size AND NEW.archive_digest = OLD.archive_digest AND NEW.created_at = OLD.created_at THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'filing export archive is immutable' USING ERRCODE = '55000';
END;
$$;
CREATE TRIGGER filing_task_export_archives_no_update_delete BEFORE UPDATE OR DELETE ON filing_task_export_archives
    FOR EACH ROW EXECUTE FUNCTION filing_task_export_archives_immutable();
