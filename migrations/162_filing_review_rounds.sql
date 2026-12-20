-- 旧事件保持原状。公开补正项、答复、材料快照与状态流转同事务写入。
ALTER TABLE case_review_events
    ADD COLUMN correction_items jsonb CHECK (correction_items IS NULL OR
        (action = 'return_for_correction' AND jsonb_typeof(correction_items) = 'array'
         AND jsonb_array_length(correction_items) BETWEEN 1 AND 20)),
    ADD COLUMN correction_response jsonb CHECK (correction_response IS NULL OR
        (action = 'submit' AND from_status = 'returned' AND jsonb_typeof(correction_response) = 'object')),
    ADD COLUMN submission_snapshot jsonb CHECK (submission_snapshot IS NULL OR
        (action = 'submit' AND jsonb_typeof(submission_snapshot) = 'object'));

-- 仅在用户选定清单并成功提交正式原件时建立关联，后续轮次仍由原办件唯一定位。
CREATE TABLE filing_handoff_submissions (
    handoff_id uuid PRIMARY KEY REFERENCES filing_task_handoffs(id),
    link_id uuid NOT NULL REFERENCES filing_task_formal_links(id),
    case_id uuid NOT NULL,
    event_version bigint NOT NULL,
    UNIQUE (case_id, event_version),
    FOREIGN KEY (case_id, event_version) REFERENCES case_review_events(case_id,version)
);
