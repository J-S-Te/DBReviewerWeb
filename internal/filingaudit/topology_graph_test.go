package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestTopologyPartialClaims 用途 防止词语命中使缺失区域、不同边界或错置部署整体通过。
// 参数 t 为同一报告的独立图文断言测试上下文。
// 返回值 无，缺少同口径正文仍被确认时失败。
func TestTopologyPartialClaims(t *testing.T) {
	for _, tc := range []struct{ dimension, figure, text string }{
		{"zones", "图中分为接入区和管理区，另有专有云区", "系统分为接入区和管理区"},
		{"deployment", "代理服务位于接入区，应用服务器位于管理区", "在接入区部署代理服务"},
		{"deployment", "管理区部署应用服务器，接入区部署代理服务", "管理区部署代理服务，接入区部署应用服务器"},
		{"boundary", "接入区与管理区之间设置防火墙", "业务区边界设置防火墙"},
		{"boundary", "接入区部署防火墙", "接入区未部署防火墙"},
	} {
		job := topologyReceiptFixture(tc.text)
		item := topologyVisionItem{Dimension: tc.dimension, Status: "match", Observed: tc.figure, Citation: aiCitation{SourceID: "r02-10", Quote: tc.text}}
		if checks := verifyTopologyDimensions(job, []topologyVisionItem{item}); len(checks) > 0 && checks[0].Status == "checked" {
			t.Errorf("部分引文不能证明 %s", tc.figure)
		}
	}
}

// TestTopologyGraphicRoles 用途 验证设备、应用、区域及同名实例可逐项回查，未读明台数不据图标推断。
// 参数 t 为多区域组合框测试上下文。
// 返回值 无，逻辑组件混入设备、丢失实例或遗漏待核时失败。
func TestTopologyGraphicRoles(t *testing.T) {
	job := topologyReceiptFixture("接入区部署了防火墙。管理区部署了应用服务器，包括统一受理、智能检索等应用。应用服务器与数据库互通。")
	out := verifyTargetVision(job, []byte(`{
 "zones":["接入区","管理区","专有云区"],
 "devices":[{"name":"防火墙","instance":"F1","diagram_zone":"接入区"},
 {"name":"防火墙","instance":"F2","diagram_zone":"两区边界"},
 {"name":"应用服务器"},{"name":"统一受理"},{"name":"智能检索"},
 {"name":"数据库"},{"name":"调度平台","kind":"platform"}],
 "nodes":[{"name":"统一受理","kind":"application","parent":"应用服务器"},
 {"name":"数据库","kind":"database","parent":"专有云区"}]}`))
	rows := comprehensiveTopology(out.details)
	var instances int
	for _, r := range rows {
		if r.Key == topologyAssetIdentityField && r.Subject != "应用服务器" && r.Subject != "防火墙" {
			t.Errorf("误报为设备 %s", r.Subject)
		}
		if r.Key == "topology_visual_nodes" && strings.Contains(r.Subject, "防火墙") {
			instances++
		}
	}
	if instances != 2 {
		t.Errorf("同名防火墙实例数=%d", instances)
	}
	for _, w := range []struct{ key, name, status string }{
		{"zones", "接入区", "checked"}, {"zones", "专有云区", "pending"},
		{"containment", "统一受理", "checked"}, {"containment", "专有云区", "pending"},
	} {
		if !slices.ContainsFunc(rows, func(r ComprehensiveItem) bool {
			return r.Key == topologyDimensionKey(w.key) && strings.Contains(r.Subject, w.name) && r.Status == w.status
		}) {
			t.Errorf("未保留 %v", w)
		}
	}
	cov := &Coverage{Subchecks: out.details}
	recordRequiredFieldGaps(cov)
	settleTopologyImageCoverage(cov, job.doc, job.image)
	if len(cov.Gaps) != 1 || !strings.Contains(cov.Gaps[0].Reason, "专有云区") || !strings.Contains(cov.Gaps[0].Reason, "防火墙") {
		t.Errorf("同图缺口范围不完整 %+v", cov.Gaps)
	}
}

// TestTopologyConnectionKinds 用途 验证同框、外框落点、方向不明与实际连线的处理边界。
// 参数 t 为混合视觉关系的测试上下文。
// 返回值 无，误判直连、反向通过或丢失独立待核时失败。
func TestTopologyConnectionKinds(t *testing.T) {
	job := topologyReceiptFixture("代理服务与防火墙相连。应用服务器连接运维平台。运维人员通过堡垒机访问运维平台。")
	out := verifyTargetVision(job, []byte(`{
 "items":[{"dimension":"links","observed":"代理服务->防火墙","status":"match","citation":{"sourceId":"r02-10","quote":"代理服务与防火墙相连"}}],
 "connections":[{"from":"代理服务","to":"防火墙","kind":"directed","basis":"shared"},
 {"from":"公众用户","to":"入口服务组","kind":"group","basis":"frame"},
 {"from":"运维平台","to":"应用服务器","kind":"directed","basis":"arrow"},
 {"from":"应用服务器","to":"运维平台","kind":"undirected","basis":"line"},
 {"from":"运维人员","to":"运维平台","via":"堡垒机","kind":"via","basis":"dashed"}]}`))
	rows := comprehensiveTopology(out.details)
	for _, w := range []struct{ label, status string }{
		{"入口服务组", "pending"}, {"运维平台→应用服务器", "pending"}, {"应用服务器—运维平台", "checked"}, {"堡垒机", "checked"},
	} {
		if !slices.ContainsFunc(rows, func(r ComprehensiveItem) bool { return strings.Contains(r.Subject, w.label) && r.Status == w.status }) {
			t.Errorf("缺少 %v", w)
		}
	}
	for _, row := range rows {
		if strings.Contains(row.Subject, "代理服务→防火墙") || strings.Contains(row.Subject, "运维人员→运维平台") {
			t.Errorf("凭空产生直连 %s", row.Subject)
		}
	}
}

// TestTopologyDistinctCitations 用途 核对同段不同事实保留且相同引文只保留一次。
// 参数 t 为正文证据发布测试上下文。
// 返回值 无，核验依据丢失或重复时失败。
func TestTopologyDistinctCitations(t *testing.T) {
	job := topologyReceiptFixture("接入区部署代理。管理区部署应用服务器。")
	job.doc.Lines = []Line{{Location: "第 10 段", Text: job.sources[0].Prompt.Text}}
	a, b := job.doc.evidenceAt("第 10 段", "接入区部署代理"), job.doc.evidenceAt("第 10 段", "管理区部署应用服务器")
	cov := &Coverage{Subchecks: []AuditSubcheck{{RuleID: "assets", Key: "report_equipment_deployment", Evidence: []Evidence{a, b, a}}}}
	PublishEvidenceLocations([]Document{job.doc}, nil, cov, nil)
	if got := len(cov.Subchecks[0].Evidence); got != 2 {
		t.Errorf("同一段独立事实=%d", got)
	}
}

// TestTopologyStructuredClosure 用途 核实结构化回执能结清四维，未核区域仍能阻止整体通过。
// 参数 t 为带完整图示声明和多种结构化回执的测试上下文。
// 返回值 无，误报缺口或局部核实覆盖整图时失败。
func TestTopologyStructuredClosure(t *testing.T) {
	job := topologyReceiptFixture("系统分为业务区和管理区。核心交换机连接应用服务器。边界使用防火墙隔离。业务区部署应用服务器一台。")
	const raw = `{"items":[
 {"dimension":"zones","status":"match","observed":"业务区和管理区","citation":{"sourceId":"r02-10","quote":"系统分为业务区和管理区"}},
 {"dimension":"links","status":"match","observed":"核心交换机->应用服务器","citation":{"sourceId":"r02-10","quote":"核心交换机连接应用服务器"}},
 {"dimension":"boundary","status":"match","observed":"边界使用防火墙隔离","citation":{"sourceId":"r02-10","quote":"边界使用防火墙隔离"}},
 {"dimension":"deployment","status":"match","observed":"业务区部署应用服务器","citation":{"sourceId":"r02-10","quote":"业务区部署应用服务器一台"}}],
 "connections":[{"from":"核心交换机","to":"应用服务器","kind":"directed","basis":"arrow"}],"zones":["业务区","管理区"]}`
	out := verifyTargetVision(job, []byte(raw))
	if out.Status != "checked" {
		t.Error("完整结构化回执仍被标成待核")
	}
	rows := comprehensiveTopology(out.details)
	for _, dim := range []string{"deployment", "links", "boundary", "zones"} {
		if !slices.ContainsFunc(rows, func(r ComprehensiveItem) bool { return r.Key == topologyDimensionKey(dim) && r.Status == "checked" }) {
			t.Errorf("丢失明细 %s", dim)
		}
	}
	partial := verifyTargetVision(job, []byte(strings.Replace(raw, `"管理区"]`, `"管理区","备份区"]`, 1)))
	if partial.Status == "checked" {
		t.Error("缺证区域被整图结论覆盖")
	}
}

// TestTopologyGroupedStorage 用途 区域的成员有业务互通原文时保留双侧线索，不能据此认定框直连。
// 参数 t 为同图不同层级的连接回执测试上下文。
// 返回值 无，遗漏成员关系或虚构直连时失败。
func TestTopologyGroupedStorage(t *testing.T) {
	job := topologyReceiptFixture("应用服务器，与统一文件存储和数据库互通。政务外网用户通过移动政务服务器访问系统。")
	out := verifyTargetVision(job, []byte(`{"nodes":[{"name":"统一文件存储","kind":"service","parent":"专有云区"},{"name":"数据库","kind":"database","parent":"专有云区"}],
 "connections":[{"kind":"region","basis":"frame","from":"应用服务器","to":"专有云区"},
 {"kind":"group","basis":"frame","from":"政务外网用户","to":"应用服务器"}]}`))
	for _, name := range []string{"统一文件存储", "移动政务服务器"} {
		if !slices.ContainsFunc(out.details, func(c AuditSubcheck) bool {
			return c.Key == "topology_visual_links" && c.Status == "insufficient_evidence" && len(c.Evidence) > 1 && strings.Contains(c.Evidence[1].Quote, name)
		}) {
			t.Errorf("待核关系缺少正文 %s", name)
		}
	}
}

// TestTopologyLegacyPartialEvidence 用途 验证旧版混合设备列表和只有部分依据的图示声明。
// 参数 t 为带同段引文、异写平台及范围不完整的回执测试上下文。
// 返回值 无，逻辑平台进入台数盘点、部分引文未保留或设备名证明边界时失败。
func TestTopologyLegacyPartialEvidence(t *testing.T) {
	job := topologyReceiptFixture("运维人员访问MyCloud平台。系统分为业务区和安全管理区。接入区部署防火墙。")
	out := verifyTargetVision(job, []byte(`{"devices":[{"name":"mycloud平台"}],"items":[
 {"dimension":"zones","status":"match","observed":"业务区、安全管理区和备份区","citation":{"sourceId":"r02-10","quote":"系统分为业务区和安全管理区"}},
 {"dimension":"boundary","status":"match","observed":"防火墙","citation":{"sourceId":"r02-10","quote":"接入区部署防火墙"}}]}`))
	rows := comprehensiveTopology(out.details)
	for _, key := range []string{"nodes", "zones", "boundary"} {
		if !slices.ContainsFunc(rows, func(row ComprehensiveItem) bool {
			return row.Key == topologyDimensionKey(key) && len(row.Evidence) == 2 &&
				(key == "nodes" && row.Status == "checked" || key != "nodes" && row.Status == "pending")
		}) {
			t.Errorf("缺少独立图文回查 %s", key)
		}
	}
}

// TestTopologyTypedEvidence 用途 核实无向摘要、明确访问与有中继的连接保持各自含义。
// 参数 t 为包含正向、间接和无向关系的测试上下文。
// 返回值 无，缺少独立验收、改写为直连或越过中继时失败。
func TestTopologyTypedEvidence(t *testing.T) {
	job := topologyReceiptFixture("系统分为业务区和管理区。核心交换机与应用服务器相连。边界使用防火墙隔离。业务区部署应用服务器。运维人员访问运维平台。")
	const raw = `{"items":[
 {"dimension":"zones","status":"match","observed":"业务区和管理区","citation":{"sourceId":"r02-10","quote":"系统分为业务区和管理区"}},
 {"dimension":"links","status":"match","observed":"核心交换机->应用服务器","citation":{"sourceId":"r02-10","quote":"核心交换机与应用服务器相连"}},
 {"dimension":"boundary","status":"match","observed":"边界使用防火墙隔离","citation":{"sourceId":"r02-10","quote":"边界使用防火墙隔离"}},
 {"dimension":"deployment","status":"match","observed":"业务区部署应用服务器","citation":{"sourceId":"r02-10","quote":"业务区部署应用服务器"}}],
 "connections":[{"from":"核心交换机","to":"应用服务器","kind":"undirected","basis":"line"},{"from":"运维人员","to":"运维平台","kind":"access","basis":"arrow"}]}`
	out := verifyTargetVision(job, []byte(raw))
	if out.Status != "checked" || strings.Contains(out.Evidence[0].Quote, "核心交换机→应用服务器") {
		t.Error("无向连线未按图示验收")
	}
	for _, s := range []string{"核心交换机—应用服务器", "运维人员→运维平台"} {
		if !slices.ContainsFunc(comprehensiveTopology(out.details), func(row ComprehensiveItem) bool {
			return row.Status == "checked" && row.Subject == s
		}) {
			t.Errorf("未保留图文关系 %s", s)
		}
	}
	altered := verifyTargetVision(job, []byte(strings.Replace(raw, "核心交换机与应用服务器相连", "业务区部署应用服务器", 1)))
	if altered.Status == "checked" {
		t.Error("错引未拦截")
	}
}

// TestTopologyPublishedPartial 用途 同一图的引文不足只给一次原因，保留正文和材料待核分类。
// 参数 t 为经过原件定位和全面审核发布的合成回执。
// 返回值 无，发卡重复、丢失双侧来源或误列技术失败时测试失败。
func TestTopologyPublishedPartial(t *testing.T) {
	job := topologyReceiptFixture("接入区部署防火墙。系统分为接入区和安全管理区。")
	job.doc.Lines = []Line{{Location: "第 10 段", Text: job.sources[0].Prompt.Text}}
	docs := []Document{job.doc}
	out := verifyTargetVision(job, []byte(`{"devices":[{"name":"防火墙"}],"items":[
 {"dimension":"zones","status":"match","observed":"接入区、安全管理区和备份区","citation":{"sourceId":"r02-10","quote":"系统分为接入区和安全管理区"}}]}`))
	cov := &Coverage{}
	checks := mergeTargetVisionReceipts(nil, cov, out.details)
	detail, _ := PlanComprehensive(docs, BatchResult{Coverage: cov, Checks: checks})
	recordRequiredFieldGaps(cov)
	settleTopologyImageCoverage(cov, job.doc, job.image)
	ReconcileTerminalAuditSummary(checks, cov, docs)
	issues := PublishTerminalAuditIssues(checks, cov, docs)
	issues, _ = PublishEvidenceLocations(docs, checks, cov, issues)
	detail.Publish(docs, cov, issues, checks, 2)
	if len(cov.Conclusions) != 1 || strings.Count(cov.Conclusions[0].Reason, "备份区") != 1 ||
		len(cov.Conclusions[0].Evidence) < 2 || cov.Conclusions[0].ReviewKind != "material" {
		for _, c := range cov.Conclusions {
			t.Log(c.CheckKey, c.ReviewKind, len(c.Evidence), c.Reason)
		}
		t.Error("同图归并应去重并保留双侧引文和待核分类")
	}
}

// TestTopologyMixedGraphReceipts 用途 结构化连线与旧端点混报时保留独立项，明确的否定不能被改成无依据。
// 参数 t 为同图结构化与旧格式回执测试上下文。
// 返回值 无，连接遗漏、重复、越过中继或错误结清时失败。
func TestTopologyMixedGraphReceipts(t *testing.T) {
	job := topologyReceiptFixture("核心交换机未连接应用服务器。管理平台连接日志服务器。运维人员通过堡垒机访问管理平台。")
	out := verifyTargetVision(job, []byte(`{"connections":[
 {"from":"核心交换机","to":"应用服务器","kind":"directed","basis":"arrow"},
 "管理平台->日志服务器",{"from":"运维人员","to":"管理平台","kind":"directed","basis":"arrow"}],
 "items":[{"dimension":"links","status":"conflict","observed":"核心交换机->应用服务器",
 "citation":{"sourceId":"r02-10","quote":"核心交换机未连接应用服务器"}}]}`))
	got := map[string]string{}
	for _, row := range out.details {
		if row.Key == topologyDimensionKey("links") {
			got[row.Evidence[0].Quote] = row.Status
		}
	}
	if len(out.details) != 3 || got["核心交换机→应用服务器"] != "issue_found" ||
		got["管理平台→日志服务器"] != "checked" || got["运维人员→管理平台"] != "insufficient_evidence" {
		t.Errorf("混合关系与实际证据不符 %v", got)
	}
}
