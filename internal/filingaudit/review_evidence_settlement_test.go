package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestEvidenceGateRuntimeReceipt 用途 用真实字段规划器验证未序列化的本地待核可阻止模型误通过。
// 参数 t 为原件、规则和终审明细测试上下文。
// 返回值 无。
func TestEvidenceGateRuntimeReceipt(t *testing.T) {
	docs := []Document{interconnectionTestForm("无", "第 15 段", 1),
		interconnectionTestReport("另一业务系统", "本系统通过专线与资产管理系统连接。")}
	plan := PlanInterconnectionSubchecks(docs, nil)
	if len(plan) != 1 || plan[0].Status != "insufficient_evidence" {
		t.Fatal("缺少原件待核")
	}
	local := plan[0]
	ai := local
	ai.ScopeKey, ai.Status, ai.partial = "model", "checked", false
	ai.Evidence = slices.Clone(local.Evidence)
	slices.Reverse(ai.Evidence)
	ai.Evidence[0].Quote = "报告写明" + ai.Evidence[0].Quote
	checks := []Result{{RuleID: local.RuleID, Status: "pass"}}
	cov := &Coverage{Subchecks: []AuditSubcheck{ai, local}, RuleExecutions: []RuleExecution{{RuleID: local.RuleID, Status: "checked"}}}
	ReconcileTerminalAuditSummary(checks, cov, docs)
	if len(cov.Subchecks) != 1 || cov.Subchecks[0].Status != "insufficient_evidence" ||
		checks[0].Status != "manual" || cov.RuleExecutions[0].Status != "insufficient_evidence" {
		t.Errorf("本地待核未生效，明细 %d，规则 %s，执行 %s", len(cov.Subchecks), checks[0].Status, cov.RuleExecutions[0].Status)
	}
	recordRequiredFieldGaps(cov)
	if len(cov.Gaps) == 0 || cov.classifyReviewGaps() {
		t.Error("已定位的双边业务待核被归类为技术未完成")
	}
	spec := checkpointRegistration{RuleID: local.RuleID, CheckpointID: local.Key}
	receipt, ok := semanticPairReceipt(spec, semanticObject{documents: docs})
	if !ok || receipt.result.Status != "manual" || len(receipt.result.Evidence) != 2 {
		t.Error("已取证的相反声明不应再交由模型放行")
	}
}

// TestEvidenceGateSupplement 用途 验证表六仅能补证同一对象的报告单位责任。
// 参数 t 为两个近似名称与同名正例的字段审核上下文。
// 返回值 无。
func TestEvidenceGateSupplement(t *testing.T) {
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>表二（1/1）定级对象情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{{"01定级对象名称", "甲市公共图书管理服务系统"}})
	markup.WriteString(`</w:tbl><w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&markup, [][]string{{"04 数据安全责任部门", "资料部", "05 数据安全负责人", "测试员"}})
	markup.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, markup.String())
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	spec := checkpointRegistration{RuleID: carriedDataRuleID, CheckpointID: reportDataResponsibilityField, Mode: aiExtract, Bundle: bundleE, Trigger: onReport, ReportCheck: "R04-04"}
	for _, tc := range []struct{ name, want string }{{"甲市公共图书管理服务系统", "pass"}, {"乙市公共图书管理服务系统", "manual"}} {
		r := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: wordLines([]string{
			"定级对象名称：" + tc.name, "（一）责任主体", "合成公共服务单位为该定级对象的定级责任单位，承担定级对象的网络安全和数据安全保护责任。", "（四）承载数据", "本系统处理订单数据。",
		})}
		job := semanticJob{compact: true, owner: "o", docs: []Document{doc, r}, checks: []checkpointRegistration{spec}, sources: model.semanticSources(r, "o")}
		replies := semanticJobReceipts(job, semanticReply{Checks: map[string]semanticModelItem{
			reportDataResponsibilityField: {aiItem: aiItem{Status: "manual"}},
		}})
		got := replies[0].result
		coverage := &Coverage{Status: "complete"}
		_, err := reconcileSemanticJobs([]semanticJob{job}, []semanticOutcome{{receipts: replies}}, coverage, true)
		if err != nil || coverage.classifyReviewGaps() || len(coverage.Subchecks) != 1 ||
			tc.want == "manual" && (len(coverage.Gaps) != 1 || coverage.Gaps[0].ReviewKind != "material") {
			t.Errorf("补证回执分类异常 %s %v", tc.want, err)
		}
		if got.Status != tc.want || (tc.want == "manual" && (len(got.Evidence) != 1 || got.Evidence[0].AttachmentID != "report")) {
			t.Errorf("%s 应为 %s，实际 %s，引文 %d", tc.name, tc.want, got.Status, len(got.Evidence))
		}
	}
}

// TestEvidenceGateHistory 用途 仅合并与仍在册的双侧名称差异同源的历史重复提醒。
// 参数 t 为历史结论变更测试上下文。
// 返回值 无。
func TestEvidenceGateHistory(t *testing.T) {
	refs := []Evidence{{AttachmentID: "f", Location: "第 3 段", Quote: "甲市平台"}, {AttachmentID: "r", Location: "第 9 段", Quote: "乙市平台"}}
	owner := AuditConclusion{Conclusion: "defect", Domain: "system", RuleIDs: []string{SystemInformationRuleID}, CheckKey: "core_object_name", Evidence: refs, Reason: "对象名称不一致"}
	recap := AuditConclusion{Conclusion: "pending", RuleIDs: owner.RuleIDs, Sources: []string{"summary"}, Reason: "系统名称存在明确差异。"}
	assoc := recap
	assoc.CheckKey, assoc.Reason, assoc.Evidence = reportConclusionNameField, reportConclusionNameAssociationPending, refs
	human := assoc
	human.Sources = []string{"human"}
	old := []AuditConclusion{recap, owner, assoc, human}
	c := Coverage{Conclusions: []AuditConclusion{owner}}
	c.ComparePreviousConclusions(old)
	diff := c.ConclusionDiff
	if diff.PreviousTotal != 2 || diff.Matched != 1 || len(diff.Unverified) != 1 || !slices.Contains(diff.Unverified[0].Sources, "human") || diff.Fixed != 0 {
		t.Errorf("历史对账应只保留独立意见，原有 %d，未核 %d", diff.PreviousTotal, len(diff.Unverified))
	}
	if old[0].CheckKey != "" || old[1].Reason != owner.Reason {
		t.Fatal("历史记录被改写")
	}
	c.Conclusions = nil
	c.ComparePreviousConclusions(old)
	if len(c.ConclusionDiff.Unverified) != 4 {
		t.Error("当前没有同源问题，不能消除历史记录")
	}
}

// TestEvidenceGateBoundary 用途 验证边界与服务范围已取证的差异进入待核，并保留技术失败。
// 参数 t 为跨章窗口及终审覆盖测试上下文。
// 返回值 无。
func TestEvidenceGateBoundary(t *testing.T) {
	pair := reviewRelation{"service_boundary", "系统边界与服务对象", "R02", "R03"}
	const left = "安全网关和内部网络为本次定级对象的范围。"
	const right = "平台为全市师生提供阅读服务。"
	const users = "平台为校内工作人员提供借阅、归还等功能模块。"
	for _, tc := range []struct{ broken, missing, truncated, otherReport bool }{
		{}, {broken: true}, {missing: true}, {truncated: true}, {otherReport: true},
	} {
		w := relationWindow{Pairs: []reviewRelation{pair}, incomplete: map[string]bool{pair.Key: tc.truncated}, Sources: []relationSource{
			{"a", "R02", left, Evidence{AttachmentID: "r", Location: "第 3 段"}},
			{"b", "R03", right, Evidence{AttachmentID: "r", Location: "第 6 段"}},
			{"c", "R10", users, Evidence{AttachmentID: "r", Location: "第 20 段"}},
		}}
		receipt := relationReceipt{Key: pair.Key, Result: "scope_difference", Basis: "comparison", Left: aiCitation{"a", left}, Right: aiCitation{"b", right}}
		want := 3
		if tc.otherReport {
			w.Sources[2].ref.AttachmentID = "other"
			want = 2
		}
		if tc.broken {
			receipt.Left.Quote = "未在原文出现的边界"
		}
		if tc.missing {
			w.Sources[1].ref.Location = ""
		}
		raw, err := json.Marshal(map[string]any{"reviews": []relationReceipt{receipt}})
		if err != nil {
			t.Fatal(err)
		}
		plan := relationWindowPlan{window: w, items: map[string]ComprehensiveItem{}}
		w.verify("o", raw, &plan.current)
		out := ComprehensiveReview{Status: "complete", RelationWindows: map[string]RelationWindowReceipt{}}
		plan.appendTo(&out)
		out.Finalize(nil, &Coverage{Status: "complete"}, 1)
		if tc.broken || tc.missing || tc.truncated {
			if out.Status != "partial" || !out.RelationRetryable || len(out.Items) != 0 {
				t.Errorf("技术缺口被隐藏 %+v", tc)
			}
			continue
		}
		doc := Document{Kind: report, AttachmentID: "r"}
		for _, source := range w.Sources {
			doc.Lines = append(doc.Lines, Line{Location: source.ref.Location, Text: source.Text})
		}
		cards := out.publishComprehensive(nil, newConclusionSourceIndex([]Document{doc}))
		if len(cards) != 1 || len(cards[0].Evidence) != want {
			t.Error("未生成带完整出处的边界核验卡片")
		}
		if out.Status != "complete" || out.RelationRetryable || len(out.Items) != 1 || out.Items[0].Status != "pending" || len(out.Items[0].Evidence) != want {
			t.Errorf("应仅发布同报告实证供复核，状态 %s，限制 %v", out.Status, out.Limitations)
		}
	}
}

// TestEvidenceGateZones 用途 仅用当前部署原句核对带平台或架构限定的图示分区。
// 参数 t 为含不同地域、否定、歧义与跨句拼接的对照样本。
// 返回值 无。
func TestEvidenceGateZones(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		ok         bool
	}{
		{"业务网（甲市政务云）", "业务网络部署在甲市电子政务云，设有服务节点。", true},
		{"局域网（超融合架构）", "本地网络服务器采用超融合架构部署。", true},
		{"业务网（乙市政务云）", "业务网络部署在甲市电子政务云。", false},
		{"业务网（甲市政务云）", "业务网络部署在甲市电子政务云备份区。", false},
		{"业务网（甲市政务云）", "业务网络部署在甲市政务云、乙市政务云。", false},
		{"业务网（甲市政务云）", "其他业务网络部署在甲市电子政务云。", false},
		{"业务网（甲市政务云）", "业务网络拟部署在甲市电子政务云。", false},
		{"业务网（甲市政务云）", "业务网络部署在甲市政务云。业务网络部署在乙市政务云。", false},
		{"局域网（超融合架构）", "本地网络未采用超融合架构。", false},
		{"局域网（超融合架构）", "本地网络部署在机房。存储服务器采用超融合架构部署。", false},
	} {
		_, ok := topologyZoneEvidence(topologyReceiptFixture(tc.text), tc.name)
		if ok != tc.ok {
			t.Errorf("区域 %s 在 %s 匹配为 %t", tc.name, tc.text, ok)
		}
	}
}

// TestEvidenceGateZoneMembers 用途 核对图上带限定的分区，设备必须在同一句中有明确归属。
// 参数 t 为成员原文、其他网络与实际编号的对照样本。
// 返回值 无。
func TestEvidenceGateZoneMembers(t *testing.T) {
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{"业务网络部署于甲市云平台，业务网络内包含应用服务器01。", true},
		{"业务网络部署于甲市云平台，办公网络内包含应用服务器01。", false},
		{"业务网络部署于甲市云平台，业务网络内包含应用服务器02。", false},
		{"业务网络部署于甲市云平台。业务网络内包含应用服务器01。", false},
		{"业务网络部署于甲市云平台，业务网络内包含应用服务器01。业务网络部署在乙市云平台。", false},
	} {
		item := topologyContainment(topologyReceiptFixture(tc.body), "业务网（甲市云平台）", "应用服务器01")
		if (item.Status == "checked") != tc.ok || tc.ok && len(item.Evidence) != 2 {
			t.Errorf("归属核验错误 %s %s", tc.body, item.Status)
		}
	}
}

// TestEvidenceGateBoundaryAlias 用途 边界位置与设备类别的不同称谓需要核对同一实例。
// 参数 t 为边界设备同类名称回执的上下文。
// 返回值 无。
func TestEvidenceGateBoundaryAlias(t *testing.T) {
	const body = "系统边界设备为边界防火墙。"
	job := topologyReceiptFixture(body)
	item := topologyVisionItem{Dimension: "boundary", Status: "conflict", Observed: "图中边界防护为下一代防火墙，未标为边界防火墙", Citation: aiCitation{job.sources[0].Prompt.ID, body}}
	rows := verifyTopologyDimensions(job, []topologyVisionItem{item})
	if len(rows) != 1 || rows[0].Status != "insufficient_evidence" || len(rows[0].Evidence) != 2 || !strings.Contains(rows[0].Message, "同一台") {
		t.Error("同类异名需保留双侧出处并核实实例，不能判为一致或冲突")
	}
}
