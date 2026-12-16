package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"grade-business/internal/access"
	"grade-business/migrations"
)

// TestRegulatorDirectoryWritesStayInDistrict 验证监管员可创建和编辑机构、单位，
// 新建条目自动归属当前辖区，且其他区县不能读取或修改。
func TestRegulatorDirectoryWritesStayInDistrict(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	accounts := []struct {
		username, area string
	}{
		{"dir-write-haishu", "330203"},
		{"dir-write-jiangbei", "330205"},
		{"dir-write-ningbo", "330200"},
	}
	for _, account := range accounts {
		if _, err := access.Provision(t.Context(), db, access.AccountInput{
			Username: account.username, Name: account.username, Role: access.Regulator,
			AreaCode: account.area, PersonKey: account.username, Password: testInitialPassword,
		}); err != nil {
			t.Fatal(err)
		}
	}
	hit := quzhouRegulatorRoutes(t, db)
	haishu := accessLogin(t, hit, "dir-write-haishu", "330203")
	jiangbei := accessLogin(t, hit, "dir-write-jiangbei", "330205")
	ningbo := accessLogin(t, hit, "dir-write-ningbo", "330200")

	type created struct {
		ID, District, Name string
		Version            int64
	}
	var cityOrg, districtOrg, unit, person created
	body := hit(ningbo, "POST", "/api/v1/directory/institutions", map[string]any{
		"name": "宁波市本级测试机构", "code": "NB-CERT-CITY-001", "validUntil": "2030-12-31",
	}, 201).Body.Bytes()
	if err := json.Unmarshal(body, &cityOrg); err != nil || cityOrg.ID == "" || cityOrg.District != "宁波市" {
		t.Fatalf("市本级监管员新建机构未归入本辖区: %s", body)
	}
	body = hit(haishu, "POST", "/api/v1/directory/institutions", map[string]any{
		"name": "宁波海曙测试机构", "code": "NB-CERT-HAISHU-001", "validUntil": "2030-12-31",
	}, 201).Body.Bytes()
	if err := json.Unmarshal(body, &districtOrg); err != nil || districtOrg.ID == "" || districtOrg.District != "海曙区" {
		t.Fatalf("区县监管员新建机构未归入本辖区: %s", body)
	}

	for _, check := range []struct {
		query, name, id string
		reader          *http.Cookie
		district        bool
	}{
		{"宁波海曙测试机构", "海曙区", districtOrg.ID, haishu, true},
		{"宁波市本级测试机构", "宁波市", cityOrg.ID, ningbo, false},
	} {
		own := hit(check.reader, "GET", "/api/v1/directory/institutions?q="+url.QueryEscape(check.query), nil, 200).Body.String()
		other := hit(jiangbei, "GET", "/api/v1/directory/institutions?q="+url.QueryEscape(check.query), nil, 200).Body.String()
		if !strings.Contains(own, check.id) || strings.Contains(other, check.id) {
			t.Fatalf("%s 新建机构未按登录辖区隔离: own=%s other=%s", check.name, own, other)
		}
	}
	hit(jiangbei, "GET", "/api/v1/directory/institutions/"+districtOrg.ID, nil, 404)
	hit(haishu, "PATCH", "/api/v1/directory/institutions/"+districtOrg.ID,
		map[string]any{"expectedVersion": districtOrg.Version, "name": "宁波海曙测试机构（更名）"}, 200)
	hit(jiangbei, "PATCH", "/api/v1/directory/institutions/"+districtOrg.ID,
		map[string]any{"expectedVersion": districtOrg.Version + 1, "name": "越权更名"}, 404)

	body = hit(haishu, "POST", "/api/v1/directory/units", map[string]any{
		"name": "宁波海曙测试运营单位", "code": "913302030000000001",
		"classification": "网络运营者", "district": "江北区",
	}, 403).Body.Bytes()
	if !strings.Contains(string(body), "directory_district_scope") {
		t.Fatalf("跨区新建单位未返回区县范围错误: %s", body)
	}
	body = hit(haishu, "POST", "/api/v1/directory/units", map[string]any{
		"name": "宁波海曙测试运营单位", "code": "913302030000000001",
		"classification": "网络运营者", "district": "海曙区",
	}, 201).Body.Bytes()
	if err := json.Unmarshal(body, &unit); err != nil || unit.ID == "" || unit.District != "海曙区" {
		t.Fatalf("监管员新建单位未归入本辖区: %s", body)
	}
	if got := hit(jiangbei, "GET", "/api/v1/directory/units?q="+url.QueryEscape("宁波海曙测试运营单位"), nil, 200).Body.String(); strings.Contains(got, unit.ID) {
		t.Fatalf("其他区县看到了新建单位: %s", got)
	}

	var filing struct{ ID string }
	body = hit(haishu, "POST", "/api/v1/filings", map[string]any{
		"organizationName": "宁波海曙测试运营单位", "assessmentOrg": "宁波海曙测试机构",
		"systemName": "海曙测试系统", "level": "2",
	}, 201).Body.Bytes()
	if err := json.Unmarshal(body, &filing); err != nil || filing.ID == "" {
		t.Fatalf("监管员无法用本辖区单位创建备案: %s", body)
	}
	if got := hit(haishu, "GET", "/api/v1/filings?q="+url.QueryEscape("海曙测试系统"), nil, 200).Body.String(); !strings.Contains(got, filing.ID) {
		t.Fatalf("监管员新建备案后未按辖区归属: %s", got)
	}
	if got := hit(jiangbei, "GET", "/api/v1/filings?q="+url.QueryEscape("海曙测试系统"), nil, 200).Body.String(); strings.Contains(got, filing.ID) {
		t.Fatalf("其他区县看到了监管员新建备案: %s", got)
	}

	body = hit(haishu, "POST", "/api/v1/directory/people", map[string]any{
		"name": "海曙测试测评师", "institutionId": districtOrg.ID,
	}, 201).Body.Bytes()
	if err := json.Unmarshal(body, &person); err != nil || person.ID == "" {
		t.Fatalf("监管员无法在本辖区机构登记人员: %s", body)
	}
	hit(jiangbei, "PATCH", "/api/v1/directory/units/"+unit.ID,
		map[string]any{"expectedVersion": unit.Version, "district": "江北区"}, 404)
	hit(haishu, "PATCH", "/api/v1/directory/units/"+unit.ID,
		map[string]any{"expectedVersion": unit.Version, "district": "江北区"}, 403)
	hit(haishu, "PATCH", "/api/v1/directory/units/"+unit.ID,
		map[string]any{"expectedVersion": unit.Version, "district": "海曙区", "name": "宁波海曙测试运营单位（更名）"}, 200)
}
