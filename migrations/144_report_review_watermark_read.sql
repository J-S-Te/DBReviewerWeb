-- 旧测试库已完成审核交接时，只补充渲染水印所需的两列，不创建角色或授予写权限。
DO $migration$
DECLARE
    reviewer regrole := to_regrole('grade_report_review_test');
BEGIN
    IF current_schema() = 'public' AND reviewer IS NOT NULL
        AND has_table_privilege(reviewer, 'report_ai_review_runs', 'INSERT') THEN
        GRANT SELECT (text, version) ON public.screen_watermark_settings TO grade_report_review_test;
    END IF;
END
$migration$;
