package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestReportFactsInCompoundParagraph 用途 验证同段名单、逐项分级及存储地点各有独立证据。
// 参数 t 为报告字段核对上下文。
// 返回值 无。
func TestReportFactsInCompoundParagraph(t *testing.T) {
	text := "本系统的数据分类最小单元共两类，分别是工单记录、车辆信息。" +
		"工单记录属于一般数据。车辆信息划为一般数据。" +
		"两类数据均存储于软件测试园区生产机房的数据库，不向外部传输。"
	doc := filingInventoryReportFixture(t, []string{"（四）承载数据", text}, nil)
	inv := reportFilingDataInventory(doc)
	if !inv.complete || len(inv.entries) != 2 {
		t.Errorf("清单未闭合 %v", inv.entries)
	}
	body, _, _ := carriedPairReportEvidence(doc)
	for i, word := range []string{"车辆信息", "一般数据", "生产机房", "不向外部传输"} {
		if !strings.Contains(body[i].Quote, word) || !strings.Contains(text, body[i].Quote) {
			t.Errorf("字段 %d 回引错误 %q", i, body[i].Quote)
		}
	}
	for _, clause := range []string{"数据存储位置为生产机房", "业务数据保存在本地数据中心", "数据存放在开发测试园区生产机房"} {
		if reportStorageClause(clause) != clause {
			t.Errorf("漏掉 %q", clause)
		}
	}
	for _, clause := range []string{
		"测试数据存储于本地机房",
		"数据存放在测试环境的机房",
		"计划将数据存放在主机房",
		"数据存储于备用机房用于测试",
		"数据存储位置为待定机房",
		"备份数据存储在异地机房",
	} {
		if reportStorageClause(clause) != "" {
			t.Errorf("错误认定 %q", clause)
		}
	}
}

// TestReviewDeviceBoundaries 用途 验证设备边界可接动作但不能以设备片段替代全称。
// 参数 t 为原文定位测试上下文。
// 返回值 无。
func TestReviewDeviceBoundaries(t *testing.T) {
	asset := topologyVisionAsset{DiagramName: "日志服务器", ReportName: "日志服务器", DiagramQuote: "日志服务器"}
	if name, _ := targetAssetIdentity(asset, "管理区未部署日志服务器。", "日志服务器"); name != "" {
		t.Errorf("短引文丢失否定词后错误匹配 %q", name)
	}
	if name, _ := targetAssetIdentity(asset, "管理区部署日志服务器并收集日志。", "日志服务器"); name == "" {
		t.Error("漏掉有部署依据的设备")
	}
	for text, want := range map[string]bool{
		"部署日志服务器并收集运行记录": true,
		"采用日志服务器并且负责归档":  true,
		"部署日志服务器同时进行告警":  true,
		"部署日志服务器2":       false,
		"部署日志服务器管理平台":    false,
		"部署业务日志服务器":      false,
	} {
		if q, ok := topologyExactLabelQuote(text, "日志服务器"); ok != want || ok && q != "日志服务器" {
			t.Errorf("边界不符 %s %s", text, q)
		}
	}
}

// TestReviewMarkedFields 用途 验证缺失空框时只采纳可识别的勾选值。
// 参数 t 为原件选项测试上下文。
// 返回值 无。
func TestReviewMarkedFields(t *testing.T) {
	for text, want := range map[string]string{
		"已评审 √未评审 附件名称": "no",
		"√已评审 未评审":      "yes",
		"已评审 未评审":       "",
		"√已评审 √未评审":     "",
		"已评审 √未评审通过":    "",
	} {
		got := branchChecklistChoice(filingBranchInput{known: true, text: text}, filingBranchChecklist{key: "grading_06", yes: "已评审", no: "未评审"})
		if got != want {
			t.Errorf("%q 实际 %q", text, got)
		}
	}
}

// TestReviewPublicationScope 用途 验证同图待核、日期摘要与独立问题的发布边界。
// 参数 t 为终审聚合测试上下文。
// 返回值 无。
func TestReviewPublicationScope(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "r.docx", Lines: wordLines([]string{"日期为二月"})}
	ref := doc.evidenceAt("第 1 段", "日期为二月")
	image := doc.evidenceAt("第 2 段 · 内嵌图像 a.png", "交换机")
	image.Kind, image.VisualRegionID = "image", "one"
	rows := []AuditConclusion{
		{RuleIDs: []string{"assets"}, Conclusion: "pending", CheckKey: "report_topology_scope", Reason: "需确认边界", Evidence: []Evidence{image}},
		{RuleIDs: []string{"assets"}, Conclusion: "pending", CheckKey: topologyAssetCountField, Title: topologyScopeCardTitle, Reason: "需确认数量", Evidence: []Evidence{image}},
	}
	checks := []Result{{RuleID: "assets", TopologyComparisons: []TopologyComparison{{Status: "matched", Evidence: []Evidence{image, ref}}}}}
	if got := consolidateTopologyConclusionCards(rows, checks); len(got) != 1 || !strings.Contains(got[0].Reason, "边界") {
		t.Error("同图范围与数量没有合并")
	}
	cov := &Coverage{Subchecks: []AuditSubcheck{{RuleID: "classification_date", Key: "report_commission_date", Status: "insufficient_evidence", ScopeKey: "scope", Message: "日期缺日", Evidence: []Evidence{ref}}}}
	issues := []Issue{{RuleID: "classification_date", Source: "summary", Status: "pending", Message: "日期缺日"}, {RuleID: "classification_date", Source: "summary", Status: "pending", Message: "报告落款日期没有早于备案表实填定级日期，已保留双方原件坐标"}, {RuleID: "classification_date", Source: "summary", Status: "pending", Message: "待核另一日期"}}
	cov.Subchecks = append(cov.Subchecks, AuditSubcheck{RuleID: "classification_date", Key: "core_signature_order", Status: "checked", Message: issues[1].Message, Evidence: []Evidence{ref}})
	got := BuildAuditConclusions(cov, issues, doc)
	if len(got) != 2 {
		t.Errorf("日期重复或丢失，实际 %d", len(got))
	}
	for _, row := range got {
		if row.Reason == "日期缺日" && len(row.Evidence) == 0 {
			t.Error("摘要覆盖原件")
		}
	}
}

// TestReviewClosedDeclaration 用途 验证两类数据必须逐项具备等级、同一存储地点和不外传依据。
// 参数 t 为纯合成声明测试上下文。
// 返回值 无。
func TestReviewClosedDeclaration(t *testing.T) {
	text := "本系统的数据分类最小单元共两类，分别为工单记录、车辆信息。工单记录属于一般数据。车辆信息划为一般数据。" +
		"两类数据均存储于甲园区生产机房的数据库，不向外部传输。"
	names := carriedDataNames("工单记录、车辆信息")
	for _, tc := range []struct {
		before, after string
		ok            bool
	}{
		{"", "", true}, {"共两类", "共三类", false}, {"车辆信息划为一般数据。", "", false},
		{"工单记录属于一般数据", "工单记录属于重要数据", false},
		{"两类数据均", "车辆数据", false}, {"甲园区", "乙园区", false},
		{"不向外部传输", "不向外部传输。与其他系统共享工单记录", false},
	} {
		doc := filingInventoryReportFixture(t, []string{"（四）承载数据", strings.Replace(text, tc.before, tc.after, 1)}, nil)
		got := carriedDataReportAgreement(doc, names, "甲园区生产机房")
		if (len(got) > 0) != tc.ok {
			t.Errorf("声明 %s 引文数 %d", tc.after, len(got))
		}
	}
}

// TestReviewOptionAnchors 用途 验证符号叠印保留原始引文且未选标签不会被当成实填。
// 参数 t 为表一、表三、表四选项测试上下文。
// 返回值 无。
func TestReviewOptionAnchors(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "form", FileName: "form.docx", Lines: wordLines([]string{"11电信 □22银行 □√43教育"})}
	refs, ok := parseUnitSelectionOptions(doc, unitIndustrySelection, doc.Lines)
	if !ok || len(refs) != 1 || refs[0].Quote != "□√43教育" {
		t.Errorf("选项引文 %v", refs)
	}
	if !slices.Equal(branchSelectedOptions("□公共网络 √□专用网络", "公共网络|专用网络"), []string{"专用网络"}) {
		t.Error("叠印选项未识别")
	}
	if len(branchSelectedOptions("□公共网络 □专用网络", "公共网络|专用网络")) != 0 {
		t.Error("空框被当成勾选")
	}
}

// TestReviewQualityBoundaries 用途 检验专网和公网语义边界，等级下限须同时具备三个事实。
// 参数 t 为质量发布对照测试上下文。
// 返回值 无。
func TestReviewQualityBoundaries(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", FileName: "r.docx"}
	a := doc.evidenceAt("第 1 段", "本系统采用移动互联技术，仅使用专用无线网。")
	b := doc.evidenceAt("第 2 段", "不开放互联网访问。")
	q := QualityFinding{Type: "fact_conflict", Message: "移动互联与不开放互联网访问矛盾", Evidence: []Evidence{a, b}}
	if keepQualityAtPublication(q) {
		t.Error("把专用无线接入当作开放公网")
	}
	q.Evidence[0].Quote += "同时对公网提供服务。"
	if !keepQualityAtPublication(q) {
		t.Error("真实公网冲突被丢弃")
	}
	data := doc.evidenceAt("第 3 段", "交易记录属于重要数据")
	local := Issue{Field: finalDataFloorField, Source: "local_rules", Status: "confirmed", Actual: "第二级", Expected: "第三级", Evidence: []Evidence{data, doc.evidenceAt("第 6 段", "第二级")}}
	q = QualityFinding{Category: "classification", Severity: "defect", Type: "fact_conflict", Message: "重要数据至少第三级，业务信息安全保护等级为第二级",
		Evidence: []Evidence{data, doc.evidenceAt("第 4 段", "业务信息安全保护等级为第二级"), doc.evidenceAt("第 5 段", "重要数据至少为第三级")}}
	if !repeatsLocalDataFloor(q, []Issue{local}) {
		t.Error("相同等级下限重复发布")
	}
	q.Evidence = q.Evidence[:2]
	if repeatsLocalDataFloor(q, []Issue{local}) {
		t.Error("缺少下限证据时越界合并")
	}
}

// TestReviewTopologyQuantityScope 用途 验证同图数量核销按设备范围逐一核验。
// 参数 t 为两台模拟设备的核验上下文。
// 返回值 无。
func TestReviewTopologyQuantityScope(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "doc", FileName: "r.docx"}
	image := Image{RuleID: "assets", Location: "第 4 段 · 内嵌图像 a.png", Topology: true, Data: []byte("demo")}
	picture := doc.evidenceAt(image.Location, "交换机两台")
	picture.Kind, picture.VisualRegionID = "image", visualRegionID(image)
	first := AuditSubcheck{Status: "checked", Key: topologyAssetIdentityField, RuleID: "assets", ScopeKey: "a", Evidence: []Evidence{picture, doc.evidenceAt("第 3 段", "交换机两台")}}
	count := first
	count.Key = topologyAssetCountField
	other := first
	other.ScopeKey = "b"
	if !allTopologyCountsVerified([]AuditSubcheck{first, count}, doc, image) || allTopologyCountsVerified([]AuditSubcheck{first, count, other}, doc, image) {
		t.Fatal("已核数量和未知数量范围未正确区分")
	}
}
