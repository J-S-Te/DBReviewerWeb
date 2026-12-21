package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/internal/audittrail"
	"grade-business/internal/sysaudit"
	"grade-business/migrations"
)

// TestAuditBusinessLookupScope 用途 验证登录后的业务检索、分页、辖区隔离与导出一致。
// 参数 t 为隔离数据库测试上下文。
// 返回值 无，未授权办件出现在结果中或合法记录缺失时失败。
func TestAuditBusinessLookupScope(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	id := seedLookupEvents(t, db)
	audit, err := sysaudit.New(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := audit.Close(); err != nil {
			t.Error(err)
		}
	})
	mux := http.NewServeMux()
	audittrail.New(db).Register(mux)
	// 只替代写业务的处理器，复用真实路由匹配、认证、审计中间件和持久化。
	mux.HandleFunc("POST /api/v1/filings/{id}/review-actions", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	hit := accessRequest(t, access.New(db, access.Options{RequestMiddleware: audit.Middleware()}).Protect(mux))
	for _, area := range []string{"331002", "331000"} {
		user := "lookup-" + area
		_, err := access.Provision(t.Context(), db, access.AccountInput{Username: user, Name: user, PersonKey: user,
			Role: access.Regulator, AreaCode: area, Password: testInitialPassword})
		if err != nil {
			t.Fatal(err)
		}
		actor := accessLogin(t, hit, user, area)
		checkLookupPages(t, hit, actor, area == "331000")
		if area == "331002" {
			hit(actor, "POST", "/api/v1/filings/"+id+"/review-actions", map[string]string{}, 204)
			result := hit(actor, "GET", "/api/v1/audit?businessType=filings&caseNumber=AUD-003", nil, 200)
			if !strings.Contains(result.Body.String(), `"caseNumber":"AUD-003"`) {
				t.Fatalf("未找到真实审计事件 %s", result.Body.String())
			}
		}
	}
}

// seedLookupEvents 用途 写入同市跨区、原件改属、无效路径和无权访问的合成事件。
// 参数 t 为测试上下文，db 为单个测试独享的临时架构。
// 返回值 供真实审计请求使用的第三个办件标识，初始化失败时终止测试。
func seedLookupEvents(t *testing.T, db *pgxpool.Pool) string {
	t.Helper()
	unit, other, org, _ := accessSubjects(t, db)
	own := accessFiling(t, db, "AUD-001", "权限单位甲", "权限机构甲", unit, org)
	peer := accessFiling(t, db, "AUD-002", "权限单位乙", "权限机构甲", other, org)
	if _, err := db.Exec(t.Context(), "UPDATE business_cases SET system_name='=合成对象' WHERE id=$1", own); err != nil {
		t.Fatal(err)
	}
	var report string
	err := db.QueryRow(t.Context(), `INSERT INTO business_cases
 (kind,number,system_name,organization_name,assessment_org,filing_id,risk)
 SELECT 'report','REP-001',system_name,organization_name,assessment_org,id,'low'
 FROM business_cases WHERE id=$1 RETURNING id::text`, own).Scan(&report)
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct{ area, path, id, outcome string }{
		{"331002", "/api/v1/filings/", own, "success"},
		{"331002", "/api/v1/operator/filings/", own, "success"},
		{"331002", "/api/v1/institution/reports/", report, "success"},
		{"331003", "/api/v1/filings/", peer, "success"},
		{"331002", "/api/v1/filings/", peer, "success"},
		{"330203", "/api/v1/filings/", own, "success"},
		{"331002", "/api/v1/filings/", own, "denied"},
		{"331002", "/api/v1/filings/", "not-a-uuid", "success"},
		{"331002", "/api/v1/reports/", own, "success"},
	} {
		_, err = db.Exec(t.Context(), `INSERT INTO system_audit_events
  (occurred_at,event_type,action,action_label,outcome,login_at,district,method,path,route_pattern)
  VALUES(now(),'http_operation','http_operation','合成操作',$1,now(),$2,'POST',$3,$4)`,
			sample.outcome, sample.area, sample.path+sample.id+"/submit", "POST "+sample.path+"{id}/submit")
		if err != nil {
			t.Fatal(err)
		}
	}
	return accessFiling(t, db, "AUD-003", "权限单位甲", "权限机构甲", unit, org)
}

// checkLookupPages 用途 对同批事件验证组合查询、游标、办件类型与 CSV 数据范围。
// 参数 t 为测试上下文，hit 为真实 HTTP 请求入口，actor 为会话，city 表示市级账号。
// 返回值 无，字段、数量或导出不符时报告失败。
func checkLookupPages(t *testing.T, hit requestAccess, actor *http.Cookie, city bool) {
	t.Helper()
	type page struct {
		Items      []struct{ BusinessType, CaseNumber, ObjectName, OrganizationName string }
		NextCursor string
	}
	read := func(q string) page {
		var p page
		b := hit(actor, "GET", "/api/v1/audit?"+q, nil, 200).Body.Bytes()
		if err := json.Unmarshal(b, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	q := "businessType=filings&caseNumber=aud-001&q=" + url.QueryEscape("合成对象")
	p := read(q + "&limit=1")
	if len(p.Items) != 1 || p.NextCursor == "" || p.Items[0].CaseNumber != "AUD-001" || p.Items[0].BusinessType != "filings" ||
		p.Items[0].ObjectName != "=合成对象" || p.Items[0].OrganizationName != "权限单位甲" {
		t.Fatalf("办件信息不符 %+v", p)
	}
	next := read(q + "&limit=1&cursor=" + url.QueryEscape(p.NextCursor))
	if len(next.Items) != 1 || next.NextCursor != "" {
		t.Fatalf("游标重复或遗漏 %+v", next)
	}
	report := read("businessType=reports&caseNumber=AUD-001&q=rep-001")
	if len(report.Items) != 1 || report.Items[0].CaseNumber != "REP-001" {
		t.Fatalf("报告关联结果错误 %+v", report)
	}
	peer := read("q=" + url.QueryEscape("权限单位乙"))
	if (!city && len(peer.Items) != 0) || (city && len(peer.Items) != 2) {
		t.Fatalf("查询辖区不符 %+v", peer)
	}
	csv := hit(actor, "GET", "/api/v1/audit/export?"+q, nil, 200).Body.String()
	if strings.Count(csv, "AUD-001") != 2 || strings.Contains(csv, "AUD-002") ||
		strings.Contains(csv, "REP-001") || !strings.Contains(csv, "'=合成对象") {
		t.Fatalf("CSV 范围或公式保护不符 %s", csv)
	}
	otherCSV := hit(actor, "GET", "/api/v1/audit/export?caseNumber=AUD-002", nil, 200).Body.String()
	if strings.Contains(otherCSV, "AUD-002") != city {
		t.Fatal("导出辖区不符")
	}
}
