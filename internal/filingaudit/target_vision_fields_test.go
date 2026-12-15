package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestCloudCertificateFieldComparison 用途 验证表四合并格中可核对的两项不被编号缺口覆盖。
// 参数 t 为合成表四原文和证明图片读数的测试上下文。
// 返回值 无，已核字段丢失、实填差异漏报或号码泄露时失败。
func TestCloudCertificateFieldComparison(t *testing.T) {
	for _, tc := range []struct {
		number, level, status, message string
	}{
		{"ZX34000123", "第三级", "checked", "实填一致"},
		{platformNumberMask, "第三级", "insufficient_evidence", "平台名称、保护等级与表四一致"},
		{"____", "第三级", "insufficient_evidence", "平台名称、保护等级与表四一致"},
		{platformNumberMask, "第二级", "issue_found", "不一致的项目：保护等级"},
	} {
		doc := cloudCertificateSetFixture(t, "_合成平台 _", "_等保三级_", tc.number)
		raw := `{"name":"合成平台","level":"` + tc.level + `","number":"ZX34000123"}`
		check := cloudCertificateSetReceipts(t, doc, []string{raw})[0]
		if check.Status != tc.status || !strings.Contains(check.Message, tc.message) ||
			len(check.Evidence) < 2 || tc.status != "checked" && !strings.Contains(check.Message, "备案编号待核") {
			t.Errorf("期望 %s 和逐项比对结论，得到 %s %s，证据 %d", tc.status, check.Status, check.Message, len(check.Evidence))
		}
		data, err := json.Marshal(check)
		if err != nil || strings.Contains(strings.ToLower(string(data)), "zx34000123") {
			t.Fatal("公开回执不能包含原始备案编号")
		}
	}
}

// TestTargetTopologySeparatesDeviceLabels 用途 核对设备待核保留硬件和安全设备，排除逻辑节点。
// 参数 t 为图像标签及同报告文字的合成测试上下文。
// 返回值 无，非设备误报或真实设备缺口消失时失败。
func TestTargetTopologySeparatesDeviceLabels(t *testing.T) {
	job := topologyReceiptFixture("业务区接入互联网用户。")
	var assets []topologyVisionAsset
	for _, label := range []string{"业务区", "互联网用户", "运维人员", "政务外网", "Linux", "Windows Server 2019",
		"Redis", "MySQL", "监控软件", "合成系统数据库", "数据库服务器", "用户终端", "监控设备", "防火墙"} {
		assets = append(assets, topologyVisionAsset{Name: label})
	}
	got := targetTopologyAssets(job, assets)
	if len(got) != 1 || got[0].Status != "insufficient_evidence" ||
		got[0].finding.DiagramAssetName != "数据库服务器、用户终端、监控设备、防火墙" {
		t.Fatalf("设备待核只应保留实际硬件和安全设备，得到 %+v", got)
	}
}

// TestTargetTopologyPeerContext 用途 验证补充章节只为同一对象提供当前互联证据。
// 参数 t 为同报告原文、规划描述和其他对象材料的合成测试上下文。
// 返回值 无，遗漏正向证据、混入外部材料或用于设备核验时失败。
func TestTargetTopologyPeerContext(t *testing.T) {
	fixture := topologyReceiptFixture("业务区设置了防火墙。")
	sources := fixture.sources
	for _, row := range []struct{ section, location, prose string }{
		{"R03", "第 20 段", "本系统通过行业专网与合成系统数据库互联。"},
		{"R10", "第 45 段", "本系统通过专线访问协作系统数据库。"},
		{"R03", "第 21 段", "本系统拟通过专线访问规划系统数据库。"},
		{"R03", "第 22 段", "本系统通过专线访问其他系统数据库。"},
	} {
		fixture.doc.Lines = append(fixture.doc.Lines, Line{Location: row.location, Text: row.prose})
		src := preparedSource{Prompt: promptSource{ID: row.location, Text: row.prose,
			Metadata: &sourceMetadata{DocType: report, SectionCode: row.section}}, Ref: fixture.doc.evidenceAt(row.location, row.prose)}
		if row.location == "第 22 段" {
			src.Ref.AttachmentID = "other"
		}
		sources = append(sources, src)
	}
	job, ok := prepareTargetVisionJob(fixture.doc, fixture.image, sources)
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	wire, err := model.targetVisionWire(job)
	if !ok || err != nil || !strings.Contains(string(wire), "合成系统数据库") ||
		!strings.Contains(string(wire), "协作系统数据库") || containsOne(string(wire), []string{"规划系统数据库", "其他系统数据库"}) {
		t.Errorf("应只补充同一对象当前实际互联的文字")
	}
	outcome := verifyTargetVision(job, []byte(`{"connections":["行业专网->合成系统数据库"]}`))
	if !slices.ContainsFunc(outcome.details, func(item AuditSubcheck) bool {
		return item.Key == topologyDimensionKey("links") && item.Status == "checked" &&
			len(item.Evidence) == 2 && item.Evidence[1].Location == "第 20 段" && !strings.Contains(item.Message, "R02")
	}) {
		t.Error("应定位跨章节互联原文，不能误标来源为 R02")
	}
	item := topologyVisionItem{Dimension: "links", Status: "match", Observed: "专线->协作系统数据库",
		Citation: aiCitation{SourceID: "第 45 段", Quote: "本系统通过专线访问协作系统数据库"}}
	if got := verifyTopologyDimensions(job, []topologyVisionItem{item}); len(got) != 1 {
		t.Error("实际记录的具名对端数据库访问应当可供连线核对")
	}
	item.Observed = "专线->其他数据库"
	if got := verifyTopologyDimensions(job, []topologyVisionItem{item}); len(got) != 0 {
		t.Error("不得用其他对端核实本条连线")
	}
	if _, ok := targetAliasReport(job, "合成系统数据库"); ok {
		t.Error("互联证据不能作为设备部署依据")
	}
}

// TestCloudCertificateUnreadNumber 用途 验证证明图未读出编号时保留已核名称和等级。
// 参数 t 为单平台表四及局部清晰图片的合成测试上下文。
// 返回值 无，未读字段被误标为已脱敏、核验成功或覆盖其他两项时失败。
func TestCloudCertificateUnreadNumber(t *testing.T) {
	doc := cloudCertificateSetFixture(t, "合成云", "等保三级", "ZX34000123")
	checks := cloudCertificateSetReceipts(t, doc, []string{`{"name":"合成云","level":"第三级","number":""}`})
	got := checks[0]
	if got.Status != "insufficient_evidence" || !strings.Contains(got.Message, "平台名称、保护等级与表四一致") ||
		!strings.Contains(got.Message, "备案编号待核") || !strings.Contains(got.Evidence[0].Quote, "备案编号未读清") {
		t.Errorf("局部可读的图片应只标记编号待核，得到 %s %s", got.Status, got.Message)
	}
}
