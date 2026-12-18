-- 草稿专用只读深度自查的一次性归档。仅保存运营者可见的审查覆盖与结论投影，不保存原件、正文、模型内部过程、原始NDJSON、token或正式案件/预审记录。
ALTER TABLE filing_task_audit DROP CONSTRAINT filing_task_audit_action_check;
ALTER TABLE filing_task_audit ADD CONSTRAINT filing_task_audit_action_check
    CHECK (action IN ('create','save','restore','extraction_apply','extraction_undo','deep_check'));
ALTER TABLE filing_task_audit DROP CONSTRAINT filing_task_audit_changed_check;
ALTER TABLE filing_task_audit ADD CONSTRAINT filing_task_audit_changed_check
    CHECK (changed OR action IN ('save','deep_check'));

CREATE TABLE filing_task_deep_checks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id uuid NOT NULL,
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    object_index integer NOT NULL CHECK (object_index >= 0),
    resource_version text NOT NULL CHECK (char_length(resource_version) BETWEEN 1 AND 128),
    input_digest bytea NOT NULL CHECK (octet_length(input_digest) = 32),
    result_digest bytea NOT NULL CHECK (octet_length(result_digest) = 32),
    status text NOT NULL CHECK (status IN ('complete','partial')),
    coverage jsonb NOT NULL CHECK (jsonb_typeof(coverage) = 'object'),
    conclusions jsonb NOT NULL CHECK (jsonb_typeof(conclusions) = 'array'),
    issues jsonb NOT NULL CHECK (jsonb_typeof(issues) = 'array'),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT filing_task_deep_checks_owner_fk FOREIGN KEY (task_id, unit_id, owner_user_id)
        REFERENCES filing_tasks(id, unit_id, owner_user_id),
    CONSTRAINT filing_task_deep_checks_revision_fk FOREIGN KEY (task_id, revision)
        REFERENCES filing_task_revisions(task_id, revision),
    CONSTRAINT filing_task_deep_checks_resource_version_no_control CHECK (resource_version !~ '[[:cntrl:]]'),
    CONSTRAINT filing_task_deep_checks_scope_key UNIQUE (id, task_id, unit_id, owner_user_id)
    , CONSTRAINT filing_task_deep_checks_status_coverage CHECK ((status = 'complete') = (coverage->>'status' = 'complete'))
);
CREATE INDEX filing_task_deep_checks_task_order ON filing_task_deep_checks(task_id, created_at DESC, id DESC);
CREATE INDEX filing_task_deep_checks_owner_order ON filing_task_deep_checks(unit_id, owner_user_id, task_id, created_at DESC, id DESC);
