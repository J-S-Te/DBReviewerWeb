package implementations

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

type checkedImplementation struct {
	ReportVersion    int64
	FilingVersion    *int64
	MaterialRevision *int64
	Findings         []struct {
		RuleID   string
		Status   string
		Evidence *struct{ AttachmentID, FileName string }
	}
}

// TestImplementationMaterialPrecheck 验证预检读取当前备案材料、按分类去重并拒绝旧报备版本。
// 参数 t 为隔离 PostgreSQL 测试上下文。
// 返回值 无。
func TestImplementationMaterialPrecheck(t *testing.T) {
	pool := isolatedImplementationPool(t)
	mux := implementationTestMux(pool)
	filing := implementationTestFiling(t, pool, "PRECHECK-MATERIAL", approved)
	other := implementationTestFiling(t, pool, "PRECHECK-OTHER", approved)
	form := testInput(filing, routine)
	record := decodeResponse[mutation](t, callImplementation(mux, "POST", path, form), 201)
	target := fmt.Sprintf("%s/%s/precheck?expectedVersion=%d", path, record.ID, record.Version)
	addImplementationPrecheckMaterial(t, pool, filing, "filing_form", "旧备案表.pdf")
	selected := addImplementationPrecheckMaterial(t, pool, filing, "filing_form", "新备案表.pdf")
	addImplementationPrecheckMaterial(t, pool, other, "classification_report", "他方定级报告.pdf")
	result := decodeResponse[checkedImplementation](t, callImplementationPrecheck(mux, target, nil), 200)
	if result.ReportVersion != record.Version || result.FilingVersion == nil || *result.FilingVersion != 1 ||
		result.MaterialRevision == nil || *result.MaterialRevision != 2 {
		t.Fatalf("预检未绑定当前版本：%+v", result)
	}
	assertImplementationFinding(t, result, "filing_form", "pass", selected)
	assertImplementationFinding(t, result, "classification_report", "warning", "")
	latest := addImplementationPrecheckMaterial(t, pool, filing, "classification_report", "本案定级报告.pdf")
	result = decodeResponse[checkedImplementation](t, callImplementationPrecheck(mux, target, nil), 200)
	assertImplementationFinding(t, result, "classification_report", "pass", latest)
	if *result.MaterialRevision != 3 {
		t.Fatalf("材料更新后仍出现旧结果：%+v", result)
	}
	current := decodeResponse[detail](t, callImplementation(mux, "GET", path+"/"+record.ID, nil), 200)
	history := decodeResponse[eventPage](t, callImplementation(mux, "GET", path+"/"+record.ID+"/history", nil), 200)
	if current.Version != record.Version || current.Status != record.Status || len(history.Items) != 1 {
		t.Fatalf("预检写入了状态或历史：%+v %+v", current, history)
	}
	if !current.CanPrecheck {
		t.Fatal("监管详情应提供预检入口")
	}
	form.Plan = "补充实施计划"
	decodeResponse[mutation](t, callImplementation(mux, "PATCH", path+"/"+record.ID,
		patchInput{input: form, ExpectedVersion: record.Version}), 200)
	assertImplementationPrecheckError(t, mux, target, nil, 409, "stale_version")
}

// TestImplementationPrecheckScopes 验证预检只向发起方和监管开放，并校验备案材料的独立归属。
// 参数 t 为隔离 PostgreSQL 测试上下文。
// 返回值 无。
func TestImplementationPrecheckScopes(t *testing.T) {
	pool := isolatedImplementationPool(t)
	mux := operatorImplementationTestMux(pool)
	filing := implementationTestFiling(t, pool, "PRECHECK-SCOPE", approved)
	evidence := addImplementationPrecheckMaterial(t, pool, filing, "filing_form", "备案表.pdf")
	form := testInput(filing, routine)
	institutionReport := createInstitutionImplementation(t, mux, form)
	institutionTarget := institutionalPath + "/" + institutionReport.ID + "/precheck" + firstImplementationScope()
	institutionTarget += "&expectedVersion=1"
	operatorScope := operatorImplementationScope(operatorTestOrganization) + "&expectedVersion=1"
	visible := decodeResponse[detail](t, callImplementation(mux, "GET", operatorPath+"/"+institutionReport.ID+
		operatorImplementationScope(operatorTestOrganization), nil), 200)
	if visible.CanPrecheck {
		t.Fatalf("非发起方详情展示了预检入口：%+v", visible)
	}
	assertImplementationPrecheckError(t, mux, operatorPath+"/"+institutionReport.ID+"/precheck"+operatorScope,
		nil, 404, "not_found")
	result := decodeResponse[checkedImplementation](t, callImplementationPrecheck(mux, institutionTarget, nil), 200)
	assertImplementationFinding(t, result, "filing_form", "pass", evidence)
	form.Type, form.AssessmentOrg = change, replacementInstitution
	operatorReport := createOperatorImplementation(t, mux, form)
	operatorTarget := operatorPath + "/" + operatorReport.ID + "/precheck" + operatorScope
	result = decodeResponse[checkedImplementation](t, callImplementationPrecheck(mux, operatorTarget, nil), 200)
	assertImplementationFinding(t, result, "filing_form", "pass", evidence)
	assertImplementationPrecheckError(t, mux, institutionalPath+"/"+operatorReport.ID+"/precheck?expectedVersion=1&institution="+replacementInstitution,
		nil, 404, "not_found")
	setOperatorFilingField(t, pool, "UPDATE business_cases SET assessment_org='其他测评机构' WHERE id=$1", filing)
	result = decodeResponse[checkedImplementation](t, callImplementationPrecheck(mux, institutionTarget, nil), 200)
	if result.FilingVersion != nil || result.MaterialRevision != nil {
		t.Fatalf("返回了外部机构备案版本：%+v", result)
	}
	assertImplementationFinding(t, result, "filing_materials", "unavailable", "")
	assertImplementationFinding(t, result, "filing_registration", "unavailable", "")
	for _, finding := range result.Findings {
		if finding.Evidence != nil {
			t.Fatalf("泄漏了外部机构备案证据：%+v", finding)
		}
	}
	assertImplementationPrecheckError(t, mux, operatorPath+"/"+operatorReport.ID+"/precheck"+
		operatorImplementationScope("其他单位")+"&expectedVersion=1", nil, 404, "not_found")
}

// TestImplementationPrecheckInputAndFindings 验证严格查询和历史记录的表单、备案及资质问题。
// 参数 t 为隔离 PostgreSQL 测试上下文。
// 返回值 无。
func TestImplementationPrecheckInputAndFindings(t *testing.T) {
	pool := isolatedImplementationPool(t)
	mux := implementationTestMux(pool)
	filing := implementationTestFiling(t, pool, "PRECHECK-VALIDATION", approved)
	record := decodeResponse[mutation](t, callImplementation(mux, "POST", path, testInput(filing, routine)), 201)
	target := path + "/" + record.ID + "/precheck"
	for _, query := range []string{"", "?expectedVersion=0", "?expectedVersion=xyz",
		"?expectedVersion=1&expectedVersion=1", "?expectedVersion=1&filingId=" + filing} {
		assertImplementationPrecheckError(t, mux, target+query, nil, 400, "validation_error")
	}
	target += "?expectedVersion=1"
	assertImplementationPrecheckError(t, mux, target, map[string]string{"plan": "伪造计划"}, 400, "validation_error")
	setOperatorFilingField(t, pool, "UPDATE business_cases SET system_name='新版系统名',cancelled_at=now(),version=2 WHERE id=$1", filing)
	setOperatorFilingField(t, pool, "UPDATE implementation_reports SET plan='   ',planned_start='10000-01-01',planned_end='10000-01-02' WHERE id=$1", record.ID)
	_, err := pool.Exec(t.Context(), `INSERT INTO directory_parties
		(kind,scope_name,name,code,qualification,valid_until)
		VALUES ('institution','备案测评机构','备案测评机构','DIR-PRECHECK','甲级','2000-01-01')`)
	if err != nil {
		t.Fatal(err)
	}
	result := decodeResponse[checkedImplementation](t, callImplementationPrecheck(mux, target, nil), 200)
	assertImplementationFinding(t, result, "report_fields", "warning", "")
	assertImplementationFinding(t, result, "planned_dates", "warning", "")
	assertImplementationFinding(t, result, "filing_registration", "warning", "")
	assertImplementationFinding(t, result, "filing_identity", "warning", "")
	assertImplementationFinding(t, result, "directory", "warning", "")
}

// TestImplementationPrecheckQuota 验证预检不会消耗额度，已经占用的报备仍使用原份额。
// 参数 t 为隔离 PostgreSQL 测试上下文。
// 返回值 无。
func TestImplementationPrecheckQuota(t *testing.T) {
	pool := isolatedImplementationPool(t)
	mux := implementationTestMux(pool)
	filing := implementationTestFiling(t, pool, "PRECHECK-QUOTA", approved)
	form := testInput(filing, change)
	first := decodeResponse[mutation](t, callImplementation(mux, "POST", path, form), 201)
	second := decodeResponse[mutation](t, callImplementation(mux, "POST", path, form), 201)
	inspection := decodeResponse[mutation](t, callImplementation(mux, "POST", path, form), 201)
	first = performAction(t, mux, first, "submit", "")
	target := path + "/" + inspection.ID + "/precheck?expectedVersion=1"
	result := decodeResponse[checkedImplementation](t, callImplementationPrecheck(mux, target, nil), 200)
	assertImplementationFinding(t, result, "change_quota", "pass", "")
	assertQuota(t, mux, filing, 1)
	performAction(t, mux, second, "submit", "")
	result = decodeResponse[checkedImplementation](t, callImplementationPrecheck(mux, target, nil), 200)
	assertImplementationFinding(t, result, "change_quota", "warning", "")
	first = performAction(t, mux, first, "accept", "")
	first = performAction(t, mux, first, "return_for_correction", "请补充计划。")
	target = fmt.Sprintf("%s/%s/precheck?expectedVersion=%d", path, first.ID, first.Version)
	result = decodeResponse[checkedImplementation](t, callImplementationPrecheck(mux, target, nil), 200)
	assertImplementationFinding(t, result, "change_quota", "pass", "")
	assertQuota(t, mux, filing, 2)
}

// addImplementationPrecheckMaterial 在隔离库保存真实附件元数据及相应材料版本。
// 参数 t、pool 为隔离测试上下文，filing、kind、name 为附件归属、材料分类和文件名。
// 返回值 附件公开标识。
func addImplementationPrecheckMaterial(t *testing.T, pool *pgxpool.Pool, filing, kind, name string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(t.Context(), `WITH revision AS (
		UPDATE business_cases SET material_revision=material_revision+1 WHERE id=$1::uuid RETURNING id
	)
	INSERT INTO case_attachments (case_id,kind,file_name,file_key,size_bytes)
	SELECT id,$2,$3,gen_random_uuid()::text,100 FROM revision RETURNING id::text`, filing, kind, name).
		Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// assertImplementationFinding 核对固定规则的状态及至多一份正确归属的证据。
// 参数 t 为测试上下文，result 为预检结果，rule、status、evidence 为预期规则状态和证据标识。
// 返回值 无。
func assertImplementationFinding(t *testing.T, result checkedImplementation, rule, status, evidence string) {
	t.Helper()
	count := 0
	for _, finding := range result.Findings {
		if finding.RuleID != rule {
			continue
		}
		count++
		if finding.Status != status || (evidence == "" && finding.Evidence != nil) ||
			(evidence != "" && (finding.Evidence == nil || finding.Evidence.AttachmentID != evidence)) {
			t.Fatalf("规则 %s 状态或证据不符：%+v", rule, finding)
		}
	}
	if count != 1 {
		t.Fatalf("规则 %s 出现次数 = %d，结果 %+v", rule, count, result)
	}
}

// assertImplementationPrecheckError 核对无效请求的业务错误，而非路由器缺省错误。
// 参数 t、mux 为测试运行上下文，target、body 为请求，status、code 为预期错误。
// 返回值 无。
func assertImplementationPrecheckError(t *testing.T, mux *http.ServeMux, target string, body any, status int, code string) {
	t.Helper()
	actual := decodeResponse[map[string]string](t, callImplementationPrecheck(mux, target, body), status)
	if actual["code"] != code {
		t.Fatalf("预检错误 = %+v，预期 %s", actual, code)
	}
}

// callImplementationPrecheck 发送正常无请求体查询或专门校验是否拒绝多余请求体。
// 参数 mux 为真实路由，target 为预检路径，body 为可选的无效请求体。
// 返回值 HTTP 响应。
func callImplementationPrecheck(mux *http.ServeMux, target string, body any) *httptest.ResponseRecorder {
	if body != nil {
		return callImplementation(mux, http.MethodGet, target, body)
	}
	output := httptest.NewRecorder()
	mux.ServeHTTP(output, httptest.NewRequest(http.MethodGet, target, nil))
	return output
}
