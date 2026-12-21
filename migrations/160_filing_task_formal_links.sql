-- 最小正式办件关联骨架：仅将平台任务对象显式关联到同单位正式filing案件，不复制案件正文/审核意见，不改变正式流程、提交轮次或附件版本。
CREATE TABLE filing_task_formal_links (
    id uuid PRIMARY KEY,
    task_id uuid NOT NULL,
    unit_id uuid NOT NULL,
    owner_user_id uuid NOT NULL,
    object_index integer NOT NULL CHECK (object_index BETWEEN 0 AND 1000000),
    filing_id uuid NOT NULL REFERENCES business_cases(id),
    note text NOT NULL DEFAULT '' CHECK (char_length(note) <= 200 AND note !~ '[[:cntrl:]]'),
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT filing_task_formal_links_task_fk FOREIGN KEY (task_id, unit_id, owner_user_id)
        REFERENCES filing_tasks(id, unit_id, owner_user_id),
    CONSTRAINT filing_task_formal_links_task_object_unique UNIQUE (task_id, unit_id, owner_user_id, object_index)
    , CONSTRAINT filing_task_formal_links_created_by_nonzero CHECK (created_by <> '00000000-0000-0000-0000-000000000000'::uuid)
);
-- 一任务一对象只能有一个当前链接；同一正式filing可被多个任务对象显式关联，列表按task+object稳定返回。
CREATE INDEX filing_task_formal_links_task_order ON filing_task_formal_links(task_id, unit_id, owner_user_id, object_index);
CREATE INDEX filing_task_formal_links_filing ON filing_task_formal_links(filing_id);
