-- 任务版本内的原件取证、候选映射和采纳/撤销批次。原件只随明确归属存储，正常查询不返回原始字节。
ALTER TABLE filing_task_requests DROP CONSTRAINT filing_task_requests_action_check;
ALTER TABLE filing_task_requests ADD CONSTRAINT filing_task_requests_action_check
    CHECK (action IN ('create','save','restore','extraction_apply','extraction_undo'));
ALTER TABLE filing_task_audit DROP CONSTRAINT filing_task_audit_action_check;
ALTER TABLE filing_task_audit ADD CONSTRAINT filing_task_audit_action_check
    CHECK (action IN ('create','save','restore','extraction_apply','extraction_undo'));

CREATE TABLE filing_task_imports (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id uuid NOT NULL,
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    object_index integer NOT NULL CHECK (object_index >= 0),
    material_kind text NOT NULL CHECK (material_kind IN ('filing_form','classification_report')),
    file_name text NOT NULL CHECK (char_length(file_name) BETWEEN 1 AND 255),
    file_digest bytea NOT NULL CHECK (octet_length(file_digest) = 32),
    original_bytes bytea NOT NULL CHECK (octet_length(original_bytes) BETWEEN 1 AND 20971520),
    extraction_status text NOT NULL CHECK (extraction_status IN ('extracted','partial','ambiguous','unsupported','failed')),
    extraction jsonb NOT NULL CHECK (jsonb_typeof(extraction) = 'object'),
    proposal jsonb NOT NULL CHECK (jsonb_typeof(proposal) = 'object'),
    counts jsonb NOT NULL CHECK (jsonb_typeof(counts) = 'object'),
    resource_version text NOT NULL CHECK (char_length(resource_version) BETWEEN 1 AND 128),
    guide_version text NOT NULL CHECK (char_length(guide_version) BETWEEN 1 AND 256),
    mapping_version text NOT NULL CHECK (char_length(mapping_version) BETWEEN 1 AND 256),
    reviewer_revision text NOT NULL DEFAULT '' CHECK (char_length(reviewer_revision) <= 256),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT filing_task_imports_owner_key UNIQUE (id, task_id, unit_id, owner_user_id),
    CONSTRAINT filing_task_imports_task_fk FOREIGN KEY (task_id, unit_id, owner_user_id)
        REFERENCES filing_tasks(id, unit_id, owner_user_id),
    CONSTRAINT filing_task_imports_revision_fk FOREIGN KEY (task_id, revision)
        REFERENCES filing_task_revisions(task_id, revision)
);
CREATE INDEX filing_task_imports_task_order ON filing_task_imports(task_id, created_at DESC, id DESC);

CREATE TABLE filing_task_import_applications (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    import_id uuid NOT NULL,
    task_id uuid NOT NULL,
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    actor_user_id uuid NOT NULL,
    operation_id text NOT NULL CHECK (operation_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$'),
    proposal_ids jsonb NOT NULL CHECK (jsonb_typeof(proposal_ids) = 'array' AND jsonb_array_length(proposal_ids) > 0),
    changes jsonb NOT NULL CHECK (jsonb_typeof(changes) = 'array' AND jsonb_array_length(changes) > 0),
    before_revision bigint NOT NULL CHECK (before_revision > 0),
    result_revision bigint NOT NULL CHECK (result_revision > before_revision),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    undone_at timestamptz,
    undone_by_revision bigint CHECK (undone_by_revision > 0),
    undone_by_actor uuid,
    undone_operation_id text CHECK (undone_operation_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$'),
    CONSTRAINT filing_task_import_applications_owner_fk FOREIGN KEY (import_id, task_id, unit_id, owner_user_id)
        REFERENCES filing_task_imports(id, task_id, unit_id, owner_user_id),
    CONSTRAINT filing_task_import_applications_result_fk FOREIGN KEY (task_id, result_revision)
        REFERENCES filing_task_revisions(task_id, revision),
    CONSTRAINT filing_task_import_applications_undo_shape CHECK (
        (undone_at IS NULL AND undone_by_revision IS NULL AND undone_by_actor IS NULL AND undone_operation_id IS NULL)
        OR (undone_at IS NOT NULL AND undone_by_revision IS NOT NULL AND undone_by_actor IS NOT NULL AND undone_operation_id IS NOT NULL)
    )
);
CREATE INDEX filing_task_import_applications_active ON filing_task_import_applications(import_id, created_at DESC, id DESC)
    WHERE undone_at IS NULL;
