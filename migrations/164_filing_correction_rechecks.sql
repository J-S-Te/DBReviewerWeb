-- 已有审核事件无需回填。复审与原案重提原子排队，外部文字授权限一次重提。
ALTER TABLE case_review_events ADD COLUMN authorize_recheck_text boolean NOT NULL DEFAULT false
    CHECK (NOT authorize_recheck_text OR (action='return_for_correction' AND operator_id IS NOT NULL));

CREATE TABLE filing_correction_rechecks (
    filing_id uuid NOT NULL,
    version bigint NOT NULL,
    return_version bigint NOT NULL,
    previous_version bigint,
    revision bigint NOT NULL,
    previous_revision bigint,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','failed','succeeded')),
    recoveries smallint NOT NULL DEFAULT 0,
    requested_by uuid REFERENCES access_accounts(id),
    authorized_by uuid REFERENCES access_accounts(id),
    authorized_at timestamptz,
    attempt integer NOT NULL DEFAULT 0,
    claim_token uuid,
    next_attempt timestamptz NOT NULL DEFAULT clock_timestamp(),
    result jsonb,
    PRIMARY KEY (filing_id,version),
    FOREIGN KEY (filing_id,version) REFERENCES case_review_events(case_id,version) ON DELETE CASCADE,
    FOREIGN KEY (filing_id,return_version) REFERENCES case_review_events(case_id,version),
    FOREIGN KEY (filing_id,previous_version) REFERENCES case_review_events(case_id,version),
    CHECK (previous_version < return_version AND return_version < version),
    CHECK ((authorized_by IS NULL) = (authorized_at IS NULL)),
    CHECK ((status='running') = (claim_token IS NOT NULL)),
    CHECK (result IS NULL OR jsonb_typeof(result)='object')
);
CREATE INDEX filing_rechecks_pending ON filing_correction_rechecks(next_attempt)
    WHERE status IN ('queued','running');

-- 每次重试保留授权人、提交轮次和执行结果，避免重复投递或覆盖旧授权。
CREATE TABLE filing_recheck_attempts (
    filing_id uuid NOT NULL,
    version bigint NOT NULL,
    attempt integer NOT NULL,
    requested_by uuid REFERENCES access_accounts(id),
    authorized_by uuid REFERENCES access_accounts(id),
    authorize_text boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    finished_at timestamptz,
    outcome text CHECK (outcome IN ('succeeded','failed','expired')),
    calls bigint,
    tokens bigint,
    PRIMARY KEY (filing_id,version,attempt),
    FOREIGN KEY (filing_id,version) REFERENCES filing_correction_rechecks(filing_id,version) ON DELETE CASCADE
);
