package access

import "context"

// AuthAuditEvent 是交给系统审计 sink 的身份认证摘要。
type AuthAuditEvent struct {
	Event, Target, Outcome string
	Actor                  Principal
	SourceIP               string
	UserAgent              string
	BrowserName            string
	BrowserVersion         string
	OSName                 string
	DeviceType             string
}

// AuthAuditSink 接收登录、登出及拒绝等身份认证审计；实现方负责持久化。
type AuthAuditSink interface {
	RecordAuth(ctx context.Context, event AuthAuditEvent)
}

// authAuditOutcome 将身份事件映射为审计结果，未列出的成功写入事件均视为成功。
func authAuditOutcome(event string) string {
	switch event {
	case "login_failed", "login_throttled", "password_change_failed", "password_change_throttled":
		return "failure"
	case "denied":
		return "denied"
	default:
		return "success"
	}
}

// loginAttemptActor 为未成功登录的审计保留尝试账号；已有账号时沿用账号信息。
func loginAttemptActor(actor Principal, username string) Principal {
	if actor.ID == "" {
		actor.Name = username
	}
	return actor
}
