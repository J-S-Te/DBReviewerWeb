-- 生产批次只引用审核快照，业务审核表不接收标注平台写入。
CREATE TABLE dataset_batches (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK(kind IN ('report','filing')),
    job_id uuid NOT NULL,
    resource_id uuid NOT NULL,
    revision bigint NOT NULL,
    family text NOT NULL,
    origin_key text NOT NULL,
    source_digest text NOT NULL,
    title text NOT NULL,
    partition text NOT NULL CHECK(partition IN ('train','dev','blind')),
    created_by uuid NOT NULL REFERENCES access_accounts(id),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    revoked_at timestamptz,
    revoked_by uuid REFERENCES access_accounts(id),
    UNIQUE(kind,job_id)
);
CREATE INDEX dataset_family ON dataset_batches(family);
CREATE INDEX dataset_origin ON dataset_batches(origin_key);

CREATE TABLE dataset_tasks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id uuid NOT NULL REFERENCES dataset_batches(id),
    item_key text NOT NULL,
    kind text NOT NULL,
    ordinal integer NOT NULL,
    lane text NOT NULL CHECK (lane IN ('verify','expert','supplement','coverage','blind')),
    payload text NOT NULL,
    version integer NOT NULL DEFAULT 0,
    stage text NOT NULL DEFAULT 'open' CHECK(stage IN ('open','second','arbitrate','hold','ready')),
    UNIQUE(batch_id,item_key)
);
CREATE INDEX dataset_lane ON dataset_tasks(batch_id,lane,stage,ordinal);
CREATE INDEX dataset_queue ON dataset_tasks(batch_id,stage,ordinal);
CREATE TABLE dataset_labels (
    task_id uuid NOT NULL REFERENCES dataset_tasks(id),
    version integer NOT NULL,
    actor_id uuid NOT NULL REFERENCES access_accounts(id),
    verdict text NOT NULL,
    reason text NOT NULL,
    notes text NOT NULL,
    selected integer[] NOT NULL,
    approved boolean NOT NULL,
    same_basis boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(task_id,version)
);

CREATE TABLE dataset_releases (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    batch_id uuid NOT NULL REFERENCES dataset_batches(id),
    format text NOT NULL CHECK(format IN ('sft','dpo','gold')),
    digest text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    created_by uuid NOT NULL REFERENCES access_accounts(id),
    UNIQUE(batch_id,format,digest)
);
CREATE TABLE dataset_members (
    release_id uuid NOT NULL REFERENCES dataset_releases(id),
    task_id uuid NOT NULL,
    version integer NOT NULL,
    input_hash text NOT NULL,
    line text NOT NULL,
    PRIMARY KEY(release_id,task_id),
    FOREIGN KEY(task_id,version) REFERENCES dataset_labels(task_id,version)
);
CREATE INDEX dataset_input_hash ON dataset_members(input_hash);

-- 历史归档时 job_id 不改变。只列有完整终态的正式审核批次。
CREATE VIEW dataset_filings AS
    SELECT id,filing_id,revision,created_at,result_sha256,audit_issues,audit_coverage,check_results
      FROM filing_prechecks WHERE status='succeeded' AND cancelled_at IS NULL
    UNION ALL
    SELECT id,filing_id,revision,created_at,result_sha256,audit_issues,audit_coverage,check_results
      FROM filing_precheck_history WHERE status='succeeded' AND cancelled_at IS NULL;
CREATE VIEW dataset_sources AS
    SELECT 'report'::text kind,r.id job_id,coalesce(r.report_id,r.upload_id) resource_id,
       r.material_revision revision,coalesce(c.filing_id::text,'pdf:'||r.source_sha256) family,
       'pdf:'||r.source_sha256 origin_key, r.file_name title,r.created_at,
       coalesce(r.result_sha256,'') source_digest,r.upload_id IS NOT NULL uploaded
    FROM report_ai_review_runs r LEFT JOIN business_cases c ON c.id=r.report_id
    WHERE r.status IN ('COMPLETED','COMPLETED_WITH_GAPS') AND r.result->>'contract'='dbdr-review-v2'
    UNION ALL
    SELECT 'filing',f.id,c.id,f.revision,c.id::text,'filing:'||c.id::text,
        coalesce(nullif(c.system_name,''),c.number),f.created_at,coalesce(f.result_sha256,''),false
    FROM dataset_filings f JOIN business_cases c ON c.id=f.filing_id;
