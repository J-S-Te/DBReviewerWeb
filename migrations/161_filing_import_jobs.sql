-- 异步审核取证/映射导入作业：活动作业暂存原件（可选应用层加密）并占用导入配额；成功与导入归档同事务，终态清除暂存原件。不存上游原文/提示词/模型内容。
CREATE TABLE filing_task_import_jobs (
    id uuid PRIMARY KEY,
    task_id uuid NOT NULL,
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    object_index integer NOT NULL CHECK (object_index BETWEEN 0 AND 1000000),
    resource_version text NOT NULL CHECK (char_length(resource_version) BETWEEN 1 AND 128 AND resource_version !~ '[[:cntrl:]]'),
    material_kind text NOT NULL CHECK (material_kind IN ('filing_form','classification_report')),
    file_name text,
    file_name_ciphertext bytea,
    file_digest bytea NOT NULL CHECK (octet_length(file_digest)=32),
    original_plaintext_size bigint NOT NULL CHECK (original_plaintext_size BETWEEN 0 AND 20971520),
    original_bytes bytea,
    original_bytes_ciphertext bytea,
    encryption text NOT NULL DEFAULT 'plaintext' CHECK (encryption IN ('plaintext','encrypted_v1')),
    status text NOT NULL CHECK (status IN ('queued','running','succeeded','failed','cancelled')),
    cancel_requested boolean NOT NULL DEFAULT false,
    import_id uuid,
    error_code text,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 16),
    claim_token uuid,
    lease_expires_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    started_at timestamptz,
    finished_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT filing_task_import_jobs_owner_fk FOREIGN KEY (task_id,unit_id,owner_user_id) REFERENCES filing_tasks(id,unit_id,owner_user_id),
    CONSTRAINT filing_task_import_jobs_revision_fk FOREIGN KEY (task_id,revision) REFERENCES filing_task_revisions(task_id,revision),
    CONSTRAINT filing_task_import_jobs_import_fk FOREIGN KEY (import_id,task_id,unit_id,owner_user_id) REFERENCES filing_task_imports(id,task_id,unit_id,owner_user_id),
    CONSTRAINT filing_task_import_jobs_error_shape CHECK (error_code IS NULL OR error_code ~ '^[a-z][a-z0-9_]{0,47}$'),
    CONSTRAINT filing_task_import_jobs_file_name_shape CHECK ((encryption='plaintext' AND file_name IS NOT NULL AND file_name_ciphertext IS NULL) OR (encryption='encrypted_v1' AND file_name IS NULL AND file_name_ciphertext IS NOT NULL)),
    CONSTRAINT filing_task_import_jobs_original_shape CHECK (
        (status IN ('queued','running') AND original_plaintext_size BETWEEN 1 AND 20971520 AND (
            (encryption='plaintext' AND original_bytes IS NOT NULL AND octet_length(original_bytes)=original_plaintext_size AND original_bytes_ciphertext IS NULL)
            OR (encryption='encrypted_v1' AND original_bytes IS NULL AND original_bytes_ciphertext IS NOT NULL AND octet_length(original_bytes_ciphertext) BETWEEN 1 AND 33554432)
        )) OR (status IN ('succeeded','failed','cancelled') AND original_plaintext_size=0 AND original_bytes IS NULL AND original_bytes_ciphertext IS NULL)
    ),
    CONSTRAINT filing_task_import_jobs_terminal_shape CHECK (
        (status='queued' AND import_id IS NULL AND error_code IS NULL AND finished_at IS NULL AND lease_expires_at IS NULL AND claim_token IS NULL)
        OR (status='running' AND import_id IS NULL AND error_code IS NULL AND finished_at IS NULL AND lease_expires_at IS NOT NULL AND claim_token IS NOT NULL)
        OR (status='succeeded' AND import_id IS NOT NULL AND error_code IS NULL AND cancel_requested=false AND finished_at IS NOT NULL AND lease_expires_at IS NULL AND claim_token IS NULL)
        OR (status='failed' AND import_id IS NULL AND error_code IS NOT NULL AND finished_at IS NOT NULL AND lease_expires_at IS NULL AND claim_token IS NULL)
        OR (status='cancelled' AND import_id IS NULL AND error_code IS NULL AND finished_at IS NOT NULL AND lease_expires_at IS NULL AND claim_token IS NULL)
    )
);
-- 同任务固定修订/对象/材料/准确文件SHA-256仅一个活跃作业；重复上传返回已有活跃作业，不同摘要不误复用。终态释放后可重试。
CREATE UNIQUE INDEX filing_task_import_jobs_active_unique ON filing_task_import_jobs(task_id,revision,object_index,material_kind,file_digest) WHERE status IN ('queued','running');
CREATE INDEX filing_task_import_jobs_claim ON filing_task_import_jobs(status,created_at,id) WHERE status='queued';
CREATE INDEX filing_task_import_jobs_lease ON filing_task_import_jobs(lease_expires_at) WHERE status='running';
CREATE INDEX filing_task_import_jobs_task_recent ON filing_task_import_jobs(task_id,created_at DESC,id DESC);
CREATE INDEX filing_task_import_jobs_active_quota ON filing_task_import_jobs(task_id,unit_id,owner_user_id) WHERE status IN ('queued','running');
