-- 仅为已接管报告审核、已具备会话读取权的测试角色补齐身份核验所用列。
DO $migration$
DECLARE
    reviewer regrole := to_regrole('grade_report_review_test');
BEGIN
    IF current_schema() = 'public' AND reviewer IS NOT NULL
        AND has_table_privilege(reviewer, 'report_ai_review_runs', 'INSERT')
        AND has_table_privilege(reviewer, 'access_sessions', 'SELECT')
        AND has_column_privilege(reviewer, 'access_accounts', 'enabled', 'SELECT') THEN
        GRANT SELECT (valid_until) ON public.access_accounts TO grade_report_review_test;
        GRANT SELECT (institution_id, unit_id) ON public.directory_unit_memberships TO grade_report_review_test;
    END IF;
END
$migration$;
