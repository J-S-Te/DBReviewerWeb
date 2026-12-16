package sysaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"grade-business/internal/access"
)

const auditWriteTimeout = 3 * time.Second
const auditRetentionDays = 365

type eventRecord struct {
	Timestamp    time.Time `json:"timestamp"`
	EventType    string    `json:"event_type"`
	Action       string    `json:"action"`
	ActionLabel  string    `json:"action_label"`
	Outcome      string    `json:"outcome"`
	ActorID      string    `json:"actor_id"`
	ActorName    string    `json:"actor_name"`
	Role         string    `json:"role"`
	CityCode     string    `json:"city_code"`
	District     string    `json:"district"`
	SessionID    string    `json:"session_id"`
	LoginAt      string    `json:"login_at"`
	SourceIP     string    `json:"source_ip"`
	UserAgent    string    `json:"user_agent"`
	BrowserName  string    `json:"browser_name"`
	BrowserVer   string    `json:"browser_version"`
	OSName       string    `json:"os_name"`
	DeviceType   string    `json:"device_type"`
	Method       string    `json:"method"`
	Path         string    `json:"path"`
	RoutePattern string    `json:"route_pattern"`
	StatusCode   int       `json:"status_code"`
	DurationMS   int64     `json:"duration_ms"`
	Target       string    `json:"target"`
	RequestID    string    `json:"request_id"`
}

// outboxOutput 将 AxonOps 输出先写入持久 outbox；插入后同步尝试一次投递，
// 失败的行留给后台 Run 重试，避免单次数据库抖动直接丢审计。
type outboxOutput struct {
	pool *pgxpool.Pool
	wake chan<- struct{}
}

func (o *outboxOutput) Name() string { return "postgres_system_audit_outbox" }
func (o *outboxOutput) Close() error { return nil }

// Write 校验并暂存事件；outbox 已持久化即视为接收成功，投递失败由后台重试。
func (o *outboxOutput) Write(data []byte) error {
	// 必须保留 AxonOps 写出的原始字节（包括结尾换行），HMAC 覆盖的正是这些字节。
	payload := append([]byte(nil), data...)
	if _, _, err := decodeEventRecord(payload); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), auditWriteTimeout)
	defer cancel()
	var id int64
	err := o.pool.QueryRow(ctx, `INSERT INTO audit_outbox(payload,payload_text) VALUES($1::jsonb,$2) RETURNING id`,
		string(payload), string(payload)).Scan(&id)
	if err != nil {
		return fmt.Errorf("写入系统审计 outbox 失败: %w", err)
	}
	if err := deliverOutboxRow(ctx, o.pool, id); err != nil {
		slog.Warn("系统审计事件已暂存，稍后重试", "outbox_id", id, "error_type", fmt.Sprintf("%T", err))
	}
	if o.wake != nil {
		select {
		case o.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

// decodeEventRecord 解析并规范化 AxonOps JSON，返回可用于数据库的时间字段。
func decodeEventRecord(data []byte) (eventRecord, time.Time, error) {
	var event eventRecord
	if err := json.Unmarshal(data, &event); err != nil {
		return eventRecord{}, time.Time{}, fmt.Errorf("解析系统审计事件失败: %w", err)
	}
	loginAt := event.Timestamp
	if event.LoginAt != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, event.LoginAt); err == nil {
			loginAt = parsed
		}
	}
	if loginAt.IsZero() {
		loginAt = time.Now()
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = loginAt
	}
	return event, loginAt, nil
}

const insertAuditSQL = `INSERT INTO system_audit_events(
	occurred_at,event_type,action,action_label,outcome,actor_id,actor_name,role_code,
	city_code,district,session_id,login_at,source_ip,user_agent,browser_name,browser_version,
	os_name,device_type,method,path,route_pattern,status_code,duration_ms,target,request_id,payload,payload_text,outbox_id)
	VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,$7,$8,$9,$10,NULLIF($11,'')::uuid,$12,
	$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26::jsonb,$27,$28)
	ON CONFLICT (outbox_id) WHERE outbox_id IS NOT NULL DO NOTHING`

// deliverOutboxRow 在单事务里以 outbox_id 幂等写入最终事件并删除 outbox 行。
func deliverOutboxRow(ctx context.Context, pool *pgxpool.Pool, id int64) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var payload, payloadText []byte
	err = tx.QueryRow(ctx, `SELECT payload,COALESCE(payload_text,'') FROM audit_outbox WHERE id=$1 FOR UPDATE`, id).Scan(&payload, &payloadText)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(payloadText) == 0 {
		// 兼容 142 迁移之前遗留的 outbox 行：无法还原原始 HMAC 字节，但保留事件内容。
		payloadText = payload
	}
	event, loginAt, err := decodeEventRecord(payloadText)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, insertAuditSQL,
		event.Timestamp, event.EventType, event.Action, event.ActionLabel, event.Outcome,
		event.ActorID, event.ActorName, event.Role, event.CityCode, event.District, event.SessionID,
		loginAt, event.SourceIP, event.UserAgent, event.BrowserName, event.BrowserVer, event.OSName,
		event.DeviceType, event.Method, event.Path, event.RoutePattern, event.StatusCode,
		event.DurationMS, event.Target, event.RequestID, string(payload), string(payloadText), id)
	if err != nil {
		return fmt.Errorf("写入系统审计事件失败: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM audit_outbox WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Run 定期重试 outbox 并清理超过保留期的审计事件；进程退出时由 ctx 取消。
func (s *Service) Run(ctx context.Context) {
	if s == nil || s.pool == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	lastCleanup := time.Time{}
	lastBacklogCheck := time.Time{}
	for {
		if time.Since(lastCleanup) >= 24*time.Hour {
			if err := s.purgeExpired(ctx); err != nil && !errors.Is(err, context.Canceled) {
				slog.Warn("系统审计保留期清理失败", "error_type", fmt.Sprintf("%T", err))
			}
			if err := access.PurgeExpiredSessions(ctx, s.pool); err != nil && !errors.Is(err, context.Canceled) {
				slog.Warn("失效会话保留期清理失败", "error_type", fmt.Sprintf("%T", err))
			}
			lastCleanup = time.Now()
		}
		s.drainDue(ctx)
		if time.Since(lastBacklogCheck) >= time.Minute {
			s.warnBacklog(ctx)
			lastBacklogCheck = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

// drainDue 逐条处理到期的 outbox；失败按次数退避，保留到下一次重试。
func (s *Service) drainDue(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		attemptCtx, cancel := context.WithTimeout(ctx, auditWriteTimeout)
		var id int64
		err := s.pool.QueryRow(attemptCtx, `SELECT id FROM audit_outbox
			WHERE next_attempt_at<=clock_timestamp() ORDER BY id LIMIT 1`).Scan(&id)
		cancel()
		if errors.Is(err, pgx.ErrNoRows) {
			return
		}
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				slog.Warn("系统审计 outbox 查询失败", "error_type", fmt.Sprintf("%T", err))
			}
			return
		}
		attemptCtx, cancel = context.WithTimeout(ctx, auditWriteTimeout)
		err = deliverOutboxRow(attemptCtx, s.pool, id)
		cancel()
		if err == nil {
			continue
		}
		failCtx, cancelFail := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		_, markErr := s.pool.Exec(failCtx, `UPDATE audit_outbox SET attempts=attempts+1,last_error=left($2,500),
			next_attempt_at=clock_timestamp()+make_interval(secs => LEAST(3600, 5 * (attempts + 1)))
			WHERE id=$1`, id, err.Error())
		cancelFail()
		if markErr != nil {
			slog.Warn("系统审计 outbox 退避失败", "outbox_id", id, "error_type", fmt.Sprintf("%T", markErr))
		}
	}
}

// purgeExpired 按系统审计 365 天保留期清理事件。
func (s *Service) purgeExpired(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, fmt.Sprintf(`DELETE FROM system_audit_events
		WHERE occurred_at < clock_timestamp()-make_interval(days => %d)`, auditRetentionDays))
	return err
}

const auditBacklogAge = time.Minute
const auditBacklogCount = 100

// warnBacklog 按一分钟周期检查待投递审计积压；超过阈值时写 Error 日志供值班告警检索。
// 参数 ctx 为服务生命周期上下文。
func (s *Service) warnBacklog(ctx context.Context) {
	lifecycle := ctx
	ctx, cancel := context.WithTimeout(lifecycle, auditWriteTimeout)
	defer cancel()
	var pending int64
	var oldestSeconds float64
	err := s.pool.QueryRow(ctx, `SELECT count(*),
		COALESCE(EXTRACT(EPOCH FROM clock_timestamp()-min(created_at)),0)::float8 FROM audit_outbox`).
		Scan(&pending, &oldestSeconds)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.Warn("系统审计 outbox 积压检查失败", "error_type", fmt.Sprintf("%T", err))
		}
		return
	}
	if pending >= auditBacklogCount || pending > 0 && oldestSeconds >= auditBacklogAge.Seconds() {
		slog.Error("系统审计 outbox 积压", "pending", pending, "oldest_seconds", oldestSeconds,
			"threshold_count", auditBacklogCount, "threshold_age_seconds", auditBacklogAge.Seconds())
	}
}
