-- 下列内网迁移已执行相同的预审 DDL，迁移 113 补齐分叉的测评报告约束。
-- 采纳旧记录后保留原文件名，两个历史分支都继续以追加方式升级。
WITH aliases(required_name, recorded_name) AS (
    VALUES
        ('100_filing_precheck_coverage.sql', '106_filing_precheck_coverage.sql'),
        ('101_filing_precheck_issues.sql', '107_filing_precheck_issues.sql'),
        ('104_filing_precheck_industry.sql', '108_filing_precheck_industry.sql'),
        ('102_matched_report_submission.sql', '104_optional_institution_report_details.sql'),
        ('102_matched_report_submission.sql', '105_regulator_report_import.sql'),
        ('103_regulator_report_import.sql', '104_optional_institution_report_details.sql'),
        ('103_regulator_report_import.sql', '105_regulator_report_import.sql')
)
INSERT INTO schema_migrations(name)
SELECT DISTINCT a.required_name
FROM aliases a JOIN schema_migrations m ON m.name=a.recorded_name
ON CONFLICT (name) DO NOTHING;
