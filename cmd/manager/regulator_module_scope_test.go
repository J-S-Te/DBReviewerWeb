package main

import (
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"

	"grade-business/internal/access"
	"grade-business/migrations"
)

func TestRegulatorModuleScopeOnIsolatedDB(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	unitOwn, unitOther, orgOwn, orgOther := accessSubjects(t, db)
	if _, err := db.Exec(t.Context(), "UPDATE directory_parties SET district=CASE WHEN id=$1 THEN '海曙区' ELSE '江北区' END WHERE id IN ($1,$2)", unitOwn, unitOther); err != nil {
		t.Fatal(err)
	}
	own := accessFiling(t, db, "NB-SCOPE-OWN", "权限单位甲", "权限机构甲", unitOwn, orgOwn)
	other := accessFiling(t, db, "NB-SCOPE-OTHER", "权限单位乙", "权限机构乙", unitOther, orgOther)
	if _, err := db.Exec(t.Context(), "UPDATE business_cases SET status='approved' WHERE id IN ($1,$2)", own, other); err != nil {
		t.Fatal(err)
	}
	var ownReport, otherReport string
	if err := db.QueryRow(t.Context(), `INSERT INTO business_cases(kind,number,system_name,organization_name,assessment_org,risk,filing_id,status)
		VALUES ('report','NB-REPORT-OWN','NB-SCOPE-OWN','权限单位甲','权限机构甲','low',$1,'pending_initial') RETURNING id::text`, own).Scan(&ownReport); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(t.Context(), `INSERT INTO business_cases(kind,number,system_name,organization_name,assessment_org,risk,filing_id,status)
		VALUES ('report','NB-REPORT-OTHER','NB-SCOPE-OTHER','权限单位乙','权限机构乙','low',$1,'pending_initial') RETURNING id::text`, other).Scan(&otherReport); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ username, name, area, key string }{
		{"scope-330203", "海曙区监管员", "330203", "scope-330203"},
		{"scope-330205", "江北区监管员", "330205", "scope-330205"},
	} {
		if _, err := access.Provision(t.Context(), db, access.AccountInput{Username: row.username,
			Name: row.name, Role: access.Regulator, AreaCode: row.area, PersonKey: row.key,
			Password: testInitialPassword}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(t.Context(), `
		INSERT INTO case_review_events(case_id,action,from_status,to_status,operator,comment,version)
		VALUES ($1,'submit','draft','pending_initial','海曙业务操作员','',1),
		       ($2,'submit','draft','pending_initial','江北业务操作员','',1)`, own, other); err != nil {
		t.Fatal(err)
	}
	hit := quzhouRegulatorRoutes(t, db)
	county := accessLogin(t, hit, "scope-330203", "330203")
	otherCounty := accessLogin(t, hit, "scope-330205", "330205")
	for _, path := range []string{
		"/api/v1/workbench/overview", "/api/v1/workbench/deadlines", "/api/v1/archives/units",
		"/api/v1/archives/systems", "/api/v1/directory/units", "/api/v1/dashboard/statistics",
		"/api/v1/dashboard/analytics", "/api/v1/dashboard/classifications/industry",
		"/api/v1/audit", "/api/v1/audit/export", "/api/v1/material-expiries", "/api/v1/assessment-dues",
		"/api/v1/publications", "/api/v1/workday-calendar?month=2026-12", "/api/v1/tag-catalog",
		"/api/v1/screen-watermark", "/api/v1/operator-registrations", "/api/v1/filing-material-policy",
	} {
		hit(county, "GET", path, nil, 200)
	}
	ownUnits := hit(county, "GET", "/api/v1/archives/units", nil, 200).Body.String()
	if !strings.Contains(ownUnits, "权限单位甲") || strings.Contains(ownUnits, "权限单位乙") {
		t.Fatalf("全息档案单位列表未按区县隔离: %s", ownUnits)
	}
	ownSystems := hit(county, "GET", "/api/v1/archives/systems", nil, 200).Body.String()
	if !strings.Contains(ownSystems, "NB-SCOPE-OWN") || strings.Contains(ownSystems, "NB-SCOPE-OTHER") {
		t.Fatalf("全息档案系统列表未按区县隔离: %s", ownSystems)
	}
	ownDirectory := hit(county, "GET", "/api/v1/directory/units", nil, 200).Body.String()
	if !strings.Contains(ownDirectory, "权限单位甲") || strings.Contains(ownDirectory, "权限单位乙") {
		t.Fatalf("名录列表未按区县隔离: %s", ownDirectory)
	}
	var overview struct {
		FilingTotal int `json:"filingTotal"`
	}
	if err := json.Unmarshal(hit(county, "GET", "/api/v1/workbench/overview", nil, 200).Body.Bytes(), &overview); err != nil || overview.FilingTotal != 1 {
		t.Fatalf("工作台备案总数未按区县隔离: %+v %v", overview, err)
	}
	for _, query := range []string{"filings&q=NB-SCOPE-OWN", "filings&q=NB-SCOPE-OTHER"} {
		var page struct {
			Items []json.RawMessage `json:"items"`
		}
		body := hit(county, "GET", "/api/v1/audit?resource="+query, nil, 200).Body.Bytes()
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatalf("审计响应无法解析 %s: %v", query, err)
		}
		if strings.Contains(query, "OWN") && len(page.Items) == 0 {
			t.Fatalf("本区操作日志为空: %s", body)
		}
		if strings.Contains(query, "OTHER") && len(page.Items) != 0 {
			t.Fatalf("操作日志泄露其他区县: %s", body)
		}
	}
	for _, query := range []string{url.QueryEscape("海曙区监管员"), url.QueryEscape("江北区监管员")} {
		var page struct {
			Items []json.RawMessage `json:"items"`
		}
		body := hit(county, "GET", "/api/v1/audit?resource=access&q="+query, nil, 200).Body.Bytes()
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatalf("账号审计响应无法解析: %v", err)
		}
		if strings.Contains(query, "海曙") && len(page.Items) == 0 {
			t.Fatalf("本区账号日志为空: %s", body)
		}
		if strings.Contains(query, "江北") && len(page.Items) != 0 {
			t.Fatalf("账号日志泄露其他区县: %s", body)
		}
	}
	hit(otherCounty, "GET", "/api/v1/archives/units", nil, 200)
	hit(county, "GET", "/api/v1/reports/"+ownReport, nil, 200)
	hit(county, "GET", "/api/v1/reports/"+otherReport, nil, 404)
	hit(county, "GET", "/api/v1/reports/"+ownReport+"/compliance", nil, 200)
	hit(county, "GET", "/api/v1/reports/"+otherReport+"/compliance", nil, 404)
	hit(county, "GET", "/api/v1/reports/"+otherReport+"/ai-review/runs", nil, 404)
}
