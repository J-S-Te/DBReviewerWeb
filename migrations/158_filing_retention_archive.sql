-- 默认安全保留归档：只增加可逆归档时间，不删除任务、修订、导入、检查、清单或审计。
-- 已有 active 行保持原样且 archived_at 为 NULL；历史若已有 status='archived' 但无时间，用最后任务更新时间作为可审计的归档基准，以便30天恢复窗口可判定。
ALTER TABLE filing_tasks ADD COLUMN archived_at timestamptz;
UPDATE filing_tasks SET archived_at = updated_at WHERE status = 'archived' AND archived_at IS NULL;
ALTER TABLE filing_tasks ADD CONSTRAINT filing_tasks_archived_at_status_check
    CHECK ((status = 'active' AND archived_at IS NULL) OR (status = 'archived' AND archived_at IS NOT NULL));

-- 仅审计新增专用动作，保留全部历史动作/来源；归档不创建修订，result_revision记录当前修订。
ALTER TABLE filing_task_audit DROP CONSTRAINT filing_task_audit_action_check;
ALTER TABLE filing_task_audit ADD CONSTRAINT filing_task_audit_action_check
    CHECK (action IN ('create','save','restore','extraction_apply','extraction_undo','deep_check','handoff','archive','unarchive'));
