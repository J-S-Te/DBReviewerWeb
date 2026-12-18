-- 平台填报任务、不可变修订、幂等回执和最小审计。
-- 仅为新增助手域表；不改既有业务表，不创建跨业务外键，也不依赖 pgcrypto。
CREATE TABLE filing_tasks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    current_revision bigint NOT NULL DEFAULT 1 CHECK (current_revision > 0),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','archived')),
    resource_version text NOT NULL CHECK (char_length(resource_version) BETWEEN 1 AND 128),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT filing_tasks_ownership_key UNIQUE (id, unit_id, owner_user_id),
    CONSTRAINT filing_tasks_resource_version_no_control CHECK (resource_version !~ '[[:cntrl:]]')
);
CREATE INDEX filing_tasks_owner_page ON filing_tasks(unit_id, owner_user_id, updated_at DESC, id DESC);

CREATE TABLE filing_task_revisions (
    task_id uuid NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    parent_revision bigint CHECK (parent_revision > 0),
    actor uuid NOT NULL,
    source text NOT NULL CHECK (source ~ '^[a-z][a-z0-9_.-]{0,31}$'),
    change_summary text NOT NULL DEFAULT '' CHECK (char_length(change_summary) <= 500),
    content jsonb NOT NULL CHECK (jsonb_typeof(content) = 'object'),
    content_digest bytea NOT NULL CHECK (octet_length(content_digest) = 32),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    PRIMARY KEY (task_id, revision),
    CONSTRAINT filing_task_revisions_owner_fk FOREIGN KEY (task_id, unit_id, owner_user_id)
        REFERENCES filing_tasks(id, unit_id, owner_user_id),
    CONSTRAINT filing_task_revisions_parent_fk FOREIGN KEY (task_id, parent_revision)
        REFERENCES filing_task_revisions(task_id, revision),
    CONSTRAINT filing_task_revisions_root_check CHECK ((revision = 1) = (parent_revision IS NULL))
);

CREATE TABLE filing_task_requests (
    unit_id uuid NOT NULL,
    operator_id uuid NOT NULL,
    operation_id text NOT NULL CHECK (operation_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$'),
    action text NOT NULL CHECK (action IN ('create','save','restore')),
    request_digest bytea NOT NULL CHECK (octet_length(request_digest) = 32),
    task_id uuid NOT NULL,
    result_revision bigint NOT NULL CHECK (result_revision > 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT filing_task_requests_scope_operation_key UNIQUE (unit_id, operator_id, operation_id),
    CONSTRAINT filing_task_requests_owner_fk FOREIGN KEY (task_id, unit_id, operator_id)
        REFERENCES filing_tasks(id, unit_id, owner_user_id),
    CONSTRAINT filing_task_requests_result_fk FOREIGN KEY (task_id, result_revision)
        REFERENCES filing_task_revisions(task_id, revision)
);

CREATE TABLE filing_task_audit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    task_id uuid NOT NULL,
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    actor_user_id uuid NOT NULL,
    action text NOT NULL CHECK (action IN ('create','save','restore')),
    operation_id text NOT NULL,
    base_revision bigint CHECK (base_revision > 0),
    result_revision bigint NOT NULL CHECK (result_revision > 0),
    restore_from_revision bigint CHECK (restore_from_revision > 0),
    changed boolean NOT NULL,
    source text NOT NULL CHECK (source ~ '^[a-z][a-z0-9_.-]{0,31}$'),
    resource_version text NOT NULL CHECK (char_length(resource_version) BETWEEN 1 AND 128),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT filing_task_audit_owner_fk FOREIGN KEY (task_id, unit_id, owner_user_id)
        REFERENCES filing_tasks(id, unit_id, owner_user_id),
    CONSTRAINT filing_task_audit_result_fk FOREIGN KEY (task_id, result_revision)
        REFERENCES filing_task_revisions(task_id, revision),
    CONSTRAINT filing_task_audit_restore_check CHECK ((action = 'restore') = (restore_from_revision IS NOT NULL)),
    CONSTRAINT filing_task_audit_changed_check CHECK (changed OR action = 'save')
);
CREATE INDEX filing_task_audit_task_order ON filing_task_audit(task_id, id DESC);
CREATE INDEX filing_task_audit_scope_time ON filing_task_audit(unit_id, owner_user_id, created_at DESC);
