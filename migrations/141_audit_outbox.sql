-- 系统审计可靠投递：先落持久 outbox，再以 outbox_id 幂等写入 system_audit_events。
CREATE TABLE audit_outbox (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    payload jsonb NOT NULL,
    last_error text NOT NULL DEFAULT ''
);

CREATE INDEX audit_outbox_due ON audit_outbox(next_attempt_at,id);

ALTER TABLE system_audit_events ADD COLUMN outbox_id bigint;
CREATE UNIQUE INDEX system_audit_events_outbox ON system_audit_events(outbox_id) WHERE outbox_id IS NOT NULL;

-- 新事件仅写入系统审计表。保留已有 access_events 记录和旧版回退时所需的表结构。
