-- 复核事务只登记结构化的任务。脱敏成功后才允许三件套同时入库。
CREATE TABLE filing_benchmark_samples (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    filing_id uuid NOT NULL REFERENCES business_cases(id) ON DELETE CASCADE,
    job_id uuid NOT NULL,
    material_revision bigint NOT NULL CHECK (material_revision >= 0),
    source_kind text NOT NULL CHECK (source_kind IN ('issue','conclusion')),
    source_key text NOT NULL,
    review_version bigint NOT NULL CHECK (review_version > 0),
    reviewer_id uuid NOT NULL REFERENCES access_accounts(id),
    category text NOT NULL CHECK (category IN ('ai_false_positive','ai_false_negative')),
    rule_id text NOT NULL,
    check_key text NOT NULL DEFAULT '',
    severity text NOT NULL CHECK (severity IN ('defect','attention')),
    requires_model boolean NOT NULL,
    quality boolean NOT NULL,
    evidence_ids text[] NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','processing','ready','failed')),
    attempts integer NOT NULL DEFAULT 0,
    available_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    direct_copy bytea,
    form_copy bytea,
    report_copy bytea,
    expected_json bytea,
    UNIQUE(filing_id, job_id, source_kind, source_key),
    CHECK (CASE WHEN status='ready' THEN
        expected_json IS NOT NULL AND (
            (direct_copy IS NULL AND form_copy IS NOT NULL AND report_copy IS NOT NULL)
            OR (direct_copy IS NOT NULL AND form_copy IS NULL AND report_copy IS NULL)
        )
        ELSE direct_copy IS NULL AND form_copy IS NULL AND report_copy IS NULL AND expected_json IS NULL END)
);
CREATE INDEX filing_benchmark_due ON filing_benchmark_samples(available_at,id)
    WHERE status IN ('pending','processing');
CREATE INDEX filing_benchmark_recent ON filing_benchmark_samples(created_at DESC,id DESC);
