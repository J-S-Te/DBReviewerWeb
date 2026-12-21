-- 只记录所选正式材料的标识、版本和服务端选择时间。旧上传记录保持 NULL。
-- 成功时将不可变来源随原件原子归档，避免清理终态作业后丢失采纳依据。
CREATE DOMAIN filing_import_source AS jsonb CHECK (
    VALUE IS NULL OR (
        jsonb_typeof(VALUE)='object'
        AND VALUE ?& ARRAY['filingId','materialRevision','attachmentId','selectedAt']
        AND VALUE - ARRAY['filingId','materialRevision','attachmentId','selectedAt'] = '{}'::jsonb
        AND jsonb_typeof(VALUE->'filingId')='string'
        AND jsonb_typeof(VALUE->'attachmentId')='string'
        AND jsonb_typeof(VALUE->'materialRevision')='number'
        AND jsonb_typeof(VALUE->'selectedAt')='string'
        AND (VALUE->>'filingId')::uuid IS NOT NULL
        AND (VALUE->>'attachmentId')::uuid IS NOT NULL
        AND (VALUE->>'materialRevision')::bigint >= 0
        AND isfinite((VALUE->>'selectedAt')::timestamptz)
    )
);
ALTER TABLE filing_task_import_jobs ADD COLUMN history_source filing_import_source;
ALTER TABLE filing_task_imports ADD COLUMN history_source filing_import_source;

-- 选择时间不参与重试去重。自传与每个不同的历史来源分别保留作业及其授权依据。
CREATE UNIQUE INDEX filing_task_import_jobs_active_source_unique
    ON filing_task_import_jobs(task_id,revision,object_index,material_kind,file_digest,
        (COALESCE(history_source - 'selectedAt','{}'::jsonb)))
    WHERE status IN ('queued','running');
DROP INDEX filing_task_import_jobs_active_unique;

-- 限定单件原件的最近一次有效期登记，复核时不扫描全部到期台账。
CREATE INDEX material_expiry_source_latest ON material_expiry_records(source_attachment_id,sequence DESC);
