-- 允许 v2 清单使用单字符原始标识，保留旧版判定的长度限制。
ALTER TABLE report_ai_review_decisions
    DROP CONSTRAINT report_ai_review_decisions_item_id_check,
    ADD CONSTRAINT report_ai_review_decisions_item_id_check CHECK (
        char_length(item_id) BETWEEN
            CASE WHEN starts_with(item_id, 'issue:') THEN 7
                 WHEN starts_with(item_id, 'review:') THEN 8
                 ELSE 9 END
            AND 512
    );
