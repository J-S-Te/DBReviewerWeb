package filingaudit

import (
	"slices"
	"testing"
)

// TestTargetTopologyChecksNamedDevicesIndependently 用途 核对设备名称、数量和部署位置按同设备独立裁决。
// 参数 t 为图像转录和定级报告 R02 的合成引用。
// 返回值 无。边界关系不可读、邻设备数量或设备范围冲突影响其他资产时失败。
func TestTargetTopologyChecksNamedDevicesIndependently(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx"}
	ref := func(id, location, quote string) preparedSource {
		return preparedSource{Prompt: promptSource{ID: id, Text: quote}, Ref: doc.evidenceAt(location, quote)}
	}
	dbText := "业务区数据库服务器2台"
	firewallText := "政务外网区FW01边界防火墙1台"
	job := targetVisionJob{doc: doc, image: Image{Topology: true, RuleID: "assets", Data: []byte("fixture"), Location: "第 9 段 · 内嵌图像 image1.png"},
		sources: []preparedSource{ref("database", "第 4 段", dbText), ref("firewall", "第 5 段", firewallText)}}
	receipts := targetTopologyAssets(job, []topologyVisionAsset{
		{DiagramName: "数据库服务器", ReportName: "数据库服务器", DiagramQuote: "业务区数据库服务器3台",
			DiagramZone: "业务区", ReportZone: "业务区", Report: aiCitation{SourceID: "database", Quote: dbText}},
		{DeviceID: "FW01", DiagramName: "边界防火墙", ReportName: "边界防火墙", DiagramQuote: "业务区FW01边界防火墙1台",
			DiagramZone: "业务区", ReportZone: "政务外网区", Report: aiCitation{SourceID: "firewall", Quote: firewallText}},
		{DiagramName: "负载均衡", ReportName: "边界防火墙", DiagramQuote: "负载均衡3台",
			Report: aiCitation{SourceID: "firewall", Quote: firewallText}},
	})
	if !slices.ContainsFunc(receipts, func(r AuditSubcheck) bool {
		return r.Key == topologyAssetCountField && r.Status == "issue_found" &&
			r.finding.Subject == "数据库服务器" && len(r.Evidence) == 2
	}) {
		t.Fatalf("应从同设备原文确认数量差异: %+v", receipts)
	}
	if !slices.ContainsFunc(receipts, func(r AuditSubcheck) bool {
		return r.Key == topologyAssetIdentityField && r.Status == "checked" &&
			r.finding.Subject == "数据库服务器"
	}) {
		t.Fatalf("数量差异不能作废同设备名称结果: %+v", receipts)
	}
	if !slices.ContainsFunc(receipts, func(r AuditSubcheck) bool {
		return r.Key == topologyAssetLocationField && r.Status == "issue_found" && r.finding.Subject == "FW01"
	}) {
		t.Fatalf("同一设备编号应支持独立部署位置差异: %+v", receipts)
	}
	if !slices.ContainsFunc(receipts, func(r AuditSubcheck) bool {
		return r.finding.DiagramAssetName == "负载均衡" && r.Status == "insufficient_evidence" && len(r.Evidence) == 1
	}) {
		t.Fatal("没有共同身份时应保留原图位置待核")
	}
}

// TestTargetTopologyLocatesSeatEquipmentFromActualR02 用途 仅在正文能定位确定的坐席设备别名时补足原文依据。
// 参数 t 为图中短标签和报告精确文字夹具。
// 返回值 无，转录省略原文引用或遇到不唯一辖域时误判会失败。
func TestTargetTopologyLocatesSeatEquipmentFromActualR02(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx"}
	ref := doc.evidenceAt("第 10 段", "部署了坐席设备")
	job := targetVisionJob{doc: doc, image: Image{Topology: true, RuleID: "assets", Data: []byte("fixture"),
		Location: "第 12 段 · 内嵌图像 image1.png"},
		sources: []preparedSource{{Prompt: promptSource{ID: "R02-10", Text: ref.Quote}, Ref: ref}}}
	reports := []topologyVisionAsset{{DiagramName: "坐席", DiagramQuote: "坐席"}}
	got := targetTopologyAssets(job, reports)
	if len(got) != 1 || got[0].Status != "checked" || got[0].Evidence[1].Quote != "坐席设备" {
		t.Fatalf("应定位到正文坐席设备字面: %+v", got)
	}
	other := job.sources[0]
	other.Ref.Location, other.Prompt.ID = "第 11 段", "R02-11"
	job.sources = append(job.sources, other)
	got = targetTopologyAssets(job, reports)
	if len(got) != 1 || got[0].Status != "insufficient_evidence" {
		t.Fatal("正文多个同名设备不能自动关联到其中一个")
	}
}

// TestTargetTopologyLocatesCompleteDeviceNames 用途 核对正文并列设备名及相邻的设备边界。
// 参数 t 为同报告中设备正文及视觉回执的测试上下文。
// 返回值 无。完整字面被别名挤掉或误认不同设备时失败。
func TestTargetTopologyLocatesCompleteDeviceNames(t *testing.T) {
	for _, tc := range []struct {
		name, label, first, second, want string
	}{
		{"完整字面优先", "防火墙", "业务区设有边界防火墙", "部署了Nginx和防火墙", "第 9 段"},
		{"同级多处仍待核", "防火墙", "业务区设置了防火墙", "部署了Nginx与防火墙", ""},
		{"同段精确片段", "防火墙", "部署了云防火墙，另部署了Nginx和防火墙", "", "第 8 段"},
		{"较长前缀", "防火墙", "部署了Nginx和云防火墙", "", ""},
		{"较长后缀", "防火墙", "部署了Nginx和防火墙管理平台", "", ""},
		{"较长编号", "边界防火墙01", "部署了边界防火墙010和堡垒机", "", ""},
		{"括号编号", "防火墙", "部署了防火墙（01）", "", ""},
		{"括号数量", "防火墙", "部署了防火墙（2台）", "", "第 8 段"},
		{"明确不同编号", "边界防火墙01", "部署了边界防火墙02和堡垒机", "", ""},
		{"型号前缀", "FW01", "部署了备用-FW01", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, image := topologyRefocusInput()
			job := targetVisionJob{doc: doc, image: image, sources: []preparedSource{
				{Prompt: promptSource{ID: "R02-08", Text: tc.first}, Ref: doc.evidenceAt("第 8 段", tc.first)},
				{Prompt: promptSource{ID: "R02-09", Text: tc.second}, Ref: doc.evidenceAt("第 9 段", tc.second)},
			}}
			got := targetTopologyAssets(job, []topologyVisionAsset{{DiagramName: tc.label, DiagramQuote: tc.label}})
			if tc.want == "" {
				if len(got) != 1 || got[0].Status != "insufficient_evidence" {
					t.Fatalf("设备名或位置不唯一，请保留待核，实际结果 %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Status != "checked" || len(got[0].Evidence) != 2 ||
				got[0].Evidence[1].Location != tc.want || got[0].Evidence[1].Quote != tc.label {
				t.Fatalf("应核对到 %s 的完整设备名 %q，实际结果 %+v", tc.want, tc.label, got)
			}
		})
	}
}

// TestTargetTopologyRejectsTruncatedOrDifferentNumberedNames 用途 拒绝将被截短名称和不同编号当成同名设备。
// 参数 t 为带模型原文引用的图文设备测试上下文。
// 返回值 无。引用中的名称截断或设备编号不同时匹配成功会失败。
func TestTargetTopologyRejectsTruncatedOrDifferentNumberedNames(t *testing.T) {
	for _, tc := range []struct{ diagram, reported, text, quote string }{
		{"防火墙", "防火墙", "部署了防火墙管理平台", "防火墙"},
		{"应用服务器-01", "应用服务器-02", "业务区部署了应用服务器-02", "应用服务器-02"},
	} {
		job := topologyReceiptFixture(tc.text)
		got := targetTopologyAssets(job, []topologyVisionAsset{{DiagramName: tc.diagram, DiagramQuote: tc.diagram,
			ReportName: tc.reported, Report: aiCitation{SourceID: job.sources[0].Prompt.ID, Quote: tc.quote}}})
		if len(got) != 1 || got[0].Status != "insufficient_evidence" {
			t.Errorf("设备 %q 和正文 %q 应保留待核，实际结果 %+v", tc.diagram, tc.text, got)
		}
	}
}

// TestTargetTopologyRejectsTruncatedDiagramName 用途 拒绝将图上更长标签的子串作为单独设备。
// 参数 t 为包含视觉原句和同一报告正文的测试上下文。
// 返回值 无。图上实际标签被截断时仍通过会失败。
func TestTargetTopologyRejectsTruncatedDiagramName(t *testing.T) {
	job := topologyReceiptFixture("业务区部署了防火墙")
	got := targetTopologyAssets(job, []topologyVisionAsset{{DiagramName: "防火墙", DiagramQuote: "云防火墙"}})
	if slices.ContainsFunc(got, func(check AuditSubcheck) bool { return check.Status == "checked" }) {
		t.Fatal("图上只有更长的设备标签时，子串不能成为已读到的独立设备")
	}
}
