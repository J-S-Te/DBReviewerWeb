-- 送审清单冻结：仅引用平台助手域已导出的归档与不可变任务修订，保存公开清单快照。
-- 不创建/关联正式案件、预审、提交或受理/签章记录，也不保存正文、文件字节、提示词或审核内部过程。
ALTER TABLE filing_task_audit DROP CONSTRAINT filing_task_audit_action_check;
ALTER TABLE filing_task_audit ADD CONSTRAINT filing_task_audit_action_check
    CHECK (action IN ('create','save','restore','extraction_apply','extraction_undo','deep_check','handoff'));
ALTER TABLE filing_task_audit DROP CONSTRAINT filing_task_audit_changed_check;
ALTER TABLE filing_task_audit ADD CONSTRAINT filing_task_audit_changed_check
    CHECK (changed OR action IN ('save','deep_check','handoff'));

-- 导出归档本已按主键唯一；补齐复合唯一键使清单可用复合外键绑定同归属导出。
ALTER TABLE filing_task_checks ADD CONSTRAINT filing_task_checks_scope_key
    UNIQUE (id, task_id, unit_id, owner_user_id);

CREATE TABLE filing_task_handoffs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id uuid NOT NULL,
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    object_index integer NOT NULL CHECK (object_index >= 0),
    resource_version text NOT NULL CHECK (char_length(resource_version) BETWEEN 1 AND 128),
    export_check_id uuid NOT NULL,
    input_digest bytea NOT NULL CHECK (octet_length(input_digest) = 32),
    result_digest bytea NOT NULL CHECK (octet_length(result_digest) = 32),
    manifest jsonb NOT NULL CHECK (jsonb_typeof(manifest) = 'object'),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT filing_task_handoffs_owner_fk FOREIGN KEY (task_id, unit_id, owner_user_id)
        REFERENCES filing_tasks(id, unit_id, owner_user_id),
    CONSTRAINT filing_task_handoffs_revision_fk FOREIGN KEY (task_id, revision)
        REFERENCES filing_task_revisions(task_id, revision),
    CONSTRAINT filing_task_handoffs_export_scope_fk FOREIGN KEY (export_check_id, task_id, unit_id, owner_user_id)
        REFERENCES filing_task_checks(id, task_id, unit_id, owner_user_id),
    CONSTRAINT filing_task_handoffs_resource_version_no_control CHECK (resource_version !~ '[[:cntrl:]]'),
    CONSTRAINT filing_task_handoffs_scope_key UNIQUE (id, task_id, unit_id, owner_user_id)
    , CONSTRAINT filing_task_handoffs_manifest_digest_shape CHECK (manifest->>'contractVersion' = 'handoff.v1' AND manifest->'export'->>'checkId' = export_check_id::text)
);
CREATE INDEX filing_task_handoffs_task_order ON filing_task_handoffs(task_id, created_at DESC, id DESC);
CREATE INDEX filing_task_handoffs_export_scope ON filing_task_handoffs(export_check_id, task_id, unit_id, owner_user_id);
