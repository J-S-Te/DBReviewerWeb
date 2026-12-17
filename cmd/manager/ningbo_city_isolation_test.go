package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"grade-business/internal/access"
	"grade-business/migrations"
)

// TestNingboCityLoginAndDataScope 验证宁波监管员与衢州监管员登录后按城市隔离。
func TestNingboCityLoginAndDataScope(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	_, _, org, _ := accessSubjects(t, db)
	var nbUnit, qzUnit string
	if err := db.QueryRow(t.Context(), "INSERT INTO directory_parties(kind,scope_name,name,code,district) VALUES ('unit','宁波测试单位','宁波测试单位','913302030000000001','海曙区') RETURNING id::text").Scan(&nbUnit); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(t.Context(), "INSERT INTO directory_parties(kind,scope_name,name,code,district) VALUES ('unit','衢州测试单位','衢州测试单位','913308020000000001','柯城区') RETURNING id::text").Scan(&qzUnit); err != nil {
		t.Fatal(err)
	}
	nbFiling := accessFiling(t, db, "NB-ONLY", "宁波测试单位", "权限机构甲", nbUnit, org)
	qzFiling := accessFiling(t, db, "QZ-ONLY", "衢州测试单位", "权限机构甲", qzUnit, org)
	seedQuzhouFilingAttachments(t, db, nbFiling, qzFiling)
	for _, account := range []access.AccountInput{
		{Username: "nb-city-test", Name: "宁波市级", Role: access.Regulator, AreaCode: "330200", PersonKey: "nb-city-test", Password: testInitialPassword},
		{Username: "nb-county-test", Name: "宁波区县", Role: access.Regulator, AreaCode: "330203", PersonKey: "nb-county-test", Password: testInitialPassword},
		{Username: "qz-city-test", Name: "衢州市级", Role: access.Regulator, AreaCode: "330800", PersonKey: "qz-city-test", Password: testInitialPassword},
	} {
		if _, err := access.Provision(t.Context(), db, account); err != nil {
			t.Fatal(err)
		}
	}
	hit := quzhouRegulatorRoutes(t, db)
	nbCounty := accessLogin(t, hit, "nb-county-test", "330203")
	nbCity := accessLogin(t, hit, "nb-city-test", "330200")
	qzCity := accessLogin(t, hit, "qz-city-test", "330800")
	assertCountyFilingBoundary(t, hit, nbCounty, nbFiling, qzFiling, "NB-ONLY.pdf")
	assertCountyFilingBoundary(t, hit, qzCity, qzFiling, nbFiling, "QZ-ONLY.pdf")
	hit(nbCity, "GET", "/api/v1/filings/"+nbFiling, nil, 200)
	hit(nbCity, "GET", "/api/v1/filings/"+qzFiling, nil, 404)
	var list struct{ Items []struct{ ID string } }
	response := hit(nbCounty, "GET", "/api/v1/filings", nil, 200)
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil || len(list.Items) != 1 || list.Items[0].ID != nbFiling {
		t.Fatalf("宁波区县只应看到宁波备案: %s %v", response.Body, err)
	}
	session := hit(nbCounty, "GET", "/api/v1/auth/session", nil, 200).Body.String()
	if !strings.Contains(session, "\"cityCode\":\"330200\"") || !strings.Contains(session, "\"dashboardArea\"") {
		t.Fatalf("宁波监管员会话缺少城市或驾驶舱范围: %s", session)
	}
	risk := hit(nbCounty, "GET", "/api/v1/dashboard/risk-by-district?limit=200", nil, 200).Body.String()
	if !strings.Contains(risk, "海曙区") || strings.Contains(risk, "柯城区") || strings.Contains(risk, "衢州市") {
		t.Fatalf("宁波区县驾驶舱不能混入衢州范围: %s", risk)
	}
	cityRisk := hit(nbCity, "GET", "/api/v1/dashboard/risk-by-district?limit=200", nil, 200).Body.String()
	if !strings.Contains(cityRisk, "海曙区") || strings.Contains(cityRisk, "柯城区") {
		t.Fatalf("宁波市本级驾驶舱范围错误: %s", cityRisk)
	}
}

// TestNingboOrgOperatorCityLogin 验证机构、运营者城市入口与错误城市拒绝。
func TestNingboOrgOperatorCityLogin(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	_, _, org, _ := accessSubjects(t, db)
	if _, err := db.Exec(t.Context(), "UPDATE directory_parties SET district='宁波市' WHERE id=$1", org); err != nil {
		t.Fatal(err)
	}
	var unit string
	if err := db.QueryRow(t.Context(), "INSERT INTO directory_parties(kind,scope_name,name,code,district) VALUES ('unit','宁波运营单位','宁波运营单位','913302030000000001','海曙区') RETURNING id::text").Scan(&unit); err != nil {
		t.Fatal(err)
	}
	for _, input := range []access.AccountInput{
		{Username: "nb-org-city-test", Name: "宁波机构", Role: access.OrgAdmin, SubjectID: org, Password: testInitialPassword},
		{Username: "nb-op-city-test", Name: "宁波运营", Role: access.Operator, SubjectID: unit, Password: testInitialPassword},
	} {
		if _, err := access.Provision(t.Context(), db, input); err != nil {
			t.Fatal(err)
		}
	}
	h := accessRequest(t, access.New(db).Protect(http.NewServeMux()))
	for _, username := range []string{"nb-org-city-test", "nb-op-city-test"} {
		login := map[string]any{"username": username, "password": testInitialPassword}
		login["cityCode"] = "330800"
		h(nil, "POST", "/api/v1/auth/login", login, 401)
		login["cityCode"] = "330200"
		response := h(nil, "POST", "/api/v1/auth/login", login, 200)
		cookies := response.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("%s 登录后缺少会话 Cookie", username)
		}
		session := h(cookies[0], "GET", "/api/v1/auth/session", nil, 200).Body.String()
		if !strings.Contains(session, "\"cityCode\":\"330200\"") {
			t.Fatalf("%s 会话缺少宁波城市归属: %s", username, session)
		}
	}
}
