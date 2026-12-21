-- 任务版本的规则预检与导出版本留痕。只存元数据、规则结果和跳过项，不存草稿原文、提示词或 ZIP。
CREATE TABLE filing_task_checks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id uuid NOT NULL,
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    object_index integer NOT NULL CHECK (object_index >= 0),
    kind text NOT NULL CHECK (kind IN ('preflight','export')),
    resource_version text NOT NULL CHECK (char_length(resource_version) BETWEEN 1 AND 128),
    input_digest bytea NOT NULL CHECK (octet_length(input_digest) = 32),
    result_digest bytea NOT NULL CHECK (octet_length(result_digest) = 32),
    report jsonb,
    skip_items jsonb NOT NULL DEFAULT '[]'::jsonb,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT filing_task_checks_owner_fk FOREIGN KEY (task_id, unit_id, owner_user_id)
        REFERENCES filing_tasks(id, unit_id, owner_user_id),
    CONSTRAINT filing_task_checks_revision_fk FOREIGN KEY (task_id, revision)
        REFERENCES filing_task_revisions(task_id, revision),
    CONSTRAINT filing_task_checks_kind_shape CHECK (
        (kind = 'preflight' AND report IS NOT NULL AND jsonb_typeof(report) = 'object' AND skip_items = '[]'::jsonb)
        OR (kind = 'export' AND report IS NULL AND jsonb_typeof(skip_items) = 'array')
    )
);
CREATE INDEX filing_task_checks_task_order ON filing_task_checks(task_id, created_at DESC, id DESC);
CREATE INDEX filing_task_checks_preflight_lookup ON filing_task_checks(task_id, revision, object_index, resource_version, created_at DESC, id DESC)
    WHERE kind = 'preflight';
