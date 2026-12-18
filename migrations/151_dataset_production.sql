-- 报告审核成功时一并保存正式契约中的附录 D 投影，供已授权的生产任务取用。
ALTER TABLE report_ai_review_runs ADD COLUMN appendix_d_snapshot jsonb;
ALTER TABLE dataset_batches ADD COLUMN external boolean NOT NULL DEFAULT false;
ALTER TABLE dataset_batches ADD COLUMN bindings text[] NOT NULL DEFAULT '{}';
CREATE INDEX dataset_bound_materials ON dataset_batches USING gin(bindings);
ALTER TABLE dataset_tasks ADD COLUMN group_key text NOT NULL DEFAULT '';
CREATE TABLE dataset_feedback (
    task_id uuid NOT NULL REFERENCES dataset_tasks(id),
    revision bigint NOT NULL,
    decision text NOT NULL,
    remark text NOT NULL,
    recorded_at timestamptz NOT NULL,
    collected_by uuid NOT NULL REFERENCES access_accounts(id),
    PRIMARY KEY(task_id,revision)
);
CREATE TABLE dataset_predictions (
    task_id uuid NOT NULL REFERENCES dataset_tasks(id),
    version integer NOT NULL,
    model text NOT NULL,
    critic text NOT NULL,
    prompt_revision text NOT NULL,
    input_sha256 text NOT NULL,
    opinions text NOT NULL,
    disputed boolean NOT NULL,
    requested_by uuid NOT NULL REFERENCES access_accounts(id),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(task_id,version)
);
