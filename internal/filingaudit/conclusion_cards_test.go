package filingaudit

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestConclusionCardsAbsorbOnlyUnlocatedPending 用途 验证同对象同规则的确证缺陷接管无坐标占位。
// 参数 t 为已定位的定级日期与多个并发待核的测试上下文。
// 返回值 无。
func TestConclusionCardsAbsorbOnlyUnlocatedPending(t *testing.T) {
	doc := batchCrossFixtureReport("report", "合成甲系统", "260001", "", "", "", "")
	doc.Lines = append(doc.Lines, Line{Location: "第 91 段", Text: "定级日期为2026年5月15日"})
	ref := doc.evidenceAt("第 91 段", "定级日期为2026年5月15日")
	gap := CoverageGap{Kind: GapKindFieldUnverified, SubcheckRuleID: "classification_date",
		SubcheckKey: "report_date_claim", Reason: unlocatedDefectGapReason}
	coverage := &Coverage{Gaps: []CoverageGap{gap}}
	issues := []Issue{
		{ID: "precise", RuleID: "classification_date", CheckKey: "report_classification_date",
			Source: "local_rules", Kind: "defect", Status: "confirmed", Message: "报告定级日期相互矛盾", Evidence: []Evidence{ref}},
		{ID: "no-coordinate", RuleID: "classification_date", CheckKey: "report_date_claim", Source: "deepseek",
			Kind: "pending", Status: "pending", Message: "定级日期填写错误；" + unlocatedDefectMessage},
		{ID: "summary", RuleID: "classification_date", Source: "summary", Kind: "pending", Status: "pending",
			Message: "【待核实】报告定级日期相互矛盾"},
		{ID: "mixed-summary", RuleID: "classification_date", Source: "summary", Kind: "pending", Status: "pending",
			Message: "报告定级日期相互矛盾，同时投运年份需复核"},
		{ID: "manual", RuleID: "classification_date", CheckKey: "report_commission_date",
			Source: "deepseek", Kind: "pending", Status: "pending", Message: "投入运行日期是否早于验收仍待人工核对"},
		{ID: "review-range", RuleID: "classification_date", Source: "summary", Kind: "pending", Status: "pending",
			Message: "需查看原件的另一处日期", ReviewLocations: []IssueReviewLocation{
				{Label: "实填位置", Evidence: doc.evidenceAt("第 92 段", "")}}},
	}
	got := BuildAuditConclusions(coverage, issues, doc)
	var ids []string
	for _, item := range got {
		ids = append(ids, item.ID)
	}
	if !slices.Equal(ids, []string{"issue:precise", "issue:mixed-summary", "issue:manual", "issue:review-range"}) ||
		len(coverage.Gaps) != 1 || coverage.Gaps[0] != gap {
		t.Fatalf("只应收口同对象的无坐标占位并保留原始缺口：%+v，缺口=%+v", got, coverage.Gaps)
	}
}

// TestConclusionCardsKeepUnknownOrDifferentOwners 用途 验证同规则缺陷不能归并其他对象或归属不明的摘要。
// 参数 t 为两个有独立对象编号的报告和多个无坐标事项。
// 返回值 无。
func TestConclusionCardsKeepUnknownOrDifferentOwners(t *testing.T) {
	a := batchCrossFixtureReport("first", "合成甲系统", "260001", "", "", "", "")
	b := batchCrossFixtureReport("second", "合成乙系统", "260002", "", "", "", "")
	issues := []Issue{
		{ID: "precise", RuleID: "assets", CheckKey: "scope", Kind: "defect", Source: "local_rules",
			Status: "confirmed", Message: "架构内容不一致", Evidence: []Evidence{a.evidenceAt("第 8 段", "缺陷实填值")}},
		{ID: "same", RuleID: "assets", CheckKey: "*", Kind: "pending", Source: "summary",
			Status: "pending", Message: "原件内有独立事项需继续核实。", Evidence: []Evidence{a.evidenceAt("", "")}},
		{ID: "independent", RuleID: "assets", Kind: "pending", Source: "summary",
			Status: "pending", Message: "外部互联链路是否由本单位运营需人工核对", Evidence: []Evidence{a.evidenceAt("", "")}},
		{ID: "different", RuleID: "assets", CheckKey: "summary_scope", Kind: "pending", Source: "summary",
			Status: "pending", Message: "另一对象的架构待核", Evidence: []Evidence{b.evidenceAt("", "")}},
		{ID: "unknown", RuleID: "assets", Kind: "pending", Source: "summary", Status: "pending", Message: "另有架构待核"},
	}
	a.Lines = append(a.Lines, Line{Location: "第 8 段", Text: "缺陷实填值"})
	got := BuildAuditConclusions(&Coverage{}, issues, a, b)
	var ids []string
	for _, item := range got {
		ids = append(ids, item.ID)
	}
	if !slices.Equal(ids, []string{"issue:precise", "issue:independent", "issue:different", "issue:unknown"}) {
		t.Fatalf("多对象批次只能收口明确归属同一对象的无坐标摘要：%+v", got)
	}
}

// TestConclusionCardsPreserveDistinctDataSheetFindings 用途 验证同字段的不同问题类型及实际值仍独立。
// 参数 t 为跨表六的格式缺陷、实际值冲突和另一项待核的测试上下文。
// 返回值 无。
func TestConclusionCardsPreserveDistinctDataSheetFindings(t *testing.T) {
	doc := Document{AttachmentID: "form", FileName: "表.docx", Kind: form, Lines: []Line{
		{Location: "第 50 段", Text: "月增长量", FormRow: &filingFormRow{Table: 6, Page: 1,
			Cells: []filingFormCell{{Location: "第 50 段"}}}},
		{Location: "第 60 段", Text: "月增长量", FormRow: &filingFormRow{Table: 6, Page: 2,
			Cells: []filingFormCell{{Location: "第 60 段"}}}},
		{Location: "第 70 段", Text: "月增长量", FormRow: &filingFormRow{Table: 6, Page: 3,
			Cells: []filingFormCell{{Location: "第 70 段"}}}},
	}}
	var issues []Issue
	for i, row := range doc.Lines {
		issues = append(issues, Issue{ID: fmt.Sprint(i), RuleID: "carried_data", CheckKey: "filing_form_branch_monthly_growth",
			FindingType: "format", Kind: "defect", Status: "confirmed", Source: "local_rules",
			Message: "月增长量单位不符", Evidence: []Evidence{doc.evidenceAt(row.Location, row.Text)}})
	}
	for _, different := range []Issue{
		{ID: "other-type", FindingType: "missing"},
		{ID: "other-value", FindingType: "format", Actual: "100"},
	} {
		different.RuleID, different.CheckKey = issues[0].RuleID, issues[0].CheckKey
		different.Kind, different.Status, different.Source = issues[0].Kind, issues[0].Status, issues[0].Source
		different.Message, different.Evidence = issues[0].Message, issues[0].Evidence
		issues = append(issues, different)
	}
	got := BuildAuditConclusions(&Coverage{}, issues, doc)
	if len(got) != 3 || !strings.Contains(got[0].Title, "【表六第1、2、3张】") || len(got[0].Evidence) != 3 {
		t.Fatalf("只应聚合相同字段、类型及实质内容的表六问题：%+v", got)
	}
}

// TestConclusionCardsLimitCombinedCitations 用途 验证正式引用和人工查阅入口共用四个位置。
// 参数 t 为一个含双侧原件和冗余查阅入口的缺陷测试上下文。
// 返回值 无。
func TestConclusionCardsLimitCombinedCitations(t *testing.T) {
	filing := Document{AttachmentID: "form", FileName: "表.docx", Kind: form}
	reportDoc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report}
	issue := Issue{ID: "many", RuleID: "carried_data", Kind: "cross_defect", Status: "confirmed",
		Message: "备案表与定级报告对数据口径表述不一致", Evidence: []Evidence{reportDoc.evidenceAt("第 40 段", "报告口径")}}
	for i := 11; i < 17; i++ {
		issue.Evidence = append(issue.Evidence, filing.evidenceAt(fmt.Sprintf("第 %d 段", i), "备案口径"))
	}
	issue.ReviewLocations = []IssueReviewLocation{
		{Label: "另一处查阅范围", Evidence: reportDoc.evidenceAt("第 50 段", "")},
		{Label: "查阅原件", Evidence: filing.evidenceAt("", "")},
	}
	got := BuildAuditConclusions(&Coverage{}, []Issue{issue}, filing, reportDoc)
	if len(got) != 1 || len(got[0].Evidence) != 7 || len(got[0].ReviewLocations) != 2 {
		t.Fatalf("结论应为筛选和导出保留所有原件入口：%+v", got)
	}
	citationPreview := conclusionCardTestPreview(t, got[0])
	if len(citationPreview.Evidence)+len(citationPreview.ReviewLocations) != 4 ||
		!slices.ContainsFunc(citationPreview.Evidence, func(ref Evidence) bool { return ref.AnchorRole == "source" }) ||
		!slices.ContainsFunc(citationPreview.Evidence, func(ref Evidence) bool { return ref.AnchorRole == "target" }) ||
		len(issue.Evidence) != 7 || len(issue.ReviewLocations) != 2 {
		t.Fatalf("最终卡预览应保留双侧入口并限制总数量，原问题引用应完整：%+v", got)
	}
}

// TestConclusionCardsRetainSourcesOutsidePreview 用途 验证过滤和导出可读取超出卡片预览的原件。
// 参数 t 为由六份原件共同支持的终审卡片及逐件查阅入口测试。
// 返回值 无。
func TestConclusionCardsRetainSourcesOutsidePreview(t *testing.T) {
	issue := Issue{ID: "many-materials", RuleID: "carried_data", Kind: "defect", Status: "confirmed",
		Message: "多份原件记录同一批数据处理范围"}
	var docs []Document
	for i := 1; i <= 6; i++ {
		doc := Document{AttachmentID: fmt.Sprintf("doc-%d", i), FileName: fmt.Sprintf("材料%d.docx", i)}
		docs = append(docs, doc)
		if i <= 3 {
			issue.Evidence = append(issue.Evidence, doc.evidenceAt("第 11 段", "处理范围"))
		} else {
			issue.ReviewLocations = append(issue.ReviewLocations, IssueReviewLocation{
				Evidence: doc.evidenceAt("第 20 段", ""), Label: "独立查阅范围"})
		}
	}
	got := BuildAuditConclusions(&Coverage{}, []Issue{issue}, docs...)
	if len(got) != 1 || len(got[0].Evidence) != 3 || len(got[0].ReviewLocations) != 3 ||
		got[0].ReviewLocations[2].AttachmentID != "doc-6" {
		t.Fatalf("第五和第六份材料须保留完整查阅入口：%+v", got)
	}
	citationPreview := conclusionCardTestPreview(t, got[0])
	if len(citationPreview.Evidence) != 3 || len(citationPreview.ReviewLocations) != 1 {
		t.Fatalf("正式证据和人工查阅须共用四个预览位置：%+v", citationPreview)
	}

	issue.ReviewLocations = issue.ReviewLocations[:1]
	got = BuildAuditConclusions(&Coverage{}, []Issue{issue}, docs...)
	encoded, err := json.Marshal(got)
	if err != nil || strings.Contains(string(encoded), `"citationPreview"`) {
		t.Fatalf("原始入口已在显示范围内时应省略预览：%s，%v", encoded, err)
	}
}

type conclusionTestCitationPreview struct {
	Evidence        []Evidence            `json:"evidence"`
	ReviewLocations []IssueReviewLocation `json:"reviewLocations"`
}

// conclusionCardTestPreview 用途 从正式结论 JSON 读取前端实际消费的预览。
// 参数 t 为测试上下文，item 为即将发布的终审卡片。
// 返回值 独立的预览区域，缺失或无法解码时结束测试。
func conclusionCardTestPreview(t *testing.T, item AuditConclusion) conclusionTestCitationPreview {
	t.Helper()
	encoded, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	var card struct {
		CitationPreview *conclusionTestCitationPreview `json:"citationPreview"`
	}
	if err := json.Unmarshal(encoded, &card); err != nil || card.CitationPreview == nil {
		t.Fatalf("应独立发布卡片引用预览：%s，%v", encoded, err)
	}
	return *card.CitationPreview
}
