-- 系统操作审计：为登录会话补充稳定标识与登出时间，并记录 AxonOps 审计事件。
ALTER TABLE access_sessions
    ADD COLUMN session_id uuid NOT NULL DEFAULT gen_random_uuid(),
    ADD COLUMN logout_at timestamptz,
    ADD COLUMN logout_reason text NOT NULL DEFAULT '';

CREATE UNIQUE INDEX access_sessions_session_id ON access_sessions(session_id);
CREATE INDEX access_sessions_logout ON access_sessions(logout_at) WHERE logout_at IS NOT NULL;

CREATE TABLE system_audit_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at timestamptz NOT NULL,
    event_type text NOT NULL,
    action text NOT NULL,
    action_label text NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('success','failure','denied')),
    actor_id uuid,
    actor_name text NOT NULL DEFAULT '',
    role_code text NOT NULL DEFAULT '',
    city_code text NOT NULL DEFAULT '',
    district text NOT NULL DEFAULT '',
    session_id uuid,
    login_at timestamptz NOT NULL,
    source_ip text NOT NULL DEFAULT '',
    user_agent text NOT NULL DEFAULT '',
    browser_name text NOT NULL DEFAULT '',
    browser_version text NOT NULL DEFAULT '',
    os_name text NOT NULL DEFAULT '',
    device_type text NOT NULL DEFAULT 'unknown',
    method text NOT NULL DEFAULT '',
    path text NOT NULL DEFAULT '',
    route_pattern text NOT NULL DEFAULT '',
    status_code integer NOT NULL DEFAULT 0,
    duration_ms bigint NOT NULL DEFAULT 0,
    target text NOT NULL DEFAULT '',
    request_id text NOT NULL DEFAULT '',
    payload jsonb NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX system_audit_events_time ON system_audit_events(occurred_at DESC, id DESC);
CREATE INDEX system_audit_events_session ON system_audit_events(session_id) WHERE session_id IS NOT NULL;
CREATE INDEX system_audit_events_actor ON system_audit_events(actor_id) WHERE actor_id IS NOT NULL;
