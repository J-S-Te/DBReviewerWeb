package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestSemanticAssetWireScope 用途 验证表四按已选分支送审，云证明移交视觉后不再携带表四。
// 参数 t 为真实 Word 表格、报告分章与文字请求的测试上下文。
// 返回值 无。
func TestSemanticAssetWireScope(t *testing.T) {
	filing := branchWordFixture(t, "表四 新技术新应用场景", [][]string{
		{"是否采用云计算技术", "√是 □否"}, {"责任主体类型", "□云服务商 √云服务客户"},
		{"云平台基础设施地点", ""}, {"云服务客户运维地点", "应用运维中心"},
		{"是否采用大数据技术", "□是 √否"}, {"大数据平台运维地点", "_____"},
	})
	doc := Document{Kind: report, FileName: "合成报告.docx", AttachmentID: "report", Lines: wordLines([]string{
		"R01 责任主体", "本系统由开发部负责运行维护，信息部为安全主管部门。", "建设资金另计。",
		"R02 定级对象构成", "本系统部署在业务云。",
		"R05 安全责任", "日常网络安全工作由业务部负责落实。", "其他事项另列。",
	})}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture").WithDefaultSemanticBundles()
	job := semanticJob{owner: "a", compact: true, bundle: bundleB, docs: []Document{filing, doc},
		checks: []checkpointRegistration{
			{"assets", "report_physical_environment", aiSemantic, bundleB, onReport, "R02-02"},
			{"assets", "form_report_technology_usage", aiSemantic, bundleB, onPairedObject, "R02-08"},
		}}
	sources := append(model.semanticSources(filing, job.owner), model.semanticSources(doc, job.owner)...)
	job.sources = compactSemanticSources(sources, job)
	var texts []string
	for _, source := range job.sources {
		texts = append(texts, source.Prompt.Text)
	}
	for _, keep := range []string{"应用运维中心", "□是 √否", "负责运行维护", "业务部负责落实", "本系统部署在业务云"} {
		if !strings.Contains(strings.Join(texts, "|"), keep) {
			t.Errorf("遗漏必要的实填或辅助证据 %q，实际 %q", keep, texts)
		}
	}
	for _, drop := range []string{"云平台基础设施地点", "大数据平台运维地点", "建设资金另计。", "其他事项另列。", ""} {
		if slices.Contains(texts, drop) {
			t.Errorf("文字包仍包含不适用内容 %q", drop)
		}
	}
	// 同对象的新技术勾选由本地结清时，最初仅证明任务仍依赖表四。
	job.checks[1] = checkpointRegistration{
		"filing_certificate", "cloud_certificate_content", aiExtract, bundleB, onCloudCustomer, "R02-08",
	}
	job.sources = compactSemanticSources(sources, job)
	job.checks = append(job.checks[:1],
		checkpointRegistration{"assets", "report_network_structure", aiSemantic, bundleB, onReport, "R02-03"},
		checkpointRegistration{"assets", "report_equipment_deployment", aiSemantic, bundleB, onReport, "R02-06"})
	raw, err := model.semanticJobWire(job, Unit{})
	if err != nil {
		t.Fatal(err)
	}
	var wire completionInput
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	prose := wire.Messages[1].Content.(string)
	if containsOne(prose, []string{"应用运维中心", "分别引用原图观察", "可读拓扑图互证", "类别、数量、位置"}) {
		t.Error("只剩报告正文检查时仍发送表四或向文字模型索要图像观察")
	}
	if !strings.Contains(wire.Messages[0].Content.(string), "要求附原句") ||
		!strings.Contains(prose, "资产数量、图中部署和连线另由视觉及本地规则核验") {
		t.Error("缺少逐项引文优先于通用通过码的说明或视觉核验分工")
	}
}

// TestSemanticBoundaryNamesAndDeployment 用途 防止正文同一区域名称异写被通过码掩盖。
// 参数 t 为报告正文、同段异名、人工待核及已核字段的回归上下文。
// 返回值 无。
func TestSemanticBoundaryNamesAndDeployment(t *testing.T) {
	for _, tc := range []struct{ boundary, status string }{
		{"移动公共服务区", "manual"}, {"移动公众服务区", "pass"}, {"独立公共服务区", "pass"},
	} {
		doc := Document{Kind: report, AttachmentID: "r", FileName: "合成.docx", Lines: wordLines([]string{
			"R02 定级对象构成", "在移动公众服务区部署了防火墙。",
			"系统网络边界设有" + tc.boundary + "边界防火墙，与外部网络互联。",
		})}
		job := semanticJob{owner: "a", compact: true, bundle: bundleB, docs: []Document{doc},
			checks: []checkpointRegistration{
				{"assets", "report_network_boundary", aiSemantic, bundleB, onReport, "R02-04"},
				{"assets", "report_equipment_deployment", aiSemantic, bundleB, onReport, "R02-06"},
			}}
		job.sources = (&DeepSeek{}).semanticSources(doc, job.owner)
		reply := semanticReply{PassedCodes: []string{"report_equipment_deployment"},
			Checks: map[string]semanticModelItem{"report_network_boundary": {
				aiItem: aiItem{Status: "pass"}, Evidence: []semanticQuote{{BlockID: job.sources[2].Prompt.ID, ExactQuote: doc.Lines[2].Text}},
			}}}
		got := semanticJobReceipts(job, reply)
		if got[0].result.Status != tc.status || tc.status == "manual" &&
			(!strings.Contains(got[0].result.Message, tc.boundary) || len(got[0].result.Evidence) != 2) {
			t.Errorf("边界名称 %s 的核验与原句不符 %+v", tc.boundary, got[0].result)
		}
		var coverage Coverage
		recordSemanticPass(&coverage, job, got[1])
		if len(coverage.Subchecks) != 1 || !strings.Contains(coverage.Subchecks[0].Message, "数量另核") {
			t.Errorf("未区分正文设备部署和数量核对 %+v", coverage.Subchecks)
		}
	}
}

// TestSemanticUnitResponsibilityProvenance 用途 保护同表互补契约，公开单位级责任与部门分工各自的出处。
// 参数 t 为文字回包待核、同表补证及全面审核发布的测试上下文。
// 返回值 无。
func TestSemanticUnitResponsibilityProvenance(t *testing.T) {
	filing := branchWordFixture(t, "表六（1/1）数据摸底调查表", [][]string{
		{"04 数据安全责任部门", "管理部", "05 数据安全负责人", "合成人员"},
	})
	doc := Document{Kind: report, AttachmentID: "r", FileName: "合成报告.docx", Lines: wordLines([]string{
		"（一）责任主体", "合成公共服务单位为该定级对象的定级责任单位，承担定级对象的网络安全和数据安全保护责任。",
		"（四）承载数据", "本系统处理订单数据。",
	})}
	job := semanticJob{compact: true, owner: "a", bundle: bundleE, docs: []Document{filing, doc},
		checks: []checkpointRegistration{
			{carriedDataRuleID, reportDataResponsibilityField, aiExtract, bundleE, onReport, "R04-04"},
		}}
	job.sources = (&DeepSeek{}).semanticSources(doc, job.owner)
	got := semanticJobReceipts(job, semanticReply{Checks: map[string]semanticModelItem{
		reportDataResponsibilityField: {aiItem: aiItem{Status: "manual"}},
	}})
	coverage := &Coverage{}
	_, err := reconcileSemanticJobs([]semanticJob{job}, []semanticOutcome{{receipts: got}}, coverage, true)
	if err != nil || len(coverage.Subchecks) != 1 {
		t.Fatalf("回执归并失败 %v %+v", err, coverage.Subchecks)
	}
	check := coverage.Subchecks[0]
	if check.Status != "checked" || len(check.Evidence) != 3 ||
		!strings.Contains(check.Message, "跨材料") || !strings.Contains(check.Message, "表六") ||
		!strings.Contains(check.Message, "报告仅") {
		t.Fatalf("互补结论须区分报告与表六依据 %+v", check)
	}
}

// TestSemanticBundleRootRecoveryAudit 用途 区分完整、仅根对象未闭合与检查点内容损坏的审核回包。
// 参数 t 为语义解码及本地恢复标记验收上下文。
// 返回值 无。
func TestSemanticBundleRootRecoveryAudit(t *testing.T) {
	job := semanticJob{compact: true, checks: []checkpointRegistration{{CheckpointID: "field"}}}
	const raw = `{"checks":{"field":{"status":"manual"}}}`
	for _, tc := range []struct {
		tail             int
		valid, recovered bool
	}{{0, true, false}, {1, true, true}, {2, false, false}} {
		reply, ok := readSemanticBundleReply([]byte(raw[:len(raw)-tc.tail]), job)
		if ok != tc.valid || reply.rootRecovered != tc.recovered {
			t.Errorf("末尾缺 %d 个括号时，解码=%v 恢复=%v", tc.tail, ok, reply.rootRecovered)
		}
	}
}

// TestSemanticR02NeedsReportBody 用途 防止仅用图题、跨节分工或其他对象材料证明正文通过。
// 参数 t 为通过码与精确引文两类模型回执的测试上下文。
// 返回值 无。
func TestSemanticR02NeedsReportBody(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "r", FileName: "合成报告.docx", Lines: wordLines([]string{
		"R01 责任主体", "网络管理由业务部负责。", "R02 定级对象构成", "系统网络拓扑图如下所示：",
	})}
	specs := []checkpointRegistration{
		{"assets", "report_physical_environment", aiSemantic, bundleB, onReport, "R02-02"},
		{"assets", "report_network_structure", aiSemantic, bundleB, onReport, "R02-03"},
		{"assets", "report_network_boundary", aiSemantic, bundleB, onReport, "R02-04"},
		{"assets", "report_security_measures", aiSemantic, bundleB, onReport, "R02-05"},
		{"assets", "report_equipment_deployment", aiSemantic, bundleB, onReport, "R02-06"},
	}
	job := semanticJob{compact: true, owner: "a", bundle: bundleB, docs: []Document{doc}, checks: specs}
	model := &DeepSeek{}
	other := doc
	other.AttachmentID = "other"
	all := append(model.semanticSources(doc, job.owner), model.semanticSources(other, "other")...)
	job.sources = compactSemanticSources(all, job)
	if slices.ContainsFunc(job.sources, func(src preparedSource) bool { return src.Ref.AttachmentID == "other" }) {
		t.Error("正文包包含其他对象的原文")
	}
	var reply semanticReply
	for _, spec := range specs {
		reply.PassedCodes = append(reply.PassedCodes, spec.CheckpointID)
	}
	for _, receipt := range semanticJobReceipts(job, reply) {
		if receipt.result.Status != "manual" {
			t.Errorf("%s 将图题或其他章节当作正文", receipt.spec.ReportCheck)
		}
	}
	doc.Lines = append(doc.Lines, Line{Text: "本系统部署在信息中心机房。", Location: "第 5 段"})
	job.docs[0] = doc
	job.sources = compactSemanticSources(model.semanticSources(doc, job.owner), job)
	cites := []semanticQuote{{BlockID: job.sources[0].Prompt.ID, ExactQuote: "网络管理由业务部负责"}}
	for _, tc := range []struct{ text, status string }{
		{"", "manual"}, {"系统网络拓扑图如下所示：", "manual"}, {"本系统部署在信息中心机房。", "pass"},
	} {
		evidence := slices.Clone(cites)
		for _, src := range job.sources {
			if src.Prompt.Text == tc.text {
				evidence = append(evidence, semanticQuote{BlockID: src.Prompt.ID, ExactQuote: tc.text})
			}
		}
		reply.Checks = map[string]semanticModelItem{specs[0].CheckpointID: {
			aiItem: aiItem{Status: "pass"}, Evidence: evidence,
		}}
		got := semanticJobReceipts(job, reply)[0].result
		if got.Status != tc.status || tc.status == "pass" && len(got.Evidence) != 2 {
			t.Errorf("管理职责与 %q 联读得到不符预期的回执 %+v", tc.text, got)
		}
	}
}

// TestSemanticNetworkDutyContext 用途 防止跨包背景重新带入裁去的无关建设及人事信息。
// 参数 t 为同段职责与无关字段并存的文字包测试上下文。
// 返回值 无。
func TestSemanticNetworkDutyContext(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "r", FileName: "合成报告.docx", Lines: wordLines([]string{
		"R01 责任主体", "由项目办负责建设，目前由技术部负责运行维护，业务部是安全主管部门。",
		"R02 定级对象构成", "应用部署于业务区。",
		"R05 安全责任", "日常网络安全工作由业务部负责落实，人事安排另见附件。",
		"系统运行维护由运营部承担，其他事项另见附件。网络管理由信息中心负责。",
	})}
	spec := checkpointRegistration{"assets", "report_physical_environment", aiSemantic, bundleB, onReport, "R02-02"}
	job := semanticJob{compact: true, owner: "a", bundle: bundleB, docs: []Document{doc}, checks: []checkpointRegistration{spec}}
	all := (&DeepSeek{}).semanticSources(doc, job.owner)
	job.sources = compactSemanticSources(all, job)
	first := semanticJob{checks: []checkpointRegistration{{RuleID: "responsible_entity"}}, sources: all}
	background := strings.Join(sharedSemanticCore([]semanticJob{first, job}, job.owner), "|")
	for _, src := range job.sources {
		if !strings.Contains(doc.Lines[src.Ref.WordAnchor.Paragraph-1].Text, src.Prompt.Text) {
			t.Fatal("跨节补证不得拼接原文")
		}
		background += "|" + src.Prompt.Text
	}
	if containsOne(background, []string{"项目办", "人事安排"}) || !strings.Contains(background, "技术部负责运行维护") ||
		!strings.Contains(background, "业务部负责落实") || !strings.Contains(background, "网络管理由信息中心负责") {
		t.Errorf("正文补证范围不符 %s", background)
	}
}

// TestSemanticDeploymentFallback 用途 保证模型仅返回视觉通道状态时仍按正文职责提示。
// 参数 t 为设备部署人工核验提示的测试上下文。
// 返回值 无。
func TestSemanticDeploymentFallback(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "r", FileName: "合成报告.docx",
		Lines: wordLines([]string{"应用服务器部署在业务区。"})}
	job := semanticJob{compact: true, bundle: bundleB, docs: []Document{doc}}
	spec := checkpointRegistration{"assets", "report_equipment_deployment", aiSemantic, bundleB, onReport, "R02-06"}
	receipt := semanticReceipt{spec: spec, result: Result{
		Status: "manual", Message: "模型提示（待人工核对）：视觉通道尚未核验。",
		Evidence: []Evidence{anchoredFilingLine(doc, doc.Lines[0])},
	}}
	shapeAssetReceipt(&receipt, job, nil)
	if receipt.result.Status != "manual" || !strings.Contains(receipt.result.Message, "数量另核") {
		t.Fatalf("正文部署待核范围错误 %q", receipt.result.Message)
	}
}

// TestSemanticTopologyPassScope 用途 拦截把无关的 R02 实填行用作任意拓扑文字检查依据。
// 参数 t 为批量通过码和单项错误引文的回归上下文。
// 返回值 无，错引被当作图文事实通过时失败。
func TestSemanticTopologyPassScope(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "r", FileName: "合成报告.docx", Lines: wordLines([]string{
		"R02 定级对象构成", "本系统采用云计算技术，责任主体是云服务客户。", "在安全管理区部署应用服务器。",
	})}
	specs := []checkpointRegistration{
		{"assets", "report_network_boundary", aiSemantic, bundleB, onReport, "R02-04"},
		{"assets", "report_equipment_deployment", aiSemantic, bundleB, onReport, "R02-06"},
	}
	job := semanticJob{compact: true, owner: "a", bundle: bundleB, docs: []Document{doc}, checks: specs}
	job.sources = (&DeepSeek{}).semanticSources(doc, job.owner)
	reply := semanticReply{PassedCodes: []string{specs[0].CheckpointID, specs[1].CheckpointID}}
	receipts := semanticJobReceipts(job, reply)
	if receipts[0].result.Status != "manual" {
		t.Error("仅凭云角色或部署描述核实了网络边界")
	}
	if r := receipts[1].result; r.Status != "pass" || len(r.Evidence) != 1 || r.Evidence[0].Location != doc.Lines[2].Location {
		t.Error("未选取实际对应的设备部署行")
	}
	reply.Checks = map[string]semanticModelItem{specs[1].CheckpointID: {aiItem: aiItem{Status: "pass"}, Evidence: []semanticQuote{{BlockID: job.sources[1].Prompt.ID, ExactQuote: doc.Lines[1].Text}}}}
	if got := semanticJobReceipts(job, reply); got[1].result.Status != "manual" {
		t.Error("不应替模型错引寻找通过依据")
	}
}
