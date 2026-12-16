package sysaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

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

type postgresOutput struct{ pool *pgxpool.Pool }

func (o *postgresOutput) Name() string { return "postgres_system_audit" }
func (o *postgresOutput) Close() error { return nil }

// Write 解析 AxonOps JSON 输出并落入系统审计事件表。
func (o *postgresOutput) Write(data []byte) error {
	var event eventRecord
	if err := json.Unmarshal(data, &event); err != nil {
		return fmt.Errorf("解析系统审计事件失败: %w", err)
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
	_, err := o.pool.Exec(context.Background(), `INSERT INTO system_audit_events(
		occurred_at,event_type,action,action_label,outcome,actor_id,actor_name,role_code,
		city_code,district,session_id,login_at,source_ip,user_agent,browser_name,browser_version,
		os_name,device_type,method,path,route_pattern,status_code,duration_ms,target,request_id,payload)
		VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,$7,$8,$9,$10,NULLIF($11,'')::uuid,$12,
		$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26::jsonb)`,
		event.Timestamp, event.EventType, event.Action, event.ActionLabel, event.Outcome,
		event.ActorID, event.ActorName, event.Role, event.CityCode, event.District, event.SessionID,
		loginAt, event.SourceIP, event.UserAgent, event.BrowserName, event.BrowserVer, event.OSName,
		event.DeviceType, event.Method, event.Path, event.RoutePattern, event.StatusCode,
		event.DurationMS, event.Target, event.RequestID, string(bytes.TrimSpace(data)))
	if err != nil {
		return fmt.Errorf("写入系统审计事件失败: %w", err)
	}
	return nil
}
