-- 异步深度自查持久作业。仅保存固定任务修订/对象/资源版本等定位元数据与安全状态/错误码，不保存草稿正文、生成ZIP、审核原文/证据、提示词或模型过程。
CREATE TABLE filing_task_deep_check_jobs (
    id uuid PRIMARY KEY,
    task_id uuid NOT NULL,
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    object_index integer NOT NULL CHECK (object_index >= 0),
    resource_version text NOT NULL CHECK (char_length(resource_version) BETWEEN 1 AND 128 AND resource_version !~ '[[:cntrl:]]'),
    status text NOT NULL CHECK (status IN ('queued','running','succeeded','failed','cancelled')),
    cancel_requested boolean NOT NULL DEFAULT false,
    check_id uuid,
    error_code text,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 16),
    claim_token uuid,
    lease_expires_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    started_at timestamptz,
    finished_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT filing_task_deep_check_jobs_owner_fk FOREIGN KEY (task_id, unit_id, owner_user_id)
        REFERENCES filing_tasks(id, unit_id, owner_user_id),
    CONSTRAINT filing_task_deep_check_jobs_revision_fk FOREIGN KEY (task_id, revision)
        REFERENCES filing_task_revisions(task_id, revision),
    CONSTRAINT filing_task_deep_check_jobs_check_fk FOREIGN KEY (check_id, task_id, unit_id, owner_user_id)
        REFERENCES filing_task_deep_checks(id, task_id, unit_id, owner_user_id),
    CONSTRAINT filing_task_deep_check_jobs_terminal_shape CHECK (
        (status='queued' AND check_id IS NULL AND error_code IS NULL AND finished_at IS NULL AND lease_expires_at IS NULL AND claim_token IS NULL)
        OR (status='running' AND check_id IS NULL AND error_code IS NULL AND finished_at IS NULL AND lease_expires_at IS NOT NULL AND claim_token IS NOT NULL)
        OR (status='succeeded' AND check_id IS NOT NULL AND error_code IS NULL AND finished_at IS NOT NULL AND lease_expires_at IS NULL AND claim_token IS NULL AND cancel_requested=false)
        OR (status='failed' AND check_id IS NULL AND error_code IS NOT NULL AND finished_at IS NOT NULL AND lease_expires_at IS NULL AND claim_token IS NULL)
        OR (status='cancelled' AND check_id IS NULL AND error_code IS NULL AND finished_at IS NOT NULL AND lease_expires_at IS NULL AND claim_token IS NULL)
    ),
    CONSTRAINT filing_task_deep_check_jobs_error_code_shape CHECK (error_code IS NULL OR error_code ~ '^[a-z][a-z0-9_]{0,47}$')
);
-- 同一任务/固定修订/对象最多一个queued或running作业；终态释放唯一槽位，允许后续重试。
CREATE UNIQUE INDEX filing_task_deep_check_jobs_active_unique ON filing_task_deep_check_jobs(task_id, revision, object_index) WHERE status IN ('queued','running');
CREATE INDEX filing_task_deep_check_jobs_claim ON filing_task_deep_check_jobs(status, created_at, id) WHERE status='queued';
CREATE INDEX filing_task_deep_check_jobs_lease ON filing_task_deep_check_jobs(lease_expires_at) WHERE status='running';
CREATE INDEX filing_task_deep_check_jobs_task_recent ON filing_task_deep_check_jobs(task_id, created_at DESC, id DESC);
