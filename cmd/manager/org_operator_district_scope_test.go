package main

import (
	"encoding/json"
	"strings"
	"testing"

	"grade-business/internal/access"
)

// TestOrgOperatorDistrictScopeAndSubmissionRouting 验证机构端与运营者端按主体区县隔离，
// 且运营者提交的首报进入所属辖区监管队列，其他辖区不可见。
func TestOrgOperatorDistrictScopeAndSubmissionRouting(t *testing.T) {
	hit, db, handler := implementationAccessEnvironment(t)
	unit, otherUnit, org, otherOrg := accessSubjects(t, db)
	// 测评机构甲注册在椒江区；其机构账号只能看到椒江区的业务，黄岩区的同机构记录不可见。
	if _, err := db.Exec(t.Context(), `UPDATE directory_parties SET district='椒江区' WHERE id=$1`, org); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), `UPDATE directory_parties SET district='黄岩区' WHERE id=$1`, otherOrg); err != nil {
		t.Fatal(err)
	}

	admin := implementationReviewer(t, hit, db, "orgscope-admin", "", access.SystemAdmin)
	regulator := implementationReviewer(t, hit, db, "orgscope-regulator", "331002", access.Regulator)
	neighbor := implementationReviewer(t, hit, db, "orgscope-neighbor", "331003", access.Regulator)
	institution := loginImplementationSubject(t, hit, db, "orgscope-institution", org, access.OrgAdmin)
	operator := loginImplementationSubject(t, hit, db, "orgscope-operator", unit, access.Operator)

	ownID := accessFiling(t, db, "ORG-SCOPE-OWN", "权限单位甲", "权限机构甲", unit, org)
	foreignID := accessFiling(t, db, "ORG-SCOPE-FOREIGN", "权限单位乙", "权限机构甲", otherUnit, org)
	var orgList struct{ Items []struct{ ID string } }
	if err := json.Unmarshal(hit(institution, "GET", "/api/v1/institution/filings", nil, 200).Body.Bytes(), &orgList); err != nil {
		t.Fatal(err)
	}
	if len(orgList.Items) != 1 || orgList.Items[0].ID != ownID {
		t.Fatalf("机构端跨区数据未隔离，预期只出现本区记录 %s，实际 %+v", ownID, orgList.Items)
	}
	if body := hit(institution, "GET", "/api/v1/institution/filings/"+foreignID, nil, 404).Body.String(); body == "" {
		t.Fatal("机构端跨区详情未返回明确 404")
	}

	options := hit(operator, "GET", "/api/v1/directory/options?kind=institution", nil, 200).Body.String()
	if !strings.Contains(options, "权限机构甲") || strings.Contains(options, "权限机构乙") {
		t.Fatalf("运营者端区县名录未按单位所在区县隔离: %s", options)
	}

	// 运营者提交首报后，只有其单位所在区县（331002 椒江区）的监管员能看到并办理。
	filingID := assertOperatorFilingWorkflow(t, handler, admin, regulator, institution, operator)
	list := hit(regulator, "GET", "/api/v1/filings", nil, 200).Body.String()
	if !strings.Contains(list, filingID) {
		t.Fatalf("本辖区监管员未看到运营者提交的备案 %s", filingID)
	}
	hit(neighbor, "GET", "/api/v1/filings/"+filingID, nil, 404)
	if other := hit(neighbor, "GET", "/api/v1/filings", nil, 200).Body.String(); strings.Contains(other, filingID) {
		t.Fatalf("其他辖区监管员看到了运营者提交的备案 %s", filingID)
	}

	// 机构端也能提交测评报告，报告随备案所属辖区进入椒江监管端。
	var reporter string
	if err := db.QueryRow(t.Context(), `INSERT INTO directory_people(institution_id,name,code)
		VALUES ($1,'联测报备人员','ORG-SCOPE-REPORTER') RETURNING id::text`, org).Scan(&reporter); err != nil {
		t.Fatal(err)
	}
	reportDraft := decodeWorkflow(t, hit(institution, "POST", "/api/v1/institution/reports", map[string]string{
		"number": "BG-ORGSCOPE-001", "filingId": filingID, "risk": "high", "assessmentPersonId": reporter,
	}, 201), "draft")
	reportLocal := "/api/v1/institution/reports/" + reportDraft.ID
	if before := hit(regulator, "GET", "/api/v1/reports", nil, 200).Body.String(); !strings.Contains(before, reportDraft.ID) {
		t.Fatal("本辖区监管端应能继续办理机构提交前的测评草稿")
	}
	if before := hit(neighbor, "GET", "/api/v1/reports", nil, 200).Body.String(); strings.Contains(before, reportDraft.ID) {
		t.Fatal("其他辖区监管端看到了机构尚未提交的测评草稿")
	}
	for _, kind := range []string{"report_file", "remediation_plan", "assessment_conclusion", "issues_recommendations", "cover_basic_statement"} {
		uploadWorkflowMaterial(t, handler, institution, reportLocal+"/attachments", kind)
	}
	sentReport := decodeWorkflow(t, hit(institution, "POST", reportLocal+"/submit",
		map[string]int64{"expectedVersion": reportDraft.Version + 5}, 200), "pending_initial")
	if reports := hit(regulator, "GET", "/api/v1/reports", nil, 200).Body.String(); !strings.Contains(reports, reportDraft.ID) {
		t.Fatalf("本辖区监管员未看到机构提交的测评报告 %s", sentReport.ID)
	}
	hit(neighbor, "GET", "/api/v1/reports/"+reportDraft.ID, nil, 404)

	session := hit(institution, "GET", "/api/v1/auth/session", nil, 200).Body.String()
	for _, page := range []string{"/institution/workbench", "/institution/filings", "/institution/implementations", "/institution/reports", "/institution/hazards", "/institution/directory", "/institution/publications", "/institution/alerts", "/institution/feedback", "/institution/filing-applications", "/institution/material-expiries", "/institution/assessment-dues"} {
		if !strings.Contains(session, page) {
			t.Fatalf("机构端权限缺少页面 %s: %s", page, session)
		}
	}
	opsession := hit(operator, "GET", "/api/v1/auth/session", nil, 200).Body.String()
	for _, page := range []string{"/operator/workbench", "/operator/filings", "/operator/hazards", "/operator/remediations", "/operator/assessment-history", "/operator/supervisions", "/operator/feedback", "/operator/alerts", "/operator/publications", "/operator/filing-applications", "/operator/material-expiries", "/operator/assessment-dues"} {
		if !strings.Contains(opsession, page) {
			t.Fatalf("运营者端权限缺少页面 %s: %s", page, opsession)
		}
	}
}
