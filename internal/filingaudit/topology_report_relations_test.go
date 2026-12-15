package filingaudit

import (
	"strings"
	"testing"
)

// TestTopologyReportPlacements 用途 核对多项部署的区域、成员、完整性及原句上下文。
// 参数 t 为区域部署与双向语序的合成测试上下文。
// 返回值 无，区域串用、截断否定、遗漏声明或误认同名成员时失败。
func TestTopologyReportPlacements(t *testing.T) {
	const observed = "入口区部署代理和安全网关，运维区部署管理平台"
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{"（1）在入口区，部署了代理与安全网关；（2）管理平台位于运维区内", true},
		{"运维区内部署了管理平台，入口区部署安全网关、代理", true},
		{"代理和安全网关，均部署在入口区。管理平台，位于运维区", true},
		{"入口区部署了代理、管理平台，运维区部署安全网关", false},
		{"入口区部署代理和安全网关，运维区部署管理平台0台", false},
		{"入口区部署代理和安全网关，运维区部署管理平台；另一区未部署数据库", true},
		{"入口区部署代理和安全网关，运维区部署管理平台01", false},
		{"备用入口区部署代理和安全网关，运维区部署管理平台", false},
		{"入口区部署代理和安全网关，运维区未部署管理平台", false},
		{"假设" + observed, false},
		{"另一系统的报告：" + observed, false},
	} {
		item := topologyVisionItem{Dimension: "deployment", Observed: observed}
		if topologyObservationSupported(item, tc.text, tc.text) != tc.ok {
			t.Errorf("部署关系与预期不符 %q", tc.text)
		}
	}
}

// TestTopologyReportDeploymentSources 用途 验证多条署名来源仅可用同份报告的实际部署互补。
// 参数 t 为含多段 R02、错引和跨材料的回归上下文。
// 返回值 无，遗漏出处、错引能触发补证或越过报告边界时失败。
func TestTopologyReportDeploymentSources(t *testing.T) {
	const observed = "门户区部署转发服务和防护设备，业务区部署授权主机"
	const first = "在门户区，部署了转发服务和防护设备"
	const second = "（2）授权主机位于业务区内"
	job := topologyReceiptFixture(first + "；终端区部署操作台。")
	other := topologyReceiptFixture(second).sources[0]
	other.Prompt.ID = "r02-11"
	other.Ref.Location = "第 11 段"
	job.sources = append(job.sources, other)
	item := topologyVisionItem{Dimension: "deployment", Observed: observed, Status: "match",
		Citation: aiCitation{SourceID: "r02-10", Quote: first}}
	checks := verifyTopologyDimensions(job, []topologyVisionItem{item})
	if len(checks) != 1 || checks[0].Status != "checked" || len(checks[0].Evidence) != 3 {
		t.Fatalf("应同时保留图示及两处部署原句 %+v", checks)
	}
	refs := checks[0].Evidence[1:]
	if refs[0].Quote != first || refs[1].Quote != second || refs[0].Location == refs[1].Location {
		t.Fatalf("缺少可回查的独立原句 %+v", refs)
	}
	item.Citation.Quote = "终端区部署操作台"
	if wrong := verifyTopologyDimensions(job, []topologyVisionItem{item}); len(wrong) != 1 ||
		wrong[0].Status != "insufficient_evidence" {
		t.Error("无关引文不得启动自动补证")
	}
	job.sources[1].Prompt.Metadata.SectionCode = "R05"
	if len(topologyDeploymentEvidence(job, observed)) != 0 {
		t.Error("其他章节不得为缺失部署补证")
	}
	job.sources[1].Prompt.Metadata.SectionCode = "R02"
	job.sources[1].Ref.AttachmentID = "other"
	if len(topologyDeploymentEvidence(job, observed)) != 0 {
		t.Error("其他报告不得补证")
	}
}

// TestTopologyReportBoundary 用途 确定两个区域间实际交换所经过的设备，禁止替换区域或扩写隔离。
// 参数 t 为区域次序、设备身份和边界作用的测试上下文。
// 返回值 无，错误认定边界职责或真实交换关系未命中时失败。
func TestTopologyReportBoundary(t *testing.T) {
	const text = "接入区和在办公区之间，通过防火墙进行跨域数据交换互通"
	for _, tc := range []struct {
		observed, source string
		ok               bool
	}{
		{"办公区与接入区之间设有防火墙", text, true},
		{"接入区与办公区之间的防火墙", text, true},
		{"接入区与办公区之间设有网闸", text, false},
		{"接入区与办公区之间由防火墙隔离", text, false},
		{"接入区与运维区之间设有防火墙", text, false},
		{"接入区与办公区之间设有防火墙", "接入区和办公区互通，接入区部署了防火墙", false},
		{"接入区与办公区之间设有防火墙", "接入区与办公区之间设有防火墙02", false},
		{"接入区与办公区之间设有防火墙", "拟在接入区与办公区之间设有防火墙", false},
	} {
		item := topologyVisionItem{Dimension: "boundary", Observed: tc.observed}
		if topologyObservationSupported(item, tc.source, tc.source) != tc.ok {
			t.Errorf("边界依据不符合预期 %s / %s", tc.observed, tc.source)
		}
	}
}

// TestTopologyReportEdges 用途 验证经由路径与并列宾语的逐边取证和方向约束。
// 参数 t 为正文关系、线型及端点的测试上下文。
// 返回值 无，遗漏原句、跨越中继、串用并列对象或倒置访问方向时失败。
func TestTopologyReportEdges(t *testing.T) {
	const route = "值班人员，通过管控网关，访问Demo平台"
	const peers = "业务主机，与共享存储和档案库互通"
	for _, tc := range []struct {
		text, kind, from, to string
		ok                   bool
	}{
		{route, "undirected", "值班人员", "管控网关", true},
		{route, "undirected", "demo平台", "管控网关", true},
		{route, "undirected", "值班人员", "Demo平台", false},
		{route, "directed", "管控网关", "Demo平台", false},
		{route, "access", "Demo平台", "管控网关", false},
		{"若" + route, "undirected", "值班人员", "管控网关", false},
		{"未配置管控网关，" + route, "undirected", "管控网关", "Demo平台", false},
		{peers, "mutual", "业务主机", "档案库", true},
		{peers, "undirected", "共享存储", "业务主机", true},
		{peers, "mutual", "共享存储", "档案库", false},
		{"业务主机与共享存储和档案库互通", "mutual", "共享存储", "档案库", false},
		{"业务主机，与共享存储和档案库不互通", "mutual", "业务主机", "档案库", false},
		{"业务主机，与共享存储和档案库经网关互通", "mutual", "业务主机", "共享存储", false},
		{"业务主机，网关与共享存储和档案库互通", "mutual", "业务主机", "共享存储", false},
		{"业务主机连接档案库服务器", "directed", "业务主机", "档案库", false},
	} {
		edge := topologyEdge{Kind: tc.kind, From: tc.from, To: tc.to}
		got := edge.reportQuote(parseTopologyLinks(tc.text))
		if (got != "") != tc.ok || tc.ok && got != tc.text {
			t.Errorf("%s %s %s / %s，实际引文 %q", tc.kind, tc.from, tc.to, tc.text, got)
		}
	}
}

// TestTopologyReportContainment 用途 区分归属、互通线索、其他对象或尚未落实的部署。
// 参数 t 为单图同报告的合成关系测试上下文。
// 返回值 无，缺失可核原句或拿相邻文字证明归属时失败。
func TestTopologyReportContainment(t *testing.T) {
	for _, tc := range []struct {
		text     string
		ok, hint bool
	}{
		{"归档服务部署于管理区内", true, false},
		{"在管理区，设置了归档服务", true, false},
		{"应用主机，与归档服务和镜像库互通", false, true},
		{"安全管理区部署了归档服务", false, false},
		{"管理区部署了代理，数据区部署归档服务", false, false},
		{"如果管理区部署了归档服务", false, false},
		{"拟在管理区部署了归档服务", false, false},
		{"管理区部署了代理和归档服务01", false, false},
	} {
		check := topologyContainment(topologyReceiptFixture(tc.text), "管理区", "归档服务")
		if (check.Status == "checked") != tc.ok || (len(check.Evidence) > 1) != (tc.ok || tc.hint) ||
			tc.hint && !strings.Contains(check.Message, "互通") {
			t.Errorf("%s，实际 %s / %s", tc.text, check.Status, check.Message)
		}
	}
}
