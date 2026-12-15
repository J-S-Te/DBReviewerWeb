package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestReviewResolutionRoutesLocatedManualFields 用途 已定位的业务待核和名录查询不应误报为技术中断。
// 参数 t 为已填写的单元格、人工待核与不可定位回执的测试上下文。
// 返回值 无。
func TestReviewResolutionRoutesLocatedManualFields(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "filing", FileName: "表单.docx"}
	ref := doc.evidenceAt("第 3 段", "√2与同行业其他系统连接")
	for _, tc := range []struct{ key, reason, want string }{
		{"filing_directory_credit", "没有对应档案", "external"},
		{"filing_directory_approved_objects", "历史未核齐", "external"},
		{"filing_unit_name", "未绑定单位名录", "external"},
		{"filing_interconnection", "需核对互联系统", "material"},
		{"filing_internal_data_flow", "单位归属不明", "material"},
		{"filing_table_6_count", "缺分类清单", "material"},
		{"unresolved", "尚未完成证据提取", "technical"},
		{"filing_interconnection", unlocatedDefectGapReason, "technical"},
	} {
		check := plannedFieldSubcheck(doc, "rule", tc.key, "核对", evaluation{Evidence: []Evidence{ref}, Manual: []string{tc.reason}})
		gap := CoverageGap{Kind: GapKindFieldUnverified, AttachmentID: "filing", SubcheckKey: check.Key, SubcheckRuleID: "rule", SubcheckScopeKey: check.ScopeKey, Reason: tc.reason}
		if got := gap.reviewKind([]AuditSubcheck{check}); got != tc.want {
			t.Errorf("%s = %s, want %s", tc.key, got, tc.want)
		}
		gap.AttachmentID = "other"
		if gap.reviewKind([]AuditSubcheck{check}) != "technical" {
			t.Error("跨材料引文不能用于分流")
		}
	}
}

// TestReviewResolutionPersonalFacts 用途 只核对同表明确列出的个人标识与实际否定勾选。
// 参数 t 为实填、否定、脱敏、单位号码等情况的上下文。
// 返回值 无。
func TestReviewResolutionPersonalFacts(t *testing.T) {
	for _, tc := range []struct{ name, choice, want string }{
		{"受理记录（申请人手机号、流水号）", "□一般个人信息 √4不涉及", "issue_found"},
		{"机构名称、业务记录（申请人手机号、流水号）", "√4不涉及", "issue_found"},
		{"企业法人手机号、单位电话", "√4不涉及", "checked"},
		{"未成年人身份证号、预约事项", "√4不涉及", "issue_found"},
		{"未采集访客身份证号", "√4不涉及", "checked"},
		{"手机号段统计", "√4不涉及", "checked"},
		{"访客身份证号码、授权时段", "√4不涉及", "issue_found"},
		{"用户手机号码", "√3涉及一般个人信息 □4不涉及", "checked"},
		{"不采集用户手机号、系统状态", "√4不涉及", "checked"},
		{"单位联系电话、企业统一社会信用代码", "√4不涉及", "checked"},
		{"匿名化后的手机号统计量", "√4不涉及", "checked"},
		{"不含个人信息的业务量、【身份证号已脱敏】", "√4不涉及", "checked"},
	} {
		doc := branchWordFixture(t, "表六（1/1）数据摸底调查表", [][]string{{"01 数据名称", tc.name}, {"06 个人信息涉及情况", tc.choice}})
		group := filingSubcheckTables(doc, 6)[0]
		checks := planFilingPersonalConditions(doc, group)
		if len(checks) == 0 || checks[0].Status != tc.want {
			t.Errorf("%s 的勾选判断与预期 %s 不符", tc.name, tc.want)
			continue
		}
		if tc.want == "issue_found" && (len(checks[0].Evidence) != 2 || checks[0].Evidence[0].Location == checks[0].Evidence[1].Location) {
			t.Error("需要数据名称与实际勾选两处坐标")
		}
	}
}

// TestReviewResolutionLinkCard 用途 同图结构化核验要吸收逐连线回执，不能丢失其他图或冲突。
// 参数 t 为两个图像区域的核验环境。
// 返回值 无。
func TestReviewResolutionLinkCard(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report}
	img := doc.evidenceAt("第 3 段 · 内嵌图像 n.png", "交换机→应用网关")
	img.Kind, img.VisualRegionID = "image", "a"
	alt := img
	alt.VisualRegionID = "b"
	checks := []Result{{RuleID: "assets", TopologyComparisons: []TopologyComparison{{Status: "matched", Field: topologyAssetIdentityField, Subject: "交换机", Evidence: []Evidence{img, doc.evidenceAt("第 2 段", "部署交换机")}}}}}
	master := AuditConclusion{Title: topologyScopeCardTitle, Conclusion: "pending", RuleIDs: []string{"assets"}, Evidence: []Evidence{img}, CheckKey: topologyAssetCountField, Reason: topologyCountUnavailable}
	link := AuditConclusion{Title: "核实连线", Conclusion: "pending", RuleIDs: []string{"assets"}, Evidence: []Evidence{img}, CheckKey: topologyDimensionKey("links"), Reason: "请确认交换机→应用网关"}
	other := link
	other.Evidence = []Evidence{alt}
	got := consolidateTopologyConclusionCards([]AuditConclusion{master, link, other}, checks)
	if len(got) != 2 || !strings.Contains(got[0].Reason, "交换机→应用网关") || got[1].Evidence[0] != alt {
		t.Errorf("同图待核未正确合并，得到%d张", len(got))
	}
}

// TestReviewResolutionCardContract 用途 检查终审卡对外提供唯一处置分类并隔离同名异对象。
// 参数 t 为同名异范围、跨规则及人工可核实结论的测试上下文。
// 返回值 无。
func TestReviewResolutionCardContract(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "doc", FileName: "材料.docx"}
	ref := doc.evidenceAt("第 4 段", "已填单位名称")
	key := "filing_directory_credit"
	c := Coverage{Status: "partial", Gaps: []CoverageGap{
		{Kind: GapKindFieldUnverified, SubcheckKey: key, SubcheckRuleID: "unit", SubcheckScopeKey: "first", AttachmentID: "doc"},
		{Kind: GapKindFieldUnverified, SubcheckKey: key, SubcheckRuleID: "unit", SubcheckScopeKey: "second", AttachmentID: "another"},
	}, Subchecks: []AuditSubcheck{{Key: key, ScopeKey: "first", RuleID: "unit", Status: "insufficient_evidence", Evidence: []Evidence{ref}}}}
	for _, scope := range []string{"first", "second"} {
		c.Conclusions = append(c.Conclusions, AuditConclusion{Conclusion: "pending", RuleIDs: []string{"unit"}, CheckKey: key, ScopeKey: scope, Evidence: []Evidence{ref}})
	}
	c.Conclusions = append(c.Conclusions, AuditConclusion{Conclusion: "defect", Evidence: []Evidence{ref}})
	if !c.classifyReviewGaps() {
		t.Fatal("未验收回执不能计为完成")
	}
	data, err := json.Marshal(c.Conclusions)
	if err != nil {
		t.Fatal(err)
	}
	var cards []struct{ ReviewKind string }
	if err := json.Unmarshal(data, &cards); err != nil {
		t.Fatal(err)
	}
	if cards[0].ReviewKind != "external" || cards[1].ReviewKind != "technical" || cards[2].ReviewKind != "" {
		t.Fatalf("分类没有随终审卡发布 %+v", cards)
	}
}

// TestReviewResolutionSameSheetDuty 用途 表六的责任部门与人员应按同表取证，报告无须重复写明。
// 参数 t 为完整、缺栏与跨表拼接的回执测试上下文。
// 返回值 无。
func TestReviewResolutionSameSheetDuty(t *testing.T) {
	reportDoc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: wordLines([]string{
		"（一）责任主体", "合成公共服务单位为该定级对象的定级责任单位，承担定级对象的网络安全和数据安全保护责任。", "（四）承载数据", "本系统处理订单数据。",
	})}
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	spec := checkpointRegistration{RuleID: carriedDataRuleID, CheckpointID: reportDataResponsibilityField, Mode: aiExtract, Bundle: bundleE, Trigger: onReport, ReportCheck: "R04-04"}
	for _, tc := range []struct{ department, officer, want string }{{"数据管理部", "测试员", "pass"}, {"数据管理部", "", "manual"}, {"", "测试员", "manual"}, {"待填写", "测试员", "manual"}} {
		doc := branchWordFixture(t, "表六（1/1）数据摸底调查表", [][]string{{"04 数据安全责任部门", tc.department, "05 数据安全负责人", tc.officer}})
		job := semanticJob{compact: true, owner: "object", docs: []Document{doc, reportDoc}, checks: []checkpointRegistration{spec}, sources: model.semanticSources(reportDoc, "object")}
		got := semanticJobReceipts(job, semanticReply{})[0].result
		if got.Status != tc.want || tc.want == "pass" && len(got.Evidence) < 3 {
			t.Errorf("want %s got %s refs %d", tc.want, got.Status, len(got.Evidence))
		}
	}
	var markup strings.Builder
	markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, fields := range [][3]string{{"1/2", "数据管理部", ""}, {"2/2", "", "测试员"}} {
		markup.WriteString(`<w:p><w:r><w:t>表六（` + fields[0] + `）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
		writeObjectFieldRows(&markup, [][]string{{"04 数据安全责任部门", fields[1], "05 数据安全负责人", fields[2]}})
		markup.WriteString(`</w:tbl>`)
	}
	markup.WriteString(`</w:body></w:document>`)
	split := parseSyntheticFilingDocx(t, markup.String())
	if len(filingSubcheckTables(split, 6)) != 2 {
		t.Fatal("样本应解析出两张独立表六")
	}
	job := semanticJob{compact: true, owner: "object", docs: []Document{split, reportDoc},
		checks: []checkpointRegistration{spec}, sources: model.semanticSources(reportDoc, "object")}
	if semanticJobReceipts(job, semanticReply{})[0].result.Status != "manual" {
		t.Fatal("不能跨表拼接责任部门与负责人")
	}
}

// TestReviewResolutionPersonalMarkAnchor 用途 同格多行选项必须定位原始勾选行。
// 参数 t 为含未选项和下行实填勾选的合成表六。
// 返回值 无。
func TestReviewResolutionPersonalMarkAnchor(t *testing.T) {
	doc := branchWordFixture(t, "表六（1/1）数据摸底调查表", [][]string{
		{"01 数据名称", "预约信息（客户手机号、日期）"},
		{"06 个人信息涉及情况", "□1涉及敏感个人信息</w:t></w:r></w:p><w:p><w:r><w:t>□3涉及一般个人信息 √4不涉及"},
	})
	checks := planFilingPersonalConditions(doc, filingSubcheckTables(doc, 6)[0])
	if len(checks) == 0 || len(checks[0].Evidence) != 2 {
		t.Fatal("缺少双边证明")
	}
	for _, line := range doc.Lines {
		if strings.Contains(line.Text, "√4不涉及") && checks[0].Evidence[0].Location != line.Location {
			t.Fatal("定位到未勾选的上一行")
		}
	}
}

// TestReviewResolutionStorageIdentity 用途 限定存储缺口按原件和结构化原因归并，保留各实填入口。
// 参数 t 为相同地点重复引文、另一报告与独立问题的合成回执。
// 返回值 无。
func TestReviewResolutionStorageIdentity(t *testing.T) {
	site := Evidence{AttachmentID: "form", Location: "第 8 段", Quote: "√1本地机房"}
	note := Evidence{AttachmentID: "report", Location: "第 5 段", Quote: "本系统涉及传输、存储、使用"}
	master := AuditConclusion{ID: "comprehensive:data", ScopeKey: "one", CheckKey: filingReportDataPair, Conclusion: "pending", storageGapOnly: true, Reason: "请核对存储地。", Evidence: []Evidence{site, note}}
	other := AuditConclusion{CheckKey: "report_data_storage_location", Conclusion: "pending", Reason: processingLocationGap, Evidence: []Evidence{note, note}}
	if got := consolidateStorageReviews([]AuditConclusion{master, other}); len(got) != 1 {
		t.Fatal("相同位置被当成多个疑点")
	}
	other.Evidence[1].AttachmentID = "another"
	if got := consolidateStorageReviews([]AuditConclusion{master, other}); len(got) != 2 {
		t.Fatal("误并其他材料")
	}
}

// TestReviewResolutionActionableCard 用途 同一数据项的重复否定共用一项补正，独立语义意见保留。
// 参数 t 为当前对象、其他数据和不同核对口径的发布上下文。
// 返回值 无。
func TestReviewResolutionActionableCard(t *testing.T) {
	const data = "预约信息（用户手机号、日期）"
	doc := branchWordFixture(t, "表六（1/1）数据摸底调查表", [][]string{{"01 数据名称", data}, {"06 个人信息涉及情况", "√4不涉及"}})
	r := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: wordLines([]string{
		"（四）承载数据", "本系统承载的数据包括" + data + "，不涉及个人信息。", "申请人手机号，不涉及个人信息。",
	})}
	doc.Lines = append(doc.Lines, Line{Location: "第 8 段", Text: "定级对象名称：预约系统"})
	r.Lines = append(r.Lines, Line{Location: "第 4 段", Text: "定级对象名称：预约系统"})
	checks := planFilingPersonalConditions(doc, filingSubcheckTables(doc, 6)[0])
	for _, tc := range []struct {
		pos   int
		quote string
		want  int
	}{{1, data, 1}, {2, "申请人手机号", 2}} {
		evidence := []Evidence{r.evidenceAt(r.Lines[tc.pos].Location, tc.quote), r.evidenceAt(r.Lines[tc.pos].Location, "不涉及个人信息")}
		q := &QualityReview{Status: "complete", Findings: []QualityFinding{{Category: "text", Type: "fact_conflict", Severity: "advisory", Message: "手机号与不涉及个人信息的说法矛盾", Evidence: evidence}}}
		cards := BuildAuditConclusions(&Coverage{Subchecks: checks, Quality: q}, nil, doc, r)
		if len(cards) != tc.want || tc.want == 1 && (cards[0].Conclusion != "defect" || len(cards[0].Evidence) != 4) {
			t.Errorf("预期%d张保留全部证据，实际%d", tc.want, len(cards))
		}
	}
}

// TestReviewResolutionFlowScopes 用途 内部流出与外部无交互不能直接证明同一事实矛盾。
// 参数 t 为同表及异表流转回执的测试上下文。
// 返回值 无。
func TestReviewResolutionFlowScopes(t *testing.T) {
	doc := Document{Kind: form, AttachmentID: "f", FileName: "表.docx", Lines: wordLines([]string{"数据流出单位1 服务部", "√4无交互", "定级对象名称：预约系统"})}
	refs := []Evidence{doc.evidenceAt("第 1 段", doc.Lines[0].Text), doc.evidenceAt("第 2 段", doc.Lines[1].Text)}
	for _, scope := range []string{"same", "another"} {
		checks := []AuditSubcheck{
			{RuleID: carriedDataRuleID, Key: filingInternalFlowField, ScopeKey: "same", Status: "insufficient_evidence", Evidence: refs[:1], Message: "核对内部归属"},
			{RuleID: carriedDataRuleID, Key: filingExternalInteractionField, ScopeKey: scope, Status: "checked", Evidence: refs[1:]},
		}
		q := &QualityReview{Status: "complete", Findings: []QualityFinding{{Category: "text", Type: "fact_conflict", Severity: "advisory", Message: "数据流出与无交互矛盾", Evidence: refs}}}
		cards := BuildAuditConclusions(&Coverage{Subchecks: checks, Quality: q}, nil, doc)
		if scope == "same" && (len(cards) != 1 || cards[0].Conclusion != "pending" || len(cards[0].Evidence) != 2 || !strings.Contains(cards[0].Reason, "内部")) {
			t.Errorf("同表的归属应归为一项人工核对，实际%d", len(cards))
		}
		if scope == "another" && len(cards) != 2 {
			t.Errorf("误并其他表的证据 %d", len(cards))
		}
	}
}

// TestReviewResolutionDistinctSites 用途 发布卡优先给出实填存储地点和报告原句，独立明细保持完整。
// 参数 t 为多选、同段异引文和其他已查字段的上下文。
// 返回值 无。
func TestReviewResolutionDistinctSites(t *testing.T) {
	f := comprehensiveDataForm(t, [3]string{"记录、日志", "一般数据", "√2公有云：甲平台\n√4政务云：乙平台"})
	d := carriedGradeReportFixture("记录、日志均为一般数据。数据处理活动包括存储、使用。", "第二级")
	rows := comprehensiveData(f, d)
	for i := range rows {
		rows[i].ObjectID = "object"
	}
	c := &Coverage{Comprehensive: &ComprehensiveReview{Items: rows}}
	roles := newConclusionSourceIndex([]Document{f, d})
	cards := c.Comprehensive.publishComprehensive(nil, roles)
	if len(cards) != 1 {
		t.Fatalf("存储地点缺口应共用一项，实际%d", len(cards))
	}
	cards[0].Evidence = append(cards[0].Evidence, f.evidenceAt("第 1 段", "清单"), f.evidenceAt("第 2 段", "数据名称"))
	cards = DeduplicateConclusionEvidence(cards)
	preview := buildConclusionCitationPreview(cards[0], roles)
	if preview == nil || len(preview.Evidence) > 4 {
		t.Fatal("遗漏展示上限")
	}
	var shown string
	for _, ref := range preview.Evidence {
		shown += ref.Quote
	}
	for _, term := range []string{"甲平台", "乙平台", "存储、使用"} {
		if !strings.Contains(shown, term) {
			t.Errorf("缺少必要入口 %s", term)
		}
	}
}

// TestReviewResolutionOneLinkNotice 用途 图像缺口和连线明细只展示一次，保留图像证据。
// 参数 t 为同图两种来源的核验记录。
// 返回值 无。
func TestReviewResolutionOneLinkNotice(t *testing.T) {
	const edge = "接入网关→交换机"
	master := AuditConclusion{Reason: "需核实设备连线「" + edge + "」"}
	detail := AuditConclusion{Reason: edge + " · " + unverifiedLinkMessage(edge), CheckKey: topologyDimensionKey("links"), Evidence: []Evidence{{Quote: edge, Kind: "image"}}}
	mergeTopologyCardNotice(&master, detail)
	if strings.Count(master.Reason, edge) != 1 || len(master.Evidence) != 1 {
		t.Fatal("同图连线应只列一次并保留原图")
	}
}
