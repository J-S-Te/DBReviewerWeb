package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestIndependentCommissionDate 用途 确认建设与投运日期同段时独立取证，歧义不得自动通过。
// 参数 t 为报告日期精度与原文角色测试上下文。
// 返回值 无。
func TestIndependentCommissionDate(t *testing.T) {
	spec := checkpointRegistration{"classification_date", "report_commission_date", aiExtract, bundleA, onReport, "R01"}
	for _, tc := range []struct {
		body string
		pass bool
	}{
		{"建设时间：2024年8月。实际投入运行日期：2025年3月9日。", true},
		{"本系统于2025年3月9日正式投运。建设时间：2024年8月。", true},
		{"建设时间：2024年8月2日。实际投入运行日期：2025年3月。", false},
		{"实际投运日期：2025年3月9日。实际投运日期：2025年4月1日。", false},
		{"建设时间：2024年8月。", false},
	} {
		doc := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx", Lines: wordLines([]string{"R01 责任主体", tc.body})}
		got, ok := localSemanticReceipt(spec, semanticObject{documents: []Document{doc}})
		if ok != tc.pass || ok && (got.result.Status != "pass" ||
			len(got.result.Evidence) != 1 || strings.Contains(got.result.Evidence[0].Quote, "建设")) {
			t.Errorf("%s，投运回执 = %+v", tc.body, got.result)
		}
	}
}

// TestIndependentDateRoleGate 用途 防止模型以建设月份冒充投运月，同时保留真正缺日的提醒。
// 参数 t 为两种模型协议的字段验收测试上下文。
// 返回值 无。
func TestIndependentDateRoleGate(t *testing.T) {
	spec := checkpointRegistration{"classification_date", "report_commission_date", aiExtract, bundleA, onReport, "R01"}
	doc := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx", Lines: wordLines([]string{
		"R01 责任主体", "建设时间：2024年8月。实际投入运行日期：2025年3月。",
	})}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	job := semanticJob{owner: "a", docs: []Document{doc}, sources: model.semanticSources(doc, "a")}
	truth := true
	for _, compact := range []bool{false, true} {
		job.compact = compact
		var raw []json.RawMessage
		for _, fact := range []semanticFact{
			{"2024年8月", &truth, "建设时间：2024年8月", job.sources[1].Prompt.ID},
			{"2025年3月", &truth, "实际投入运行日期：2025年3月", job.sources[1].Prompt.ID},
		} {
			b, err := json.Marshal(fact)
			if err != nil {
				t.Fatal(err)
			}
			raw = append(raw, b)
		}
		got, facts := semanticFactReceipt(spec, raw, job, indexPreparedSources(job.sources))
		if len(facts) != 1 || got.result.Status != "manual" || !strings.Contains(got.result.Message, "2025年3月") {
			t.Errorf("compact=%t, 需仅报告实际投运月缺日，收到 %+v", compact, got.result)
		}
	}
}

// TestIndependentFieldGapDoesNotFailRule 用途 验证单个行业证明不足不会造成整条单位信息执行失败。
// 参数 t 为同一备案表中本地勾选与语义缺口的联合测试上下文。
// 返回值 无。
func TestIndependentFieldGapDoesNotFailRule(t *testing.T) {
	doc := unitSelectionTestDoc("□")
	spec := checkpointRegistration{RuleID: UnitInformationRuleID,
		CheckpointID: "filing_industry_identity", Mode: aiSemantic, Trigger: onBoundUnit}
	job := semanticJob{compact: true, docs: []Document{doc}, checks: []checkpointRegistration{spec}}
	invalid := Result{RuleID: spec.RuleID, Status: "manual", Message: invalidEvidenceMessage}
	outcome := semanticOutcome{receipts: []semanticReceipt{{spec: spec, result: invalid}}}
	cov := &Coverage{Subchecks: planIdentitySubchecks(job.docs, Unit{Name: "某银行"})}
	checks, err := reconcileSemanticJobs([]semanticJob{job}, []semanticOutcome{outcome}, cov, true)
	if err != nil {
		t.Fatal(err)
	}
	_, missing, _ := ModelRuleReceipts(checks)
	if slices.ContainsFunc(missing, func(rule Rule) bool { return rule.ID == spec.RuleID }) {
		t.Error("已审核的字段缺证被扩大为整条规则未执行")
	}
	if !slices.ContainsFunc(missing, func(rule Rule) bool { return rule.ID == "assets" }) {
		t.Error("真正缺失的规则必须保留")
	}
	ReconcileTerminalAuditSummary(checks, cov, job.docs)
	issues := PublishTerminalAuditIssues(checks, cov, job.docs)
	cards := BuildAuditConclusionsWithResults(cov, issues, checks, doc)
	n := 0
	for _, card := range cards {
		if card.Conclusion != "pending" || auditConclusionRule(card) != spec.RuleID {
			continue
		}
		if card.Reason == invalidEvidenceMessage {
			t.Error("行业原件可定位时不应再出现空占位")
		}
		if strings.Contains(card.Reason, "行业类别") && HasDirectQuote(card.Evidence) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("应保留一张实填行业待核，实际 %d", n)
	}
}

// TestIndependentTopologyValidation 用途 区分有效的部分图文核验与缺少可用证据的响应。
// 参数 t 为本地模拟视觉接口、维度覆盖与卡片验证上下文。
// 返回值 无。
func TestIndependentTopologyValidation(t *testing.T) {
	job := topologyReceiptFixture("业务区部署业务交换机。")
	raw := `{"devices":[{"name":"业务交换机"}],"items":[
        {"dimension":"deployment","status":"match","observed":"业务区部署业务交换机",
         "citation":{"sourceId":"r02-10","quote":"业务区部署业务交换机"}},
        {"dimension":"links","status":"unreadable"},
        {"dimension":"boundary","status":"unreadable"},
        {"dimension":"zones","status":"unreadable"}]}`
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		choice := map[string]any{"finish_reason": "stop", "message": map[string]string{"content": raw}}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{choice}})
	}))
	defer provider.Close()
	model := newDeepSeek(DeepSeekConfig{Model: "fixture", TimeoutSeconds: 2}, "fixture")
	model.endpoint = provider.URL
	var usage Usage
	ctx := WithUsageObserver(WithTargetImageAuthorization(t.Context()), func(_ context.Context, u Usage) { usage = u })
	out, err := model.runTargetVision(ctx, job, nil)
	if err != nil || usage.Validation != "valid" || out.Status != "" || len(out.details) < 2 {
		t.Fatalf("独立回执与整图结论混淆 %s %s %d %v", usage.Validation, out.Status, len(out.details), err)
	}
	cov := &Coverage{Subchecks: out.details}
	if !settleTopologyImageCoverage(cov, job.doc, job.image) || len(cov.Gaps) != 1 ||
		strings.Contains(cov.Gaps[0].Reason, "部署") || !strings.Contains(cov.Gaps[0].Reason, "设备数量") ||
		!strings.Contains(cov.Gaps[0].Reason, "设备连线") {
		t.Fatalf("未核范围不正确 %+v", cov.Gaps)
	}
}

// TestIndependentTopologyCountScope 用途 先前登记的核数范围不能否决同图已验明的数量，也不能重复提示。
// 参数 t 为带数量原文及同图核数任务的测试上下文。
// 返回值 无。
func TestIndependentTopologyCountScope(t *testing.T) {
	job := topologyReceiptFixture("业务区部署业务交换机两台。")
	job.doc.TargetImages = []Image{job.image}
	plan := plannedTopologyCounts(job.doc)
	if len(plan) != 1 {
		t.Fatal("未登记图像范围")
	}
	name := targetImageReceipt(job, topologyAssetIdentityField, "名称", "业务交换机", "名称一致", "", nil, []Evidence{job.sources[0].Ref})
	name.ScopeKey = "device"
	count := targetImageReceipt(job, topologyAssetCountField, "数量", "业务交换机两台",
		"数量一致", "", nil, []Evidence{job.sources[0].Ref})
	count.ScopeKey = name.ScopeKey
	for _, known := range []bool{true, false} {
		cov := &Coverage{Subchecks: []AuditSubcheck{plan[0], name}}
		if known {
			cov.Subchecks = append(cov.Subchecks, count)
		}
		settleTopologyImageCoverage(cov, job.doc, job.image)
		mentions := 0
		for _, item := range cov.Subchecks {
			if item.Key == topologyAssetCountField && item.Status == "insufficient_evidence" {
				mentions++
			}
		}
		for _, gap := range cov.Gaps {
			if strings.Contains(gap.Reason, "设备数量") {
				mentions++
			}
		}
		if known && mentions != 0 || !known && mentions != 1 {
			t.Errorf("同图数量已核=%t，缺口重复出现 %d 次", known, mentions)
		}
		if len(cov.Gaps) != 1 || !strings.Contains(cov.Gaps[0].Reason, "设备连线") {
			t.Error("名称和数量不代表连线已核")
		}
	}
}

// TestIndependentTopologyRejectsInvalidClaims 用途 防止部分可用被扩大为缺证、错引、重复维度均有效。
// 参数 t 为未提交有效图文凭证的测试上下文。
// 返回值 无。
func TestIndependentTopologyRejectsInvalidClaims(t *testing.T) {
	job := topologyReceiptFixture("业务区部署业务交换机。")
	for _, raw := range []string{
		`{"items":[
        {"dimension":"zones","status":"unreadable"},
        {"dimension":"deployment","status":"unreadable"},
        {"dimension":"links","status":"unreadable"},
        {"dimension":"boundary","status":"unreadable"}]}`,
		`{"items":[
        {"dimension":"deployment","status":"match","observed":"交换机",
         "citation":{"sourceId":"r02-10","quote":"业务区部署业务交换机"}},
        {"dimension":"links","status":"match","observed":"直连",
         "citation":{"sourceId":"r02-10","quote":"缺少引文"}},
        {"dimension":"zones","status":"unreadable"},
        {"dimension":"boundary","status":"unreadable"}]}`,
		`{"items":[
        {"dimension":"deployment","status":"match","observed":"交换机",
         "citation":{"sourceId":"r02-10","quote":"业务区部署业务交换机"}},
        {"dimension":"links","status":"unreadable"},
        {"dimension":"links","status":"unreadable"},
        {"dimension":"boundary","status":"unreadable"}]}`,
	} {
		out := verifyTargetVision(job, []byte(raw))
		if out.dimensionsReported || out.Status != "" {
			t.Errorf("异常维度被接受 %s", raw)
		}
	}
}

// TestIndependentIndustryScope 用途 验证待核同文不能跨材料、跨对象或跨字段合并。
// 参数 t 为同栏授权范围、实际选项及证据隔离的测试上下文。
// 返回值 无。
func TestIndependentIndustryScope(t *testing.T) {
	ref := Evidence{AttachmentID: "form", ScopeID: "one", FileName: "报告表.docx", Location: "第 12 段", Quote: "☑选项"}
	first := AuditConclusion{Conclusion: "pending", Reason: "核对行业依据", CheckKey: "filing_industry_identity",
		RuleIDs: []string{UnitInformationRuleID}, Evidence: []Evidence{ref}}
	second := first
	second.CheckKey = unitIndustrySelection.field
	if !sameIndustryProofRequest(first, second) {
		t.Fatal("同格同一待办应合并")
	}
	for _, field := range []string{"对象", "材料", "字段", "缺陷", "不同原因"} {
		candidate := second
		candidate.Evidence = []Evidence{ref}
		switch field {
		case "对象":
			candidate.Evidence[0].ScopeID = "two"
		case "材料":
			candidate.Evidence[0].AttachmentID = "another"
		case "字段":
			candidate.CheckKey = unitTypeSelection.field
		case "缺陷":
			candidate.Conclusion = "defect"
		case "不同原因":
			candidate.Reason = "核对行业多选"
		}
		if sameIndustryProofRequest(first, candidate) {
			t.Errorf("误合并 %s", field)
		}
	}
}
