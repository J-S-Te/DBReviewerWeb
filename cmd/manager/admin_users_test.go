package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"grade-business/internal/access"
	"grade-business/migrations"
)

func TestAdminUserManagementOnIsolatedDB(t *testing.T) {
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
	if err := db.QueryRow(t.Context(), "INSERT INTO directory_parties(kind,scope_name,name,code,district) VALUES ('unit','用户管理宁波单位','用户管理宁波单位','913302030000000009','海曙区') RETURNING id::text").Scan(&unit); err != nil {
		t.Fatal(err)
	}
	adminInput := access.AccountInput{Username: "admin-users-test", Name: "超管测试", Role: access.SystemAdmin,
		PersonKey: "admin-users-test", Password: testInitialPassword}
	adminID, err := access.Provision(t.Context(), db, adminInput)
	if err != nil {
		t.Fatal(err)
	}
	hit := quzhouRegulatorRoutes(t, db)
	admin := accessLogin(t, hit, "admin-users-test")
	hit(admin, "PATCH", "/api/v1/admin/users/"+adminID, map[string]any{"enabled": false}, 400)
	if result := hit(admin, "GET", "/api/v1/admin/users", nil, 200); strings.Contains(result.Body.String(), "temporaryPassword") {
		t.Fatal("用户列表不应返回临时密码")
	}
	validUntil := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	create := map[string]any{"username": "nb-admin-users", "name": "宁波用户", "roleCode": "ROLE_REGULATOR",
		"cityCode": "330200", "areaCode": "330200", "personKey": "nb-admin-users-key",
		"validityMode": "fixed_term", "validUntil": validUntil}
	result := hit(admin, "POST", "/api/v1/admin/users", create, 201)
	var receipt struct {
		ID                string
		TemporaryPassword string
		ValidityMode      string
		LoginPath         string
	}
	if err := json.Unmarshal(result.Body.Bytes(), &receipt); err != nil || receipt.ID == "" ||
		receipt.TemporaryPassword == "" || receipt.ValidityMode != "fixed_term" || receipt.LoginPath != "/login/ningbo" {
		t.Fatalf("创建宁波监管员回执不完整: %s %v", result.Body, err)
	}
	wrongCity := map[string]any{"username": "wrong-city-user", "name": "错误城市", "roleCode": "ROLE_REGULATOR",
		"cityCode": "330800", "areaCode": "330200", "personKey": "wrong-city-key"}
	hit(admin, "POST", "/api/v1/admin/users", wrongCity, 400)
	login := map[string]any{"username": "nb-admin-users", "password": receipt.TemporaryPassword,
		"cityCode": "330200", "areaCode": "330200"}
	first := hit(nil, "POST", "/api/v1/auth/login", login, 200)
	userCookie := first.Result().Cookies()[0]
	hit(userCookie, "GET", "/api/v1/admin/users", nil, 403)
	hit(admin, "PATCH", "/api/v1/admin/users/"+receipt.ID, map[string]any{"enabled": false}, 200)
	hit(userCookie, "GET", "/api/v1/auth/session", nil, 401)
	hit(nil, "POST", "/api/v1/auth/login", login, 401)
	hit(admin, "PATCH", "/api/v1/admin/users/"+receipt.ID, map[string]any{"enabled": true}, 200)
	hit(userCookie, "GET", "/api/v1/auth/session", nil, 401)
	hit(nil, "POST", "/api/v1/auth/login", login, 200)
	if _, err := db.Exec(t.Context(), "UPDATE access_accounts SET valid_until=statement_timestamp()-interval '1 minute' WHERE id=$1::uuid", receipt.ID); err != nil {
		t.Fatal(err)
	}
	hit(nil, "POST", "/api/v1/auth/login", login, 401)
	hit(admin, "PATCH", "/api/v1/admin/users/"+receipt.ID, map[string]any{"validityMode": "long_term"}, 200)
	hit(nil, "POST", "/api/v1/auth/login", login, 200)
	hit(admin, "PATCH", "/api/v1/admin/users/"+receipt.ID, map[string]any{"enabled": false, "validityMode": "long_term"}, 200)
	for _, item := range []struct {
		suffix, username, role string
		body                   map[string]any
	}{
		{"org", "nb-org-users", "ROLE_ORG_ADMIN", map[string]any{"username": "nb-org-users", "name": "宁波机构用户", "roleCode": "ROLE_ORG_ADMIN", "cityCode": "330200", "subjectId": org}},
		{"op", "nb-op-users", "ROLE_OPERATOR", map[string]any{"username": "nb-op-users", "name": "宁波运营用户", "roleCode": "ROLE_OPERATOR", "cityCode": "330200", "subjectId": unit}},
	} {
		created := hit(admin, "POST", "/api/v1/admin/users", item.body, 201)
		var reply struct{ TemporaryPassword string }
		if err := json.Unmarshal(created.Body.Bytes(), &reply); err != nil || reply.TemporaryPassword == "" {
			t.Fatalf("%s 创建回执异常: %s", item.suffix, created.Body)
		}
		hit(nil, "POST", "/api/v1/auth/login", map[string]any{"username": item.username, "password": reply.TemporaryPassword, "cityCode": "330200"}, 200)
		hit(admin, "POST", "/api/v1/admin/users", map[string]any{"username": "wrong-" + item.suffix, "name": "错误城市", "roleCode": item.role, "cityCode": "330800", "subjectId": item.body["subjectId"], "personKey": "wrong-" + item.suffix}, 400)
	}
	var events int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM system_audit_events WHERE action IN ('account_disabled','account_enabled','account_validity_updated')").Scan(&events); err != nil || events == 0 {
		t.Fatalf("启停或有效期变更未写审计: %d %v", events, err)
	}
}
