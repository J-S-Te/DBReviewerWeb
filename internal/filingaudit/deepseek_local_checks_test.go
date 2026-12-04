package filingaudit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
)

// TestBatchRoutesProvenFilingFieldsLocally 用途 验证相同正式规则下已结清和缺证字段仍各自处理。
// 参数 t 为合成备案表与本地模型服务的测试上下文。
// 返回值 无。
func TestBatchRoutesProvenFilingFieldsLocally(t *testing.T) {
	doc := identityWordFixture(t, [][]string{
		{"02", "统一社会信用代码", ""},
		{"05", "行政区划代码", "0576"},
		{"11", "隶属关系", "□01中央 ☑02省 □03地 □04县 □09其他"},
	}, "合成系统")
	doc.Lines = append(doc.Lines,
		Line{Location: "第 101 段", Text: "表三 定级对象定级情况"},
		Line{Location: "第 102 段", Text: "定级时间：2026年10月22日"},
		Line{Location: "第 103 段", Text: "填表日期：2026年10月23日"},
	)
	var documents, summaries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkLocalAuditRequest(t, w, r, &documents, &summaries)
	}))
	defer server.Close()

	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	batch, err := model.AssessBatch(t.Context(), []Document{doc}, Unit{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if documents.Load() == 0 || summaries.Load() == 0 {
		t.Fatal("应当实测逐件请求及终审请求")
	}
	if !slices.ContainsFunc(batch.Checks, func(result Result) bool {
		return result.RuleID == "classification_date" && result.Status == "fail" &&
			slices.ContainsFunc(result.findings, func(finding reviewFinding) bool {
				return finding.Field == "filing_form_dates" && len(finding.Evidence) == 2
			})
	}) {
		t.Fatalf("模型未复核该字段时仍须发布本地日期缺陷：%+v", batch.Checks)
	}
}

// checkLocalAuditRequest 用途 验证同一模型请求内确定字段与待查字段的精确范围。
// 参数 t、w、r 为测试上下文、模型响应及请求，documents、summaries 记录已覆盖的请求阶段。
// 返回值 无。
func checkLocalAuditRequest(t *testing.T, w http.ResponseWriter, r *http.Request,
	documents, summaries *atomic.Int32,
) {
	t.Helper()
	var wire struct {
		Messages []struct{ Content json.RawMessage }
	}
	if json.NewDecoder(r.Body).Decode(&wire) != nil || len(wire.Messages) != 2 {
		t.Error("未收到期望的模型请求")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	body := wire.Messages[1].Content
	var parts []aiContent
	var plain string
	switch {
	case json.Unmarshal(body, &parts) == nil && len(parts) == 1:
		plain = parts[0].Text
	case json.Unmarshal(body, &plain) != nil:
		t.Error("模型输入无法解码")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	type scopedField struct {
		RuleID, Field, Status string
		SourceIDs             []string
	}
	var input struct {
		LocalChecks []scopedField
		Rules       []Rule
		Sources     []promptSource
		FileReviews json.RawMessage
	}
	if json.Unmarshal([]byte(plain), &input) != nil {
		t.Error("模型输入正文格式无效")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(input.FileReviews) == 0 {
		documents.Add(1)
	} else {
		summaries.Add(1)
	}
	for _, check := range input.LocalChecks {
		if check.Field == "filing_unit_credit_code" || len(check.SourceIDs) == 0 {
			t.Errorf("缺证字段不得退出待审范围：%+v", check)
		}
	}
	for _, field := range []string{"district_code", "filing_affiliation", "filing_form_dates"} {
		if !slices.ContainsFunc(input.LocalChecks, func(check scopedField) bool {
			return check.Field == field
		}) {
			t.Errorf("未把已核字段 %s 标记为本地完成，终审=%t", field, len(input.FileReviews) != 0)
		}
	}
	if !slices.ContainsFunc(input.Rules, func(rule Rule) bool { return rule.ID == UnitInformationRuleID }) {
		t.Error("缺证的信用代码仍属于系统信息和单位信息待审范围")
	}
	writeScopedFixture(w, input.Rules, false)
}

// TestLocalAuditReferencesKeepPhysicalScope 用途 防止已知字段跨分册、位置或摘录误用于其他事项。
// 参数 t 为同附件两个合成原件范围的测试上下文。
// 返回值 无。
func TestLocalAuditReferencesKeepPhysicalScope(t *testing.T) {
	first := Document{FileName: "合成合订.docx", AttachmentID: "bundle", ScopeID: "form-a"}
	other := first
	other.ScopeID = "form-b"
	ref := first.evidenceAt("第 2 段", "0576")
	wrongScope := aiSource(1, other, ref.Location)
	wrongScope.Prompt.Text = "行政区划代码：0576"
	wrongValue := aiSource(2, first, ref.Location)
	wrongValue.Prompt.Text = "行政区划代码：0577"
	right := aiSource(3, first, ref.Location)
	right.Prompt.Text = "行政区划代码：0576"

	sources := []preparedSource{wrongScope, wrongValue}
	if ids := localAuditSourceIDs([]Evidence{ref}, sources); len(ids) != 0 {
		t.Fatalf("其他分册或实填值不一致的证据不能结清当前事项：%v", ids)
	}
	if ids := localAuditSourceIDs([]Evidence{ref}, append(sources, right)); !slices.Equal(ids, []string{"S3"}) {
		t.Fatalf("本地结论必须限定到原件实际值和分册：%v", ids)
	}
}

// TestAuditPlanKeepsTableSixCaptionProof 用途 验证表六顺序号进入字段台账并保留实际标题。
// 参数 t 为两张合成数据摸底调查表的测试上下文。
// 返回值 无。
func TestAuditPlanKeepsTableSixCaptionProof(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "table-six", FileName: "合成备案表.docx",
		Lines: wordLines([]string{"表六（1/1）数据摸底调查表", "数据名称", "甲",
			"表六（2/2）数据摸底调查表", "数据名称", "乙"})}
	doc.Lines[1].FormRow = fixtureFormRow(doc, 6, 1, 2)
	doc.Lines[4].FormRow = fixtureFormRow(doc, 6, 4, 5)
	doc.Lines[4].FormRow.Page++
	receipt := identityReceipt(t, PlanAuditSubchecks([]Document{doc}, Unit{}),
		filingDataCaptionField, "issue_found")
	if len(receipt.Evidence) != 2 || receipt.Evidence[1].Quote != doc.Lines[3].Text {
		t.Fatalf("表六编号应保留真实标题证据：%+v", receipt)
	}
}
