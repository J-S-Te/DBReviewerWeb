package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestTopologyLinkEvidence 用途 验证连线维度与图上逐条连线使用相同的端点和原句校验。
// 参数 t 为本地合成图文回执测试上下文。
// 返回值 无，错配、截断上下文、设备共现或漏核真实连接时失败。
func TestTopologyLinkEvidence(t *testing.T) {
	for _, sample := range []struct {
		report, quote string
		match         bool
	}{
		{"核心交换机与应用服务器已互联。", "", true},
		{"应用服务器通过专线连接核心交换机。", "", true},
		{"核心交换机连接防火墙，应用服务器接入专网。", "", false},
		{"核心交换机接入区内设置应用服务器。", "", false},
		{"核心交换机连接防火墙后再连接应用服务器。", "", false},
		{"核心交换机通过防火墙连接应用服务器。", "", false},
		{"核心交换机连接应用服务器01。", "", false},
		{"核心交换机与应用服务器均连接防火墙。", "", false},
		{"拟将核心交换机连接应用服务器。", "核心交换机连接应用服务器", false},
		{"历史拓扑中核心交换机连接应用服务器。", "核心交换机连接应用服务器", false},
		{"核心交换机未连接应用服务器。", "", false},
		{"核心交换机通过专线未连接应用服务器。", "", false},
		{"机房内核心交换机与应用服务器互联。", "核心交换机与应用服务器互联", true},
		{"核心交换机连接应用服务器的计划尚未执行。", "", false},
		{"核心交换机与应用服务器互联尚未确认。", "", false},
	} {
		job := topologyReceiptFixture(sample.report)
		if sample.quote == "" {
			sample.quote = sample.report
		}
		claim := topologyVisionItem{Dimension: "links", Status: "match", Observed: "核心交换机→应用服务器",
			Citation: aiCitation{SourceID: "r02-10", Quote: sample.quote}}
		for _, input := range []map[string]any{
			{"items": []topologyVisionItem{claim}},
			{"connections": []string{"核心交换机->应用服务器"}},
		} {
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			rows := comprehensiveTopology(verifyTargetVision(job, raw).details)
			if len(rows) != 1 || (rows[0].Status == "checked") != sample.match ||
				(!sample.match && rows[0].Status != "pending") {
				t.Errorf("正文 %s，图示 %s，实际结果 %+v", sample.report, raw, rows)
			}
		}
	}
}

// TestTopologyLinkCoverage 用途 防止一条连线结清其他待核连线，保留独立设备数量及分区结论。
// 参数 t 为同图部分有据、部分无据的测试上下文。
// 返回值 无，整图误判通过、重复待核、丢失已核行或缺口未指明端点时失败。
func TestTopologyLinkCoverage(t *testing.T) {
	job := topologyReceiptFixture("系统分为业务区和管理区。核心交换机连接应用服务器。边界使用防火墙隔离。业务区部署应用服务器一台。")
	raw := []byte(`{
		"items":[
			{"dimension":"links","status":"match","observed":"核心交换机->应用服务器","citation":{"sourceId":"r02-10","quote":"核心交换机连接应用服务器"}},
			{"dimension":"zones","status":"match","observed":"业务区和管理区","citation":{"sourceId":"r02-10","quote":"系统分为业务区和管理区"}},
			{"dimension":"boundary","status":"match","observed":"边界使用防火墙隔离","citation":{"sourceId":"r02-10","quote":"边界使用防火墙隔离"}},
			{"dimension":"deployment","status":"match","observed":"业务区部署应用服务器","citation":{"sourceId":"r02-10","quote":"业务区部署应用服务器一台"}}
		],
		"connections":["核心交换机 -> 应用服务器","核心交换机→防火墙","核心交换机->防火墙"]
	}`)
	out := verifyTargetVision(job, raw)
	if out.Status == "checked" {
		t.Error("整图通过掩盖未核连线")
	}
	cov := &Coverage{}
	mergeTargetVisionReceipts(nil, cov, append(out.details, out.AuditSubcheck))
	recordRequiredFieldGaps(cov)
	settleTopologyImageCoverage(cov, job.doc, job.image)
	if len(cov.Gaps) != 1 || !strings.Contains(cov.Gaps[0].Reason, "核心交换机→防火墙") ||
		!strings.Contains(cov.Gaps[0].Reason, "设备数量") || containsOne(cov.Gaps[0].Reason, []string{"安全域", "应用服务器"}) {
		t.Fatalf("待核范围不准确 %+v", cov.Gaps)
	}
	if cov.Gaps[0].reviewKind(cov.Subchecks) != "material" {
		t.Error("同图连线已读出端点，正文缺证应列为材料待核")
	}
	var verified, pending int
	for _, item := range cov.Subchecks {
		if item.Key != topologyDimensionKey("links") {
			continue
		}
		switch item.Status {
		case "checked":
			verified++
			if len(item.Evidence) != 2 || item.Evidence[1].Quote != "核心交换机连接应用服务器" {
				t.Errorf("应能回查同份正文的明确连线 %+v", item)
			}
		case "insufficient_evidence":
			pending++
			if len(item.Evidence) != 1 || item.Evidence[0].Kind != "image" ||
				!strings.Contains(item.Message, "正文") || !strings.Contains(item.Message, "防火墙") {
				t.Errorf("无法复核未匹配连线 %+v", item)
			}
		}
	}
	if verified != 1 || pending != 1 {
		t.Errorf("逐条连线遗漏或重复，已核 %d，待核 %d", verified, pending)
	}
}

// TestTopologyLinkUnreadable 用途 区分未读出连线端点和已经读图但缺少正文佐证。
// 参数 t 为仅有分区、设备图示或孤立连线的测试上下文。
// 返回值 无，未说明缺失依据或混淆图文来源时失败。
func TestTopologyLinkUnreadable(t *testing.T) {
	job := topologyReceiptFixture("安全管理区部署核心交换机。")
	for _, sample := range []struct{ raw, missing string }{
		{`{"zones":["安全管理区"],"items":[{"dimension":"links","status":"unreadable"}]}`, "端点"},
		{`{"connections":["核心交换机->防火墙"]}`, "核心交换机→防火墙"},
	} {
		out := verifyTargetVision(job, []byte(sample.raw))
		cov := &Coverage{Subchecks: out.details}
		recordRequiredFieldGaps(cov)
		settleTopologyImageCoverage(cov, job.doc, job.image)
		if len(cov.Gaps) != 1 || !strings.Contains(cov.Gaps[0].Reason, sample.missing) {
			t.Errorf("连线依据不足时需具体提示 %s，实际 %+v", sample.missing, cov.Gaps)
		}
	}
}

// TestTopologyLinkConflict 用途 验证图文冲突必须有同一对端点的明确否定，不与同图转录重复入账。
// 参数 t 为同一图示、互斥正文和无关引文的测试上下文。
// 返回值 无，错报冲突、遗漏待核或同一连线重复结算时失败。
func TestTopologyLinkConflict(t *testing.T) {
	for _, sample := range []struct{ report, want string }{
		{"核心交换机未连接应用服务器", "issue_found"},
		{"核心交换机未连接防火墙", "insufficient_evidence"},
	} {
		job := topologyReceiptFixture(sample.report)
		raw := []byte(`{"connections":["核心交换机->应用服务器"],"items":[
			{"dimension":"links","status":"conflict","observed":"核心交换机->应用服务器",
			"citation":{"sourceId":"r02-10","quote":"` + sample.report + `"}}]}`)
		out := verifyTargetVision(job, raw)
		if len(out.details) != 1 || out.details[0].Status != sample.want {
			t.Errorf("正文 %s，预期 %s，实际 %+v", sample.report, sample.want, out.details)
		}
	}
}

// TestTopologyLinkMixedEntries 用途 验证同图杂项不吞掉合法连接，截断引用仍回查完整语境。
// 参数 t 为混合类型回执和带主语的同段正文测试上下文。
// 返回值 无，已核与待核连线遗漏、图文证据串用或重复时失败。
func TestTopologyLinkMixedEntries(t *testing.T) {
	job := topologyReceiptFixture("机房内核心交换机与应用服务器互联。")
	raw := []byte(`{"connections":["核心交换机->应用服务器",null,42,{"name":"核心交换机->防火墙"}],
		"items":[{"dimension":"links","status":"match","observed":"核心交换机->应用服务器",
			"citation":{"sourceId":"r02-10","quote":"核心交换机与应用服务器互联"}}]}`)
	out := verifyTargetVision(job, raw)
	rows := comprehensiveTopology(out.details)
	if len(rows) != 2 || rows[0].Status != "checked" || rows[1].Status != "pending" ||
		rows[1].Subject != "核心交换机→防火墙" {
		t.Errorf("无效杂项不应影响合法连线 %+v", rows)
	}
}

// TestTopologyCoordinatedLinks 用途 验证并列目的地和经由访问仅核销具有原文支持的相邻边。
// 参数 t 为共享的图文、引文及全面审核测试上下文。
// 返回值 无，漏核、错核、丢失原句或混用不同连线时失败。
func TestTopologyCoordinatedLinks(t *testing.T) {
	const peers = "接入平台还和缓存服务、归档服务、日志服务互通"
	const via = "值班人员，通过运维网关，访问调度平台"
	for _, tc := range []struct {
		prose, quote, link string
		valid              bool
	}{
		{peers, peers, "接入平台→缓存服务", true},
		{peers, peers, "归档服务→接入平台", true},
		{peers, peers, "接入平台→日志服务", true},
		{peers, peers, "缓存服务→日志服务", false},
		{"接入平台与缓存服务、日志服务通过网关互联", "", "接入平台→缓存服务", false},
		{"接入平台与缓存服务、日志服务尚未实现互通", "", "接入平台→缓存服务", false},
		{"接入平台与缓存服务、日志服务未互联", "", "接入平台→日志服务", false},
		{"接入平台与缓存服务、日志服务均接入核心交换机", "", "接入平台→缓存服务", false},
		{"接入平台与缓存服务、日志服务01互联", "", "接入平台→日志服务", false},
		{"认证平台与接入网关、日志服务已互联", "", "认证平台→接入网关", true},
		{"认证平台与接入网关、日志服务经中继设备互联", "", "认证平台→接入网关", false},
		{"接入平台与缓存服务、日志服务已互联", "", "接入平台→日志服务", true},
		{"系统已运行；" + via + "，执行巡检。", via, "值班人员→运维网关", true},
		{"系统已运行；" + via + "，执行巡检。", via, "运维网关→调度平台", true},
		{via, via, "值班人员→调度平台", false},
		{"管理终端经由跳板机登录业务主机", "", "跳板机→业务主机", true},
		{"管理终端经由跳板机登录业务主机", "", "管理终端→业务主机", false},
		{"拟将" + via, via, "运维网关→调度平台", false},
		{"禁止" + via, via, "运维网关→调度平台", false},
		{"运维人员未能通过运维网关访问调度平台", "", "运维网关→调度平台", false},
		{"运维人员不得通过运维网关访问调度平台", "", "运维网关→调度平台", false},
		{"运维人员未通过运维网关访问调度平台", "", "运维网关→调度平台", false},
		{"运维人员通过运维网关，业务用户访问调度平台", "", "运维网关→调度平台", false},
		{"运维人员通过运维网关访问调度平台01", "", "运维网关→调度平台", false},
		{"运维人员通过运维网关和跳板机访问调度平台", "", "运维网关→调度平台", false},
		{"运维人员通过运维网关无法访问调度平台", "", "运维人员→运维网关", false},
	} {
		if tc.quote == "" {
			tc.quote = tc.prose
		}
		job := topologyReceiptFixture(tc.prose)
		claim := topologyVisionItem{Dimension: "links", Status: "match", Observed: tc.link,
			Citation: aiCitation{SourceID: "r02-10", Quote: tc.quote}}
		for _, input := range []map[string]any{
			{"items": []topologyVisionItem{claim}},
			{"connections": []string{tc.link}},
		} {
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			rows := comprehensiveTopology(verifyTargetVision(job, raw).details)
			if len(rows) != 1 || (rows[0].Status == "checked") != tc.valid {
				t.Errorf("%s / %s，预期核实 %v，实际 %v", tc.prose, tc.link, tc.valid, rows)
				continue
			}
			if tc.valid && (len(rows[0].Evidence) != 2 || rows[0].Evidence[1].Quote != tc.quote) {
				t.Errorf("%s 缺少可定位的完整原句 %q", tc.link, tc.quote)
			}
		}
	}
}

// BenchmarkTopologyLinkReceipts 用途 量化同一报告多个图示端点对的整批取证耗时与分配。
// 参数 b 为本机基准测试上下文。
// 返回值 无。
func BenchmarkTopologyLinkReceipts(b *testing.B) {
	job := topologyReceiptFixture("网络拆分为接入区、服务区和管理区。接入区部署负载均衡和安全网关；" +
		"服务区部署应用服务器、数据库。应用服务器与缓存服务、日志服务互通；" +
		"管理员，通过管理网关，访问调度平台。管理平台连接汇聚交换机。")
	connections := []string{"管理员→管理网关", "管理网关→调度平台", "管理平台→汇聚交换机",
		"接入区→安全网关", "日志服务→数据库", "应用服务器→数据库", "数据库→调度平台",
		"应用服务器→缓存服务", "应用服务器→日志服务", "负载均衡→安全网关"}
	b.ReportAllocs()
	for b.Loop() {
		topologyLinkReceipts(job, connections, nil, nil)
	}
}
