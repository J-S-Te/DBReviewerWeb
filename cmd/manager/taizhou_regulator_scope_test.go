package main

import (
	"os"
	"strings"
	"testing"

	"grade-business/internal/access"
	"grade-business/migrations"
)

func TestTaizhouRegulatorLoginAndScope(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	unit, otherUnit, org, otherOrg := accessSubjects(t, db)
	own := accessFiling(t, db, "TZ-SCOPE-OWN", "权限单位甲", "权限机构甲", unit, org)
	other := accessFiling(t, db, "TZ-SCOPE-OTHER", "权限单位乙", "权限机构乙", otherUnit, otherOrg)
	if _, err := db.Exec(t.Context(), "UPDATE business_cases SET status='approved' WHERE id IN ($1,$2)", own, other); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Provision(t.Context(), db, access.AccountInput{Username: "taizhou-scope",
		Name: "椒江监管员", Role: access.Regulator, AreaCode: "331002", PersonKey: "taizhou-scope",
		Password: testInitialPassword}); err != nil {
		t.Fatal(err)
	}
	hit := quzhouRegulatorRoutes(t, db)
	hit(nil, "POST", "/api/v1/auth/login", map[string]any{"username": "taizhou-scope",
		"password": testInitialPassword, "areaCode": "331002", "cityCode": "331000"}, 200)
	regulator := accessLogin(t, hit, "taizhou-scope", "331002")
	session := hit(regulator, "GET", "/api/v1/auth/session", nil, 200).Body.String()
	if !strings.Contains(session, `"cityCode":"331000"`) || !strings.Contains(session, `"/dashboard"`) ||
		!strings.Contains(session, `"screen"`) {
		t.Fatalf("台州监管员会话缺少城市或驾驶舱: %s", session)
	}
	risk := hit(regulator, "GET", "/api/v1/dashboard/risk-by-district?limit=200", nil, 200).Body.String()
	if !strings.Contains(risk, "椒江区") || strings.Contains(risk, "黄岩区") {
		t.Fatalf("台州监管员驾驶舱未按区县隔离: %s", risk)
	}
	units := hit(regulator, "GET", "/api/v1/archives/units", nil, 200).Body.String()
	if !strings.Contains(units, "权限单位甲") || strings.Contains(units, "权限单位乙") {
		t.Fatalf("台州监管员档案未按区县隔离: %s", units)
	}
	hit(regulator, "GET", "/api/v1/filings/"+other, nil, 404)
}
