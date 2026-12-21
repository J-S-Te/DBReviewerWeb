package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"grade-business/internal/access"
)

// TestOperatorRegistrationConflictOnIsolatedDB 用途 验证已存在的跨市待审按申请范围收件且只能驳回。
// 参数 t 为隔离数据库及真实审核路由的测试上下文。
// 返回值 无，若错投、越权、遗漏同组申请或泄露异地名录时失败。
func TestOperatorRegistrationConflictOnIsolatedDB(t *testing.T) {
	db, handler, admin, city, _ := registrationFixture(t, "330200")
	hit := accessRequest(t, handler)
	local := registrationReviewer(t, db, "330203")
	foreign := registrationReviewer(t, db, "330800")
	county := registrationReviewer(t, db, "330824")
	code := registrationCredit(t, "330824")
	var unit string
	err := db.QueryRow(t.Context(), `INSERT INTO directory_parties(kind,scope_name,name,code,district)
		VALUES ('unit','异地名录单位','异地名录单位',$1,'开化县') RETURNING id::text`, code).Scan(&unit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.Provision(t.Context(), db, access.AccountInput{
		Username: "existing-operator", Name: "原管理员", Role: access.Operator,
		SubjectID: unit, Password: testInitialPassword,
	}); err != nil {
		t.Fatal(err)
	}
	input := registrationInput("本地申报单位", code, "local-applicant")
	input["cityCode"], input["areaCode"] = "330200", "330200"
	first := submitRegistration(t, hit, input)
	// 显式复原旧版记录的核定区划，防止只修复新申请。
	if _, err := db.Exec(t.Context(), "UPDATE operator_registrations SET area_code='330824' WHERE id=$1",
		first.ID); err != nil {
		t.Fatal(err)
	}
	second := submitRegistration(t, hit, input)
	input["areaCode"] = "330203"
	third := submitRegistration(t, hit, input)
	assertConflictInbox(t, hit, city, first.ID, "330200", 3)
	assertConflictInbox(t, hit, local, third.ID, "330203", 1)
	detail := registrationPath + "?creditCode=" + code
	group := hit(city, "GET", detail, nil, 200).Body.String()
	if !strings.Contains(group, second.ID) || !strings.Contains(group, third.ID) ||
		strings.Count(group, `"reviewConflict":true`) != 3 {
		t.Fatal("本市无法逐笔核对冲突申请")
	}
	assertConflictDecision(t, hit, first, detail, admin, city, foreign, county, local)
	var unchanged bool
	err = db.QueryRow(t.Context(), `SELECT count(*)=1 AND bool_and(a.username='existing-operator'
		AND p.district='开化县' AND p.name='异地名录单位') FROM directory_parties p
		JOIN access_accounts a ON a.subject_id=p.id WHERE p.id=$1`, unit).Scan(&unchanged)
	if err != nil || !unchanged {
		t.Fatal("冲突申请改变了原单位或账号", err)
	}
}

// assertConflictDecision 用途 验证各类审核账号的决策边界以及申请人的回执。
// 参数 t 和 hit 为测试环境，first 和 detail 为首单回执及同组明细路径。
// 参数 admin、city 为管理员和收件市，foreign、county 为异地市县，local 为收件市的下辖区。
// 返回值 无，若可跨区办理、直接开户或驳回后记录错投则报告失败。
func assertConflictDecision(t *testing.T, hit requestAccess, first registrationTestResult, detail string,
	admin, city, foreign, county, local *http.Cookie,
) {
	t.Helper()
	path := registrationPath + "/" + first.ID + "/review-actions"
	approve := map[string]any{"decision": "approve", "verified": true}
	reject := map[string]string{"decision": "reject", "reason": "核对证照和归属"}
	for _, actor := range []*http.Cookie{foreign, county, local} {
		if strings.Contains(hit(actor, "GET", detail, nil, 200).Body.String(), first.ID) {
			t.Fatal("异地或下辖区县可见市本级申请")
		}
		hit(actor, "POST", path, reject, 404)
		hit(actor, "POST", path, approve, 404)
	}
	for _, actor := range []*http.Cookie{city, admin} {
		res := hit(actor, "POST", path, approve, 409)
		if !strings.Contains(res.Body.String(), "registration_review_conflict") {
			t.Fatal("跨市冲突应在查询异地账号状态前统一拒绝")
		}
	}
	readRegistration(t, hit(city, "POST", path, reject, 200), "rejected")
	readRegistration(t, hit(nil, "POST", publicRegistrationPath+"/status",
		map[string]string{"lookupCode": first.LookupCode}, 200), "rejected")
	rejected := registrationPath + "?status=rejected"
	if !strings.Contains(hit(city, "GET", rejected, nil, 200).Body.String(), first.ID) ||
		strings.Contains(hit(foreign, "GET", rejected, nil, 200).Body.String(), first.ID) {
		t.Fatal("驳回后记录应保留在办理辖区")
	}
}

// TestOperatorRegistrationUnlinkedConflict 用途 验证名称相符且尚未开户的名录也不能跨市绑定。
// 参数 t 为隔离数据库测试上下文。
// 返回值 无，发现异地或未核定主档可直接开户、或申请方获知名录信息时失败。
func TestOperatorRegistrationUnlinkedConflict(t *testing.T) {
	db, handler, admin, reviewer, _ := registrationFixture(t, "331003")
	hit := accessRequest(t, handler)
	for area, district := range map[string]string{"330203": "海曙区", "330802": ""} {
		code := registrationCredit(t, area)
		name := "未开户单位" + area
		if _, err := db.Exec(t.Context(), `INSERT INTO directory_parties(kind,scope_name,name,code,district)
			VALUES('unit',$1,$1,$2,$3)`, name, code, district); err != nil {
			t.Fatal(err)
		}
		input := registrationInput(name, code, "apply-"+area)
		input["cityCode"], input["areaCode"] = "331000", "331003"
		submitted := submitRegistration(t, hit, input)
		query := map[string]string{"lookupCode": submitted.LookupCode}
		status := hit(nil, "POST", publicRegistrationPath+"/status", query, 200).Body.String()
		if strings.Contains(status, "reviewConflict") || strings.Contains(status, "district") {
			t.Fatal("公开查询不应返回名录核验状态")
		}
		assertConflictInbox(t, hit, reviewer, submitted.ID, "331003", 1)
		path := registrationPath + "/" + submitted.ID + "/review-actions"
		approve := map[string]any{"decision": "approve", "verified": true}
		hit(admin, "POST", path, approve, 409)
		hit(reviewer, "POST", path, approve, 409)
		hit(reviewer, "POST", path, map[string]string{"decision": "reject", "reason": "请核对归属"}, 200)
	}
}

// assertConflictInbox 用途 检查待审分组仅返回本辖区的申请及核对提示。
// 参数 t 和 hit 为测试环境，actor 为审核会话，id、area 和 count 为预期首单、收件辖区和待审份数。
// 返回值 无，若列表与预期不同或暴露异地单位信息时失败。
func assertConflictInbox(t *testing.T, hit requestAccess, actor *http.Cookie, id, area string, count int) {
	t.Helper()
	body := hit(actor, "GET", registrationPath, nil, 200).Body.Bytes()
	var page struct {
		Items []struct {
			ID, AreaCode   string
			PendingCount   int
			ReviewConflict bool
		}
	}
	if err := json.Unmarshal(body, &page); err != nil || len(page.Items) != 1 {
		t.Fatal("申请辖区未收到待审分组", err)
	}
	row := page.Items[0]
	if row.ID != id || row.AreaCode != area || row.PendingCount != count || !row.ReviewConflict ||
		strings.Contains(string(body), "开化县") || strings.Contains(string(body), "异地名录单位") {
		t.Fatal("冲突标记、辖区、分组或数据隔离错误")
	}
}
