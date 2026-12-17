package audittrail

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	"grade-business/internal/access"
)

var errActivityFilter = errors.New("invalid activity audit filters")

type activityFilter struct {
	category, outcome, query string
	limit                    int
	cursor                   auditCursor
}

type activityPage struct {
	Items      []activityItem `json:"items"`
	NextCursor string         `json:"nextCursor,omitempty"`
}

// activityItem 是登录/操作审计列表项：会话时间、来源和目标均以服务端记录为准。
type activityItem struct {
	ID           string     `json:"id"`
	Category     string     `json:"category"`
	Action       string     `json:"action"`
	ActionLabel  string     `json:"actionLabel"`
	Outcome      string     `json:"outcome"`
	Operator     string     `json:"operator"`
	OccurredAt   time.Time  `json:"occurredAt"`
	LoginAt      time.Time  `json:"loginAt"`
	LogoutAt     *time.Time `json:"logoutAt,omitempty"`
	SourceIP     string     `json:"sourceIp"`
	Browser      string     `json:"browser"`
	OS           string     `json:"os"`
	DeviceType   string     `json:"deviceType"`
	Method       string     `json:"method,omitempty"`
	RoutePattern string     `json:"routePattern,omitempty"`
	StatusCode   int        `json:"statusCode,omitempty"`
}

const activityRecords = `
WITH activity AS (
	SELECT 'audit:'||e.id::text AS event_key,
	  CASE WHEN e.event_type='auth_event' THEN 'auth' ELSE 'operation' END AS category,
	  e.action, e.action_label, e.outcome, e.actor_name AS operator,
	  e.occurred_at, e.login_at,
	  (SELECT max(x.occurred_at) FROM system_audit_events x
	    WHERE x.session_id=e.session_id AND x.event_type='auth_event' AND x.action='logout') AS logout_at,
	  e.source_ip, e.browser_name, e.browser_version, e.os_name, e.device_type,
	  e.method, e.route_pattern, e.status_code, e.district
	FROM system_audit_events e
)
SELECT event_key, category, action, action_label, outcome, operator, occurred_at, login_at,
	logout_at, source_ip, browser_name, browser_version, os_name, device_type, method,
	route_pattern, status_code
FROM activity
WHERE ($1::text='' OR category=$1)
	AND ($2::text='' OR outcome=$2)
	AND ($3::text='' OR strpos(lower(concat_ws(' ',operator,action_label,action,source_ip,
		browser_name,browser_version,os_name,device_type,method,route_pattern,status_code::text)),lower($3))>0)
	AND ($4::timestamptz IS NULL OR (occurred_at,event_key COLLATE "C")<($4,$5::text))
	AND ($7::text[] IS NULL OR district=ANY($7::text[]))
ORDER BY occurred_at DESC,event_key COLLATE "C" DESC
LIMIT $6
`

// parseActivityFilter 校验登录与操作审计筛选，禁止未知字段与超长关键词。
func parseActivityFilter(raw string, paged bool) (activityFilter, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return activityFilter{}, errActivityFilter
	}
	for key, entries := range values {
		if len(entries) != 1 {
			return activityFilter{}, errActivityFilter
		}
		switch key {
		case "category", "outcome", "q":
		case "cursor", "limit":
			if !paged {
				return activityFilter{}, errActivityFilter
			}
		default:
			return activityFilter{}, errActivityFilter
		}
	}
	filter := activityFilter{category: values.Get("category"), outcome: values.Get("outcome"),
		query: strings.TrimSpace(values.Get("q")), limit: 20}
	if filter.category != "" && filter.category != "auth" && filter.category != "operation" {
		return activityFilter{}, errActivityFilter
	}
	if filter.outcome != "" && filter.outcome != "success" && filter.outcome != "failure" && filter.outcome != "denied" {
		return activityFilter{}, errActivityFilter
	}
	if !utf8.ValidString(filter.query) || utf8.RuneCountInString(filter.query) > 120 ||
		strings.ContainsFunc(filter.query, unicode.IsControl) {
		return activityFilter{}, errActivityFilter
	}
	if values.Has("limit") {
		filter.limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil || filter.limit < 1 || filter.limit > 100 {
			return activityFilter{}, errActivityFilter
		}
	}
	filter.cursor, err = decodeCursor(values.Get("cursor"))
	if err != nil {
		return activityFilter{}, errActivityFilter
	}
	return filter, nil
}

// listActivity 按时间与事件键游标读取登录及写操作审计，并沿用监管辖区约束。
func (s *Service) listActivity(ctx context.Context, filters activityFilter) (activityPage, error) {
	at := pgtype.Timestamptz{Time: filters.cursor.at, Valid: filters.cursor.key != ""}
	rows, err := s.db.Query(ctx, activityRecords, filters.category, filters.outcome, filters.query,
		at, filters.cursor.key, filters.limit+1, access.Districts(ctx))
	if err != nil {
		return activityPage{}, err
	}
	defer rows.Close()
	result := activityPage{Items: make([]activityItem, 0, filters.limit)}
	for rows.Next() {
		if len(result.Items) == filters.limit {
			last := result.Items[len(result.Items)-1]
			value := last.OccurredAt.UTC().Format(time.RFC3339Nano) + "|" + last.ID
			result.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(value))
			break
		}
		var item activityItem
		var logout pgtype.Timestamptz
		var browserName, browserVersion string
		err := rows.Scan(&item.ID, &item.Category, &item.Action, &item.ActionLabel, &item.Outcome,
			&item.Operator, &item.OccurredAt, &item.LoginAt, &logout, &item.SourceIP,
			&browserName, &browserVersion, &item.OS, &item.DeviceType, &item.Method,
			&item.RoutePattern, &item.StatusCode)
		if err != nil {
			return activityPage{}, err
		}
		if logout.Valid {
			t := logout.Time
			item.LogoutAt = &t
		}
		item.Browser = strings.TrimSpace(browserName + " " + browserVersion)
		result.Items = append(result.Items, item)
	}
	return result, rows.Err()
}
