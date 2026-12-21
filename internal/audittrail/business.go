package audittrail

import "grade-business/internal/access"

// 分类只取自服务端已匹配的路由。未收录的模块仍显示原事件，不尝试猜测办件。
var businessLabels = map[string]string{
	"filings": "备案", "reports": "测评报告", "filing-applications": "备案申请",
	"implementations": "实施报备", "remediations": "整改规划", "hazards": "隐患台账",
	"alerts": "站内预警", "publications": "信息发布", "workday-calendar": "工作日历",
}

// 不改写历史审计载荷。仅从成功且路由模板、路径前缀一致的请求提取首个业务 ID。
// 单独匹配路径段，避免将附件、审核批次或导出参数当成办件，非法 UUID 也不能中断整页。
const businessEvents = `
WITH scoped AS (
 SELECT e.action,e.action_label,e.actor_name,e.occurred_at,e.login_at,e.session_id,
   e.source_ip,e.browser_name,e.browser_version,e.os_name,e.device_type,e.method,
   e.path,e.route_pattern,e.status_code,e.outcome,
   'audit:'||e.id::text AS event_key,
   CASE WHEN e.event_type='auth_event' THEN 'auth' ELSE 'operation' END AS category,
   CASE WHEN e.event_type='http_operation' THEN
    substring(e.route_pattern FROM '^[A-Z]+ /api/(?:v1/)?(?:(?:institution|operator)/)?([a-z-]+)(?:/|$)')
   END AS resource
 FROM system_audit_events e
 WHERE ($7::text[] IS NULL OR e.district=ANY($7::text[]))
   AND ($2::text='' OR e.outcome=$2)
   AND ($4::timestamptz IS NULL OR (e.occurred_at,('audit:'||e.id::text) COLLATE "C")<($4,$5::text))
), events AS (
 SELECT s.*,
  CASE WHEN resource=ANY($10::text[]) THEN resource ELSE '' END AS business_type,
  CASE WHEN outcome='success' AND resource=ANY($10::text[])
    AND route_pattern ~ '^[A-Z]+ /api/(?:v1/)?(?:(?:institution|operator)/)?[a-z-]+/\{(id|target)\}(/|$)'
    AND starts_with(method||' '||path,split_part(route_pattern,'{',1))
  THEN substring(path FROM '^/api/(?:v1/)?(?:(?:institution|operator)/)?[a-z-]+/([0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12})(?:/|$)')::uuid
  END AS object_id
 FROM scoped s
 WHERE ($1::text='' OR category=$1) AND ($8::text='' OR resource=$8)
 -- 没有业务内容检索时先取一页再查关联，文本或编号搜索必须先匹配再分页。
 ORDER BY occurred_at DESC,event_key COLLATE "C" DESC
 LIMIT CASE WHEN $3::text='' AND $9::text='' THEN $6::int END
)
`

// 先定位业务主键，再沿外键找回办件。即使操作人所在区县可见，也必须再次校验
// 当前单位辖区。未关联或已改属的事件只保留原审计字段，不参与业务内容匹配。
var businessJoin = `
 LEFT JOIN LATERAL (
   SELECT c.number, f.number AS filing_number, f.system_name, f.organization_name
   FROM business_cases c
   JOIN business_cases f ON f.id=COALESCE(c.filing_id,c.id) AND f.kind='filing'
   WHERE e.object_id IS NOT NULL
     AND c.id=CASE e.business_type
       WHEN 'filings' THEN e.object_id
       WHEN 'reports' THEN e.object_id
       WHEN 'filing-applications' THEN (SELECT filing_id FROM filing_applications WHERE id=e.object_id)
       WHEN 'implementations' THEN (SELECT filing_id FROM implementation_reports WHERE id=e.object_id)
       WHEN 'remediations' THEN (SELECT report_id FROM remediation_plans WHERE id=e.object_id)
       WHEN 'hazards' THEN (SELECT COALESCE(report_id,filing_id) FROM hazard_context WHERE id=e.object_id)
       WHEN 'alerts' THEN (SELECT COALESCE(h.report_id,h.filing_id) FROM local_alerts a
                            JOIN hazard_context h ON h.id=a.hazard_id WHERE a.id=e.object_id)
     END
     AND (e.business_type<>'filings' OR c.kind='filing')
     AND (e.business_type<>'reports' OR c.kind='report')
     AND c.discarded_at IS NULL AND f.discarded_at IS NULL
     AND ` + access.FilingDistrictScope("f.id", "$7", false) + `
 ) b ON true
`
