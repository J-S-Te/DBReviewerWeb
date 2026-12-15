package filingaudit

import (
	"strings"
	"testing"
)

// TestRelationQuoteSourceBoundary 用途 验证展示短句不裁掉已定位的长原句。
// 参数 t 为引文来源、长度、隐私和连续性校验上下文。
// 返回值 无。
func TestRelationQuoteSourceBoundary(t *testing.T) {
	text := strings.Repeat("流转清单、", 19) + "均为一般数据"
	window := relationWindow{Sources: []relationSource{{SourceID: "s", Section: "R04", Text: text + "。"}}}
	pair := reviewRelation{Key: "business_data", Left: "R03", Right: "R04"}
	got, why := window.quote(pair, "R04", aiCitation{"s", text})
	if why != "" || got.ref.Quote != text || len([]rune(got.ref.HighlightSnippet)) > 26 {
		t.Fatalf("101 字连续原文应保留并生成短高亮，原因 %s", why)
	}
	for _, bad := range []aiCitation{{"s", text + "虚构"}, {"other", text}, {"s", "数据"}, {"s", text + "【身份证号已脱敏】"}} {
		if _, why := window.quote(pair, "R04", bad); why == "" {
			t.Error("错误或无依据的引文不应采纳")
		}
	}
}

// TestScopeReviewKinds 用途 验证名录待查、材料待核不会冒充执行失败，原始缺口仍保留。
// 参数 t 为合成审核回执与同一字段不同对象的测试上下文。
// 返回值 无。
func TestScopeReviewKinds(t *testing.T) {
	ref := Evidence{AttachmentID: "f", Location: "第 2 段", Quote: "档案记录管理"}
	for _, tc := range []struct {
		key, scope, reason string
		partial            bool
	}{
		{"filing_internal_data_flow", "x", "核实流转单位归属", false},
		{"filing_directory_credit", "x", "未绑定有效档案", false},
		{"filing_internal_data_flow", "x", unlocatedDefectGapReason, true},
		{"filing_internal_data_flow", "y", "未找到该对象的回执", true},
	} {
		c := Coverage{Status: "partial", Gaps: []CoverageGap{{Kind: GapKindFieldUnverified, SubcheckKey: tc.key, SubcheckRuleID: "rule", SubcheckScopeKey: tc.scope, Reason: tc.reason}},
			Subchecks: []AuditSubcheck{{Key: tc.key, RuleID: "rule", ScopeKey: "x", Status: "insufficient_evidence", Evidence: []Evidence{ref}}}}
		r := ComprehensiveReview{Status: "complete"}
		r.Finalize(nil, &c, 0)
		if (r.Status == "partial") != tc.partial || len(c.Gaps) != 1 || c.Status != "partial" || r.Unresolved != 1 {
			t.Errorf("%s 状态 %s 限制 %v", tc.reason, r.Status, r.Limitations)
		}
	}
}

// TestStorageReviewConsolidation 用途 验证仅相同来源的主存储缺证共用一张卡。
// 参数 t 为同对象、跨对象及其他字段独立缺口的测试上下文。
// 返回值 无。
func TestStorageReviewConsolidation(t *testing.T) {
	site := Evidence{AttachmentID: "f", Location: "第 5 段", Quote: "√云平台 北区政务云"}
	activity := Evidence{AttachmentID: "r", Location: "第 7 段", Quote: "数据处理活动包含传输、存储、使用。"}
	deploy := Evidence{AttachmentID: "r", Location: "第 3 段", Quote: "系统部署在北区政务云"}
	master := AuditConclusion{ID: "comprehensive:one", ScopeKey: "a", CheckKey: filingReportDataPair, Conclusion: "pending",
		Reason: detailedGradeMatch + "，报告 R04未能唯一确认该类数据的主存储位置。", Evidence: []Evidence{site, activity}}
	pair := AuditConclusion{CheckKey: filingReportDataPair, Conclusion: "pending", Reason: carriedStorageMissing + carriedStorageGuidance + "。", Evidence: []Evidence{site, activity}}
	single := AuditConclusion{CheckKey: "report_data_storage_location", Conclusion: "pending", Reason: processingLocationGap, Evidence: []Evidence{activity}}
	cross := AuditConclusion{CheckKey: "deployment_storage", ScopeKey: "a", Conclusion: "pending", Evidence: []Evidence{deploy, activity}}
	got := consolidateStorageReviews([]AuditConclusion{pair, single, master, cross})
	if len(got) != 1 || got[0].ID != master.ID || len(got[0].Evidence) != 3 || !strings.Contains(got[0].Reason, "R02") {
		t.Fatalf("同一存储问题应保留表六、R04 与 R02 的三处依据，得到 %+v", got)
	}
	cross.ScopeKey = "b"
	pair.Reason += "另缺流转信息。"
	single.Conclusion = "defect"
	if len(consolidateStorageReviews([]AuditConclusion{master, cross, pair, single})) != 4 {
		t.Error("不同对象、不同缺口和明确缺陷不得吸收")
	}
	single.Conclusion = "pending"
	if len(consolidateStorageReviews([]AuditConclusion{master, master, single})) != 3 {
		t.Error("不能跨多个可能的表六归并")
	}
}

// TestReviewGapNeedsSource 用途 防止仅有一段无出处说明就把执行失败转成人工处理。
// 参数 t 为缺少坐标、材料身份及证据归属不符的回归上下文。
// 返回值 无。
func TestReviewGapNeedsSource(t *testing.T) {
	gap := CoverageGap{Kind: GapKindFieldUnverified, AttachmentID: "r", SubcheckScopeKey: "one", SubcheckRuleID: "rule", SubcheckKey: "key"}
	for _, ref := range []Evidence{
		{Quote: "正文", AttachmentID: "r"},
		{Quote: "正文", Location: "第 2 段"},
		{Quote: "正文", Location: "第 2 段", AttachmentID: "other"},
	} {
		check := AuditSubcheck{RuleID: "rule", Key: "key", ScopeKey: "one", Status: "insufficient_evidence", Evidence: []Evidence{ref}}
		if gap.reviewKind([]AuditSubcheck{check}) != "technical" {
			t.Errorf("不可定位的依据被标成已核对 %+v", ref)
		}
	}
}
