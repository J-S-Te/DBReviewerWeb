package audittrail

import (
	"encoding/base64"
	"strings"
	"time"
)

type auditCursor struct {
	at  time.Time
	key string
}

// decodeCursor 读取由发生时间与稳定事件键组成的审计分页位置。
func decodeCursor(raw string) (auditCursor, error) {
	if raw == "" {
		return auditCursor{}, nil
	}
	if len(raw) > 192 {
		return auditCursor{}, errActivityFilter
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return auditCursor{}, errActivityFilter
	}
	stamp, key, found := strings.Cut(string(data), "|")
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if !found || err != nil || at.IsZero() || !validEventKey(key) {
		return auditCursor{}, errActivityFilter
	}
	return auditCursor{at: at, key: key}, nil
}

// validEventKey 校验审计来源标记与数据库事件键的字符边界。
func validEventKey(key string) bool {
	if len(key) == 0 || len(key) > 100 || !strings.Contains(key, ":") {
		return false
	}
	for _, char := range key {
		if !(char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == ':' || char == '-') {
			return false
		}
	}
	return true
}
