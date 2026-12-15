package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestAssetScopeCloudCustomer 用途 验证物理环境待核不能用不适用的云服务商空格佐证。
// 参数 t 为真实表四分支规划与语义回执归并的测试上下文。
// 返回值 无。
func TestAssetScopeCloudCustomer(t *testing.T) {
	const hint = "模型提示（待人工核对）：报告未明确实际部署地点及网络管理部门；备案表云平台运维地点未填写。"
	for _, tc := range []struct {
		role         string
		customerOnly bool
	}{
		{"□云服务商 √云服务客户", true},
		{"√云服务商 □云服务客户", false},
		{"√云服务商 √云服务客户", false},
		{"□云服务商 □云服务客户", false},
	} {
		t.Run(tc.role, func(t *testing.T) {
			filing := branchWordFixture(t, "表四 新技术新应用场景", [][]string{
				{"是否采用云计算技术", "√是 □否"}, {"责任主体类型", tc.role},
				{"云平台基础设施地点", ""}, {"云平台运维地点", ""},
				{"云服务客户运维地点", "合成运维中心"},
			})
			doc := Document{Kind: report, FileName: "报告.docx", AttachmentID: "report", Lines: wordLines([]string{"系统已部署于业务云。"})}
			spec := checkpointRegistration{RuleID: "assets", CheckpointID: "report_physical_environment", ReportCheck: "R02-02"}
			job := semanticJob{compact: true, bundle: bundleB, docs: []Document{filing, doc}, checks: []checkpointRegistration{spec}}
			receipt := semanticReceipt{spec: spec, result: Result{RuleID: "assets", Status: "manual", Message: hint,
				Evidence: []Evidence{anchoredFilingLine(doc, doc.Lines[0])}}}
			coverage := &Coverage{Subchecks: planFilingBranchSubchecks(job.docs)}
			_, err := reconcileSemanticJobs([]semanticJob{job}, []semanticOutcome{{receipts: []semanticReceipt{receipt}}}, coverage, true)
			if err != nil || len(coverage.Gaps) != 1 {
				t.Fatalf("应保留独立物理环境待核，错误 %v，缺口 %+v", err, coverage.Gaps)
			}
			reason := coverage.Gaps[0].Reason
			if strings.Contains(reason, "云平台运维地点未填写") == tc.customerOnly ||
				!strings.Contains(reason, "网络管理") || !strings.Contains(reason, "部署地点") {
				t.Errorf("根据已选角色约束物理环境依据，实际 %s", reason)
			}
		})
	}
}

// TestAssetScopeTopologyQuantity 用途 验证同图同段已核部署后数量待核归入主卡，独立事项与异图保留。
// 参数 t 为生产终审聚合和证据归属测试上下文。
// 返回值 无。
func TestAssetScopeTopologyQuantity(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", ScopeID: "one", FileName: "报告.docx",
		Lines: wordLines([]string{"办公区部署业务交换机", "网络拓扑图"})}
	prose := anchoredFilingLine(doc, doc.Lines[0])
	image := doc.evidenceAt("第 2 段 · 内嵌图像 drawing.png", "办公区业务交换机")
	image.Kind, image.VisualRegionID = "image", "physical"
	location := image
	location.Kind, location.Quote = "image_location", ""
	checks := []Result{{RuleID: "assets", Status: "manual", TopologyComparisons: []TopologyComparison{
		{Status: "matched", Field: topologyAssetIdentityField, Subject: "业务交换机", Evidence: []Evidence{image, prose}},
	}}}
	for _, tc := range []struct {
		name, note string
		want       int
	}{
		{"同图", "文中未载设备台数", 1},
		{"图文待核先归入同图", "文中未载设备台数", 1},
		{"位置独立待核", "请确认部署位置是否与分区一致", 2},
		{"附同位置空引文", "文中未载设备台数", 1},
		{"另有未覆盖原文", "文中未载设备台数", 2},
		{"异图", "文中未载设备台数", 2},
		{"同段不同设备", "文中未载设备台数", 2},
		{"无视觉实证", "文中未载设备台数", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deployment := AuditSubcheck{RuleID: "assets", Key: topologyDimensionKey("deployment"), Status: "checked", Evidence: []Evidence{image, prose}}
			switch tc.name {
			case "异图":
				deployment.Evidence[0].VisualRegionID = "other"
			case "同段不同设备":
				deployment.Evidence[1].Quote = "管理区部署审计终端"
			case "无视觉实证":
				deployment.Status = "insufficient_evidence"
			}
			coverage := &Coverage{Subchecks: []AuditSubcheck{
				{RuleID: "assets", Key: topologyAssetCountField, Title: topologyScopeCardTitle, Status: "insufficient_evidence", Evidence: []Evidence{location}, Message: topologyCountUnavailable},
				{RuleID: "assets", Key: "report_equipment_deployment", Status: "insufficient_evidence", Title: "R02-06", Evidence: []Evidence{prose}, Message: tc.note},
				deployment,
			}}
			if tc.name == "附同位置空引文" || tc.name == "另有未覆盖原文" {
				extra := prose
				extra.Quote = ""
				if tc.name == "另有未覆盖原文" {
					extra.Location = "第 5 段"
					extra.WordAnchor = Evidence{}.WordAnchor
				}
				coverage.Subchecks[1].Evidence = append(coverage.Subchecks[1].Evidence, extra)
			}
			if tc.name == "图文待核先归入同图" {
				coverage.Subchecks[0].Key = "report_topology_scope"
				coverage.Subchecks[0].Title = "拓扑图与报告的图文差异"
			}
			if tc.name == "无视觉实证" {
				coverage.Subchecks = coverage.Subchecks[:2]
			}
			cards := BuildAuditConclusionsWithResults(coverage, nil, checks, doc)
			if len(cards) != tc.want || !slices.ContainsFunc(cards, func(card AuditConclusion) bool {
				return card.Conclusion == "pending" && strings.Contains(card.Reason, tc.note)
			}) {
				t.Fatalf("独立待核与同图数量归属不符 %+v", cards)
			}
			if tc.want == 1 && (cards[0].CheckKey != topologyAssetCountField || len(cards[0].Evidence) != 2) {
				t.Fatalf("主卡应同时保留原图与正文 %+v", cards[0])
			}
		})
	}
}

// TestAssetScopeKeepsIndependentNotes 用途 验证通道提示剔除后，具体原件问题仍能定位并独立核实。
// 参数 t 为已绑定报告引文的语义回执上下文。
// 返回值 无。
func TestAssetScopeKeepsIndependentNotes(t *testing.T) {
	const prefix = "模型提示（待人工核对）："
	for _, tc := range []struct{ key, note, keep, exclude string }{
		{"report_physical_environment", "网络管理单位与运维单位的分工未明确；表四平台运维地点为空。", "分工未明确", "表四"},
		{"report_equipment_deployment", "业务区缺少服务器台数；图标由视觉通道核查。", "缺少服务器台数", "视觉通道"},
		{"report_equipment_deployment", "业务区缺少服务器台数，图标由视觉通道核查。", "缺少服务器台数", "视觉通道"},
	} {
		ref := Evidence{AttachmentID: "report", Location: "第 2 段", Quote: "设备位于业务区"}
		receipt := semanticReceipt{spec: checkpointRegistration{RuleID: "assets", CheckpointID: tc.key},
			result: Result{RuleID: "assets", Status: "manual", Message: prefix + tc.note, Evidence: []Evidence{ref}}}
		shapeAssetReceipt(&receipt, semanticJob{bundle: bundleB, customerOnly: true}, nil)
		got := receipt.result
		if got.Status != "manual" || !strings.Contains(got.Message, tc.keep) || strings.Contains(got.Message, tc.exclude) ||
			!slices.Equal(got.Evidence, []Evidence{ref}) {
			t.Errorf("应只保留当前报告的核验内容和引文，得到 %+v", got)
		}
	}
}
