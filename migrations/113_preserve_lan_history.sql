-- 保留原内网批次的耗时和结束标记，重新发起预审时继续随原批次归档。
ALTER TABLE filing_prechecks
    ADD COLUMN IF NOT EXISTS stage_durations_ms jsonb NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS cancelled_at timestamptz;
ALTER TABLE filing_precheck_history
    ADD COLUMN IF NOT EXISTS stage_durations_ms jsonb NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS cancelled_at timestamptz;

-- 保留两套版本已支持的报告形态，包括早期内网允许资料暂缺的机构报告。
ALTER TABLE business_cases
    DROP CONSTRAINT business_cases_submission_profile_check,
    ADD CONSTRAINT business_cases_submission_profile_check CHECK (
        submission_profile='legacy'
        OR (kind='report' AND submission_profile='institution_v2')
        OR (kind='report' AND submission_profile='regulator_import' AND report_implementation_id IS NULL
            AND (status='draft' OR assessment_org<>''))
    ),
    DROP CONSTRAINT business_cases_kind_fields,
    ADD CONSTRAINT business_cases_kind_fields CHECK (
        (kind='filing' AND filing_id IS NULL AND level IN ('1','2','3','4','5')
            AND risk='' AND report_implementation_id IS NULL)
        OR (kind='report' AND filing_id IS NOT NULL AND level='' AND (
            (submission_profile='institution_v2' AND risk IN ('','low','medium','high'))
            OR (risk IN ('low','medium','high')
                AND (number<>'' OR (report_implementation_id IS NULL AND submission_profile<>'regulator_import')))
            OR ((report_implementation_id IS NOT NULL OR (submission_profile='regulator_import' AND status='draft'))
                AND number='' AND risk='')
        ))
    );

CREATE INDEX IF NOT EXISTS business_cases_approved_filing_report_match ON business_cases
    (organization_name COLLATE "C", system_name COLLATE "C")
    WHERE kind='filing' AND status='approved' AND discarded_at IS NULL AND cancelled_at IS NULL;

-- 内网曾给实施报备待办增加一层标签覆盖。保留视图依赖，使用本地版本的来源标签。
DO $$
BEGIN
    IF to_regclass('workflow_before_implementation_single_review') IS NOT NULL THEN
        CREATE OR REPLACE VIEW workflow_tasks AS
        SELECT id,resource,label,system_name,number,status,organization,institution,
               applicant_audience,audience,stage_at,stage_version,window_kind,explicit_deadline,recipient
        FROM workflow_before_implementation_single_review;
    END IF;
END;
$$;
