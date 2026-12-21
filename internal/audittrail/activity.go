package audittrail

import (
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"net/url"
	"slices"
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
	businessType, caseNumber string
	limit                    int
	cursor                   auditCursor
}

type activityPage struct {
	Items      []activityItem `json:"items"`
	NextCursor string         `json:"nextCursor,omitempty"`
}

// activityItem 是登录/操作审计列表项：会话时间、来源和目标均以服务端记录为准。
type activityItem struct {
	BusinessType     string     `json:"businessType,omitempty"`
	CaseNumber       string     `json:"caseNumber,omitempty"`
	FilingNumber     string     `json:"filingNumber,omitempty"`
	ObjectName       string     `json:"objectName,omitempty"`
	OrganizationName string     `json:"organizationName,omitempty"`
	ID               string     `json:"id"`
	Category         string     `json:"category"`
	Action           string     `json:"action"`
	ActionLabel      string     `json:"actionLabel"`
	Outcome          string     `json:"outcome"`
	Operator         string     `json:"operator"`
	OccurredAt       time.Time  `json:"occurredAt"`
	LoginAt          time.Time  `json:"loginAt"`
	LogoutAt         *time.Time `json:"logoutAt,omitempty"`
	SourceIP         string     `json:"sourceIp"`
	Browser          string     `json:"browser"`
	OS               string     `json:"os"`
	DeviceType       string     `json:"deviceType"`
	Method           string     `json:"method,omitempty"`
	RoutePattern     string     `json:"routePattern,omitempty"`
	StatusCode       int        `json:"statusCode,omitempty"`
}

var activityRecords = businessEvents + `
SELECT e.event_key,e.category,e.action,e.action_label,e.outcome,e.actor_name,e.occurred_at,e.login_at,
  (SELECT max(x.occurred_at) FROM system_audit_events x
   WHERE x.session_id=e.session_id AND x.event_type='auth_event' AND x.action='logout'),
  e.source_ip,e.browser_name,e.browser_version,e.os_name,e.device_type,e.method,
  e.route_pattern,e.status_code,e.business_type,COALESCE(b.number,''),
  COALESCE(NULLIF(b.filing_number,b.number),''),COALESCE(b.system_name,''),COALESCE(b.organization_name,'')
FROM events e ` + businessJoin + `
WHERE ($9::text='' OR lower(b.number)=lower($9) OR lower(b.filing_number)=lower($9))
  AND ($3::text='' OR strpos(lower(concat_ws(' ',e.actor_name,e.action_label,e.action,e.source_ip,
    e.browser_name,e.browser_version,e.os_name,e.device_type,e.method,e.route_pattern,e.status_code::text,
    b.number,b.filing_number,b.system_name,b.organization_name)),lower($3))>0)
ORDER BY e.occurred_at DESC,e.event_key COLLATE "C" DESC
LIMIT $6
`

// parseActivityFilter 用途 校验统一审计条件，列表与导出共享业务筛选。
// 参数 raw 为查询串，paged 表示是否允许分页参数。
// 返回值 为合法筛选，未知、重复或非法参数返回校验错误。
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
		case "category", "outcome", "q", "businessType", "caseNumber":
		case "cursor", "limit":
			if !paged {
				return activityFilter{}, errActivityFilter
			}
		default:
			return activityFilter{}, errActivityFilter
		}
	}
	filter := activityFilter{category: values.Get("category"), outcome: values.Get("outcome"),
		query: strings.TrimSpace(values.Get("q")), limit: 20,
		businessType: values.Get("businessType"), caseNumber: strings.TrimSpace(values.Get("caseNumber"))}
	if filter.businessType != "" && businessLabels[filter.businessType] == "" {
		return activityFilter{}, errActivityFilter
	}
	if filter.category != "" && filter.category != "auth" && filter.category != "operation" {
		return activityFilter{}, errActivityFilter
	}
	if filter.outcome != "" && filter.outcome != "success" && filter.outcome != "failure" && filter.outcome != "denied" {
		return activityFilter{}, errActivityFilter
	}
	for _, value := range []string{values.Get("q"), values.Get("caseNumber")} {
		if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 120 || strings.ContainsFunc(value, unicode.IsControl) {
			return activityFilter{}, errActivityFilter
		}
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

// listActivity 用途 按时间与事件键读取授权范围内的审计和业务信息。
// 参数 ctx 携带当前身份与辖区，filters 为已校验的查询条件。
// 返回值 为一页审计记录和后续游标，数据库异常时返回错误。
func (s *Service) listActivity(ctx context.Context, filters activityFilter) (activityPage, error) {
	at := pgtype.Timestamptz{Time: filters.cursor.at, Valid: filters.cursor.key != ""}
	rows, err := s.db.Query(ctx, activityRecords, filters.category, filters.outcome, filters.query,
		at, filters.cursor.key, filters.limit+1, access.Districts(ctx),
		filters.businessType, filters.caseNumber, slices.Sorted(maps.Keys(businessLabels)))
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
			&item.RoutePattern, &item.StatusCode, &item.BusinessType, &item.CaseNumber,
			&item.FilingNumber, &item.ObjectName, &item.OrganizationName)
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
