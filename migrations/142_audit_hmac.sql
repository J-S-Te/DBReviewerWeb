-- 审计 HMAC 需要验证原始序列化内容，JSONB 规范化会改变字节；保留原始 JSON 文本。
ALTER TABLE audit_outbox ADD COLUMN payload_text text NOT NULL DEFAULT '';
ALTER TABLE system_audit_events ADD COLUMN payload_text text NOT NULL DEFAULT '';
