-- 辖区取自上传时的监管账号。管理员和旧记录保留 NULL，不能用现任辖区倒推历史归属。
ALTER TABLE report_ai_review_uploads
    ADD COLUMN area_code text CHECK (area_code ~ '^[0-9]{6}$');

CREATE INDEX report_ai_review_upload_area_recent
    ON report_ai_review_uploads (area_code, uploaded_at DESC, id DESC);
CREATE INDEX report_ai_review_upload_recent
    ON report_ai_review_uploads (uploaded_at DESC, id DESC);
