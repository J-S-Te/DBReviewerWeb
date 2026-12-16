package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"grade-business/internal/access"
	"grade-business/migrations"
)

func TestRegulatorInstitutionAccountScopeOnIsolatedDB(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要单独隔离的 GRADE_ACCESS_TEST_DSN")
	}
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	unit, otherUnit, org, otherOrg := accessSubjects(t, db)
	for _, row := range []struct{ id, district string }{{unit, "海曙区"}, {otherUnit, "江北区"}, {org, "海曙区"}, {otherOrg, "江北区"}} {
		if _, err := db.Exec(t.Context(), "UPDATE directory_parties SET district=$2 WHERE id=$1", row.id, row.district); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := access.Provision(t.Context(), db, access.AccountInput{
		Username: "regulator-org-accounts", Name: "海曙机构开户监管员", Role: access.Regulator,
		AreaCode: "330203", PersonKey: "regulator-org-accounts", Password: testInitialPassword,
	}); err != nil {
		t.Fatal(err)
	}
	hit := quzhouRegulatorRoutes(t, db)
	regulator := accessLogin(t, hit, "regulator-org-accounts", "330203")
	session := hit(regulator, "GET", "/api/v1/auth/session", nil, 200).Body.String()
	if !strings.Contains(session, `"/institution-accounts"`) || strings.Contains(session, `"/system/users"`) {
		t.Fatalf("监管员机构用户页面权限不符: %s", session)
	}
	options := hit(regulator, "GET", "/api/v1/directory/options?kind=institution", nil, 200).Body.String()
	if !strings.Contains(options, "权限机构甲") || strings.Contains(options, "权限机构乙") {
		t.Fatalf("机构用户选择器未按辖区过滤: %s", options)
	}
	form := map[string]string{"institutionId": org, "name": "机构联络人", "username": "nb-reg-org-account"}
	created := hit(regulator, "POST", institutionAccountPath, form, 201)
	var receipt institutionAccountReceipt
	if err := json.Unmarshal(created.Body.Bytes(), &receipt); err != nil || receipt.ID == "" || receipt.TemporaryPassword == "" {
		t.Fatalf("监管员无法为辖区机构开户: %s %v", created.Body, err)
	}
	form["institutionId"] = otherOrg
	form["username"] = "nb-reg-org-other"
	hit(regulator, "POST", institutionAccountPath, form, 403)
}
