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
