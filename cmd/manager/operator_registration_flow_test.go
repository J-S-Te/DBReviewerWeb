package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"grade-business/internal/access"
	"grade-business/internal/creditcode"
	"grade-business/internal/geoarea"
)

// TestOperatorRegistrationAreaFlowOnIsolatedDB 用途 验证每个开放辖区从注册到首次备案发号的实际路由。
// 参数 t 为使用隔离数据库和合成单位的测试上下文。
// 返回值 无，任一市县漏收、越权、开户或发号异常时报告对应区划。
func TestOperatorRegistrationAreaFlowOnIsolatedDB(t *testing.T) {
	_, db, handler := implementationAccessEnvironment(t)
	reviewers := map[string]*http.Cookie{}
	for _, area := range geoarea.ActiveAreaOptions() {
		reviewers[area.Code] = registrationReviewer(t, db, area.Code)
	}
	for _, area := range geoarea.ActiveAreaOptions() {
		t.Run(area.Code, func(t *testing.T) {
			// 每个辖区使用独立的匿名限流器，审核会话和业务数据共用同一隔离库。
			hit := quzhouRegulatorRoutes(t, db)
			city := geoarea.CityCodeForArea(area.Code)
			input := registrationInput("合成运营单位"+area.Code, registrationCredit(t, area.Code),
				"operator-"+area.Code)
			input["cityCode"], input["areaCode"] = city, area.Code
			submitted := submitRegistration(t, hit, input)
			path := registrationPath + "/" + submitted.ID + "/review-actions"
			approve := map[string]any{"decision": "approve", "verified": true}
			for code, reviewer := range reviewers {
				visible := code == city || code == area.Code
				list := hit(reviewer, "GET", registrationPath, nil, 200).Body.String()
				if strings.Contains(list, submitted.ID) != visible {
					t.Fatalf("监管辖区 %s 的待审列表可见范围错误", code)
				}
				if !visible {
					hit(reviewer, "POST", path, approve, 404)
				}
			}
			approved := readRegistration(t, hit(reviewers[area.Code], "POST", path, approve, 200), "approved")
			if approved.AreaCode != area.Code || approved.SubjectID == "" {
				t.Fatal("申请未按所选辖区开户")
			}
			operator := registeredOperator(t, hit, input, submitted, approved)
			verifyRegisteredFiling(t, handler, operator, reviewers[area.Code], reviewers[city], area.Code)
		})
	}
}

// registrationReviewer 用途 开通辖区监管账号并执行首登改密。
// 参数 t 为测试上下文，db 为隔离库，area 为授权区划。
// 返回值 已完成改密的监管会话。
func registrationReviewer(t *testing.T, db *pgxpool.Pool, area string) *http.Cookie {
	t.Helper()
	name := "registration-review-" + area
	return implementationReviewer(t, quzhouRegulatorRoutes(t, db), db, name, area, access.Regulator)
}

// registrationCredit 用途 为各测试辖区生成唯一且可通过校验的合成信用代码。
// 参数 t 为测试上下文，area 为六位区划代码。
// 返回值 仅用于隔离测试的信用代码，无法生成时终止用例。
func registrationCredit(t *testing.T, area string) string {
	t.Helper()
	for _, check := range "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		code := "91" + area + "FAKE00001" + string(check)
		if creditcode.Valid(code) {
			return code
		}
	}
	t.Fatal("未生成有效的合成信用代码")
	return ""
}

// registeredOperator 用途 核对回执状态与账号归属，验证城市登录隔离。
// 参数 t 和 hit 为路由测试环境，input 为申请资料，submitted 和 approved 为受理和审批结果。
// 返回值 从本市入口登录的运营单位会话。
func registeredOperator(t *testing.T, hit requestAccess, input map[string]string,
	submitted, approved registrationTestResult,
) *http.Cookie {
	t.Helper()
	query := map[string]string{"lookupCode": submitted.LookupCode}
	readRegistration(t, hit(nil, "POST", publicRegistrationPath+"/status", query, 200), "approved")
	login := map[string]string{"username": input["username"], "password": input["password"]}
	for _, city := range []string{"330200", "330800", "331000"} {
		if city != input["cityCode"] {
			login["cityCode"] = city
			hit(nil, "POST", "/api/v1/auth/login", login, 401)
		}
	}
	login["cityCode"] = input["cityCode"]
	operator := hit(nil, "POST", "/api/v1/auth/login", login, 200).Result().Cookies()[0]
	session := hit(operator, "GET", "/api/v1/auth/session", nil, 200).Body.String()
	if !strings.Contains(session, approved.SubjectID) || !strings.Contains(session, "ROLE_OPERATOR") {
		t.Fatal("运营会话未绑定审核通过的单位")
	}
	return operator
}

// verifyRegisteredFiling 用途 从新运营账号提交首份备案，经辖区和市本级审核后核对发号。
// 参数 t 和 handler 为测试环境，operator、local、city 为运营者、属地和市级会话，area 为申请辖区。
// 返回值 无，流转失败或发号城市错误时报告失败。
func verifyRegisteredFiling(t *testing.T, handler http.Handler, operator, local, city *http.Cookie, area string) {
	t.Helper()
	hit := accessRequest(t, handler)
	const collection = "/api/v1/operator/filings"
	form := map[string]string{"systemName": "合成首报系统" + area, "level": "2"}
	draft := decodeWorkflow(t, hit(operator, "POST", collection, form, 201), "draft")
	path := collection + "/" + draft.ID
	uploadWorkflowMaterial(t, handler, operator, path+"/attachments", "filing_form")
	uploadWorkflowMaterial(t, handler, operator, path+"/attachments", "classification_report")
	sent := decodeWorkflow(t, hit(operator, "POST", path+"/submit",
		map[string]int64{"expectedVersion": draft.Version + 2}, 200), "pending_initial")
	review := "/api/v1/filings/" + draft.ID + "/review-actions"
	decision := map[string]any{"decision": "approve", "expectedVersion": sent.Version}
	first := decodeWorkflow(t, hit(local, "POST", review, decision, 200), "pending_final")
	decision["expectedVersion"], decision["filingIndustry"] = first.Version, "其他"
	hit(city, "POST", review, decision, 200)
	var result struct{ Number, Status string }
	body := hit(operator, "GET", path, nil, 200).Body.Bytes()
	if err := json.Unmarshal(body, &result); err != nil || result.Status != "approved" ||
		!strings.HasPrefix(result.Number, geoarea.CityCodeForArea(area)+"99") {
		t.Fatalf("首报审核结果或发号归属错误 %+v %v", result, err)
	}
}
