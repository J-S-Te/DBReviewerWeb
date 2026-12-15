package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestCrossPublicationReasons 用途 确认缺一侧引文、对象未核实和确定冲突各自留下准确提示及原文。
// 参数 t 为生产解析和结论发布的测试上下文。
// 返回值 无。
func TestCrossPublicationReasons(t *testing.T) {
	for _, tc := range []struct {
		label, name, missing, want string
		count                      int
	}{
		{"可疑配对", "甲市综合办事管理系统", "", "对象", 2},
		{"缺表", "乙市综合办事管理系统", form, "备案表", 1},
		{"缺报告", "乙市综合办事管理系统", report, "定级报告", 1},
		{"已配对", "乙市综合办事管理系统", "", "", 2},
	} {
		t.Run(tc.label, func(t *testing.T) {
			filing := carriedGradeFormFixture(t, tc.name, "事项数据", "☑1 一般数据 □2 重要及以上数据", "第二级")
			doc := carriedGradeReportFixture("事项数据属于重要数据。", "第三级")
			doc.Lines[0].Text = "定级对象名称：乙市综合办事管理系统"
			docs := []Document{filing, doc}
			checks := []Result{{RuleID: carriedDataRuleID, Status: "pass"}}
			coverage := &Coverage{}
			ReconcileTerminalAuditSummary(checks, coverage, docs)
			if len(checks[0].findings) != 1 {
				t.Fatal("未取得分级候选")
			}
			for i, side := range []string{form, report} {
				if tc.missing == side {
					checks[0].findings[0].Evidence[i].Quote = "无效摘录"
				}
			}
			EnforcePreparedCrossAnchors(checks, coverage, docs)
			found := checks[0].findings[0]
			if len(found.Evidence) != tc.count || !strings.Contains(found.Text, tc.want) ||
				(found.Kind == "pending") != (tc.want != "") || strings.Contains(found.Text, "锚点") {
				t.Fatalf("证据数 %d，状态 %s，提示 %s", len(found.Evidence), found.Kind, found.Text)
			}
			if tc.missing != "" {
				return
			}
			issues := PublishTerminalAuditIssues(checks, coverage, docs)
			detail := &ComprehensiveReview{Items: comprehensiveData(filing, doc)}
			detail.Publish(docs, coverage, issues, checks, 2)
			var count int
			for _, card := range coverage.Conclusions {
				if card.CheckKey != filingReportDataPair {
					continue
				}
				count++
				if len(card.Evidence) < 2 || (card.Conclusion == "pending") != (tc.want != "") ||
					!strings.Contains(card.Reason, "重要数据") || !strings.Contains(card.Reason, "一般数据") {
					t.Errorf("分级差异发布错误 %s %s %d", card.Conclusion, card.Reason, len(card.Evidence))
				}
			}
			if count != 1 {
				t.Fatalf("同一分级事实发布了 %d 次", count)
			}
		})
	}
}

// TestDataParentAndSelectedSites 用途 只在名单明确时对齐带括号的分类，保留无具体名称的选中地点。
// 参数 t 为多行表格的审核测试上下文。
// 返回值 无。
func TestDataParentAndSelectedSites(t *testing.T) {
	filing := comprehensiveDataForm(t, [3]string{"业务记录", "一般数据", "☑4政务云____\n☑1本单位机房____"})
	doc := carriedGradeReportFixture("业务记录包括收件记录、送达记录。业务记录（收件记录、送达记录）为一般数据。所有数据存储在云平台和本地机房。", "第二级")
	rows := comprehensiveData(filing, doc)
	if len(rows) != 1 || rows[0].Status != "pending" || !strings.Contains(rows[0].Message, "政务云") ||
		!strings.Contains(rows[0].Message, "本单位机房") || !strings.Contains(rows[0].Message, "名称") {
		t.Fatalf("结果未对齐主类别和两处勾选，收到 %d 条，首条 %s", len(rows), rows[0].Message)
	}
	for _, label := range []string{"政务云", "本单位机房"} {
		if !slices.ContainsFunc(rows[0].Evidence, func(e Evidence) bool { return strings.Contains(e.Quote, label) && e.WordAnchor.Row > 0 }) {
			t.Errorf("缺少%s原段", label)
		}
	}
	doc = carriedGradeReportFixture("业务记录包括收件记录、送达记录、申请记录。业务记录（收件记录、送达记录）为重要数据。", "第二级")
	if len(carriedGradeCrossFindings(filing, doc)) > 0 {
		t.Fatal("把部分明细等级推给了父类")
	}
}

// TestCrossGapDoesNotBorrowFirstKey 用途 确认被合并的本地缺陷不伪造模型回执，真实缺口仅归属该字段。
// 参数 t 为多检查点发布的测试上下文。
// 返回值 无。
func TestCrossGapDoesNotBorrowFirstKey(t *testing.T) {
	check := Result{RuleID: carriedDataRuleID, Status: "fail", CheckKeys: []string{filingReportDataPair, "report_data_exchange"},
		findings: []reviewFinding{{Source: "local_rules", Kind: "defect", Field: "filing_form_branch_monthly_growth", Text: "月增长量未填"}}}
	coverage := &Coverage{}
	AttachUnlocatedDefectGaps([]Result{check}, coverage)
	if len(coverage.Gaps) != 0 {
		t.Error("本地问题被归到首个模型检查点")
	}
	check.findings = append(check.findings, reviewFinding{Source: "deepseek", Kind: "defect", CheckKey: "report_data_exchange", Text: "交换关系不一致"})
	coverage = &Coverage{}
	AttachUnlocatedDefectGaps([]Result{check}, coverage)
	if len(coverage.Gaps) != 1 || coverage.Gaps[0].SubcheckKey != "report_data_exchange" {
		t.Errorf("模型缺口归属不正确 %+v", coverage.Gaps)
	}
}

// TestCrossPublicationAmbiguousReport 用途 防止只凭相同名称把一张表的差异归给两份同名报告中的任意一份。
// 参数 t 为跨材料证据定位测试上下文。
// 返回值 无。
func TestCrossPublicationAmbiguousReport(t *testing.T) {
	filing := carriedGradeFormFixture(t, "档案系统", "事项数据", "☑1 一般数据 □2 重要及以上数据", "第二级")
	doc := carriedGradeReportFixture("事项数据属于重要数据。", "第三级")
	other := doc
	other.AttachmentID = "another-report"
	refs := carriedGradeCrossFindings(filing, doc)[0].Evidence
	if _, reason := locatedSemanticPair(refs, []Document{filing, doc, other}); reason == "" {
		t.Fatal("同名报告不应按顺序确认")
	}
}

// TestFindingQuoteAgainstOriginal 用途 区分尚未定位的真实字段与模型虚构的同段引文。
// 参数 t 为模型字段定位测试上下文。
// 返回值 无。
func TestFindingQuoteAgainstOriginal(t *testing.T) {
	doc := carriedGradeReportFixture("受理记录属于一般数据。", "第二级")
	for _, tc := range []struct {
		quote   string
		missing int
	}{{"受理记录属于一般数据", 0}, {"受理记录属于重要数据", 1}} {
		ref := doc.evidenceAt(doc.Lines[2].Location, tc.quote)
		check := Result{RuleID: carriedDataRuleID, Status: "fail", findings: []reviewFinding{
			{Kind: "defect", Source: "deepseek", CheckKey: "report_data_exchange", Evidence: []Evidence{ref}}}}
		coverage := &Coverage{}
		AttachUnlocatedDefectGaps([]Result{check}, coverage, doc)
		if len(coverage.Gaps) != tc.missing {
			t.Errorf("引文 %s 生成 %d 项定位缺口", tc.quote, len(coverage.Gaps))
		}
	}
}

// TestSubsetGradeReference 用途 核实报告只将子类列入父项时可回查两侧，但不把父项分级套给子项。
// 参数 t 为逐表分级测试上下文。
// 返回值 无。
func TestSubsetGradeReference(t *testing.T) {
	filing := comprehensiveDataForm(t, [3]string{"联系信息", "一般数据", "甲机房"})
	for _, tc := range []struct {
		prose  string
		subset bool
	}{
		{"申请数据（含相关联系信息）为重要数据。", true},
		{"申请数据（不含联系信息）为重要数据。", false},
		{"申请数据（含联系信息）为重要数据。联系信息为一般数据。", false},
		{"申请数据（含联系信息）为重要数据。办件数据（含联系信息）为一般数据。", false},
	} {
		doc := carriedGradeReportFixture(tc.prose, "第二级")
		row := comprehensiveData(filing, doc)[0]
		if strings.Contains(row.Message, "未单独") != tc.subset || tc.subset && (row.Status != "pending" || len(row.Evidence) < 2 || !strings.Contains(row.Message, "申请数据")) {
			t.Errorf("%s 未按独立子类处理 %s", tc.prose, row.Message)
		}
	}
}
