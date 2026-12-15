package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// flowFixture 用途 生成一个可独立复核的接收方、交换选项及匹配报告。
// 参数 t 为测试环境，r3、r4 是两章实际原文，out、choice 是表六流出方和交互选择。
// 返回值 原件解析后的备案表及该对象定级报告。
func flowFixture(t *testing.T, r3, r4, out, choice string) []Document {
	t.Helper()
	tables := batchCrossFixtureTables()[:5]
	tables[4].rows = [][]string{
		{"01 数据名称", "预约信息"},
		{"10 单位间数据流转情况", "数据来源单位1 无"},
		{"", "数据流出单位1 " + out},
		{"11 与其他数据处理者的交互情况", choice},
	}
	return []Document{inventoryWordFixture(t, "", tables),
		batchCrossFixtureReport("report-a", "合成甲系统", "260001", "", r3, r4, "")}
}

// TestDataFlowRecipientPublication 用途 验证文字质量建议有无均保留双方流向及同表唯一核对卡。
// 参数 t 为原件计划和发布链的测试环境。
// 返回值 无。
func TestDataFlowRecipientPublication(t *testing.T) {
	docs := flowFixture(t, "系统的业务数据将会提供给合成接收中心的预约服务平台。",
		"所有数据除本系统使用外，与合成接收中心的预约服务平台存在数据流转情况。", "合成接收中心", "☑4无交互")
	plan := PlanAuditSubchecks(docs, Unit{})
	check := batchCrossFixtureCheck(t, plan, crossDataFlowKey, "合成甲系统")
	if check.Status != "insufficient_evidence" || len(check.Evidence) != 4 || !strings.Contains(check.Message, "合成接收中心") {
		t.Fatalf("应引表六两格及报告两段，保留主体身份疑问，实际 %+v", check)
	}
	var refs []Evidence
	for _, ref := range check.Evidence {
		if ref.materialKey() == docs[0].materialKey() {
			refs = append(refs, ref)
		}
	}
	if len(refs) != 2 {
		t.Fatalf("表内证据数 %d", len(refs))
	}
	q := &QualityReview{Status: "complete", Findings: []QualityFinding{{Category: "text", Type: "fact_conflict", Severity: "advisory", Message: "流出单位与勾选无交互冲突", Evidence: refs}}}
	for _, quality := range []*QualityReview{nil, q} {
		cards := BuildAuditConclusions(&Coverage{Subchecks: plan, Quality: quality}, nil, docs...)
		cards = slices.DeleteFunc(cards, func(c AuditConclusion) bool {
			return c.CheckKey != crossDataFlowKey && c.CheckKey != filingInternalFlowField && !c.Quality
		})
		if len(cards) != 1 || len(cards[0].Evidence) < 4 || cards[0].Conclusion != "pending" || !strings.Contains(cards[0].Reason, "合成接收中心") {
			t.Fatalf("同表唯一处置且保留双边依据，实际 %+v", cards)
		}
	}
}

// TestDataFlowDefectRequiresSamePartyAndData 用途 限制可发布的缺陷必须有对应数据和独立接收主体的原文。
// 参数 t 为确认关系、否定、计划、异名及内部主体的组合测试环境。
// 返回值 无。
func TestDataFlowDefectRequiresSamePartyAndData(t *testing.T) {
	const confirmed = "本系统将预约信息对外提供给其他数据处理者合成接收中心。"
	for _, tc := range []struct {
		text, party, choice string
		confirmed           bool
	}{
		{confirmed, "合成接收中心", "☑4无交互", true},
		{"本系统向独立数据处理者合成接收中心提供预约信息。", "合成接收中心", "☑4无交互", true},
		{confirmed, "合成接收", "☑4无交互", false},
		{"上游平台采集预约信息，向独立数据处理者合成接收中心提供预约信息。", "合成接收中心", "☑4无交互", false},
		{"上游平台采集预约信息，本系统向独立数据处理者合成接收中心提供预约信息。", "合成接收中心", "☑4无交互", true},
		{confirmed, "合成接收中心", "□4无交互", false},
		{confirmed, "合成接收中心", "☑1对外提供给合成接收中心 ☑4无交互", false},
		{confirmed, "合成接收中心（本单位内部）", "☑4无交互", false},
		{"本系统将汇总预约信息对外提供给其他数据处理者合成接收中心。", "合成接收中心", "☑4无交互", false},
		{"本系统计划将预约信息对外提供给其他数据处理者合成接收中心。", "合成接收中心", "☑4无交互", false},
		{"本系统未向其他数据处理者合成接收中心提供预约信息。", "合成接收中心", "☑4无交互", false},
		{"示例：" + confirmed, "合成接收中心", "☑4无交互", false},
	} {
		docs := flowFixture(t, tc.text, "", tc.party, tc.choice)
		plan := PlanAuditSubchecks(docs, Unit{})
		check := batchCrossFixtureCheck(t, plan, crossDataFlowKey, "合成甲系统")
		if (check.Status == "issue_found") != tc.confirmed {
			t.Errorf("%+v 状态 %s", tc, check.Status)
			continue
		}
		if !tc.confirmed {
			continue
		}
		_, issues := InitialPreparedAuditReview(docs, plan)
		if !slices.ContainsFunc(issues, func(x Issue) bool {
			return x.Field == crossDataFlowKey && x.Status == "confirmed" && len(x.Evidence) >= 4
		}) {
			t.Errorf("证据完整但未通过终审双边校验 %+v", tc)
		}
	}
}

// TestDataFlowDistinctSheets 用途 确认另一张表六同名接收方不能借用他表的数据项或无交互选项。
// 参数 t 为同一对象两张不同类别表六的测试环境。
// 返回值 无。
func TestDataFlowDistinctSheets(t *testing.T) {
	tables := batchCrossFixtureTables()[:4]
	for _, category := range []string{"审批信息", "预约信息"} {
		tables = append(tables, originalBranchTable{"表六 数据摸底调查表", [][]string{
			{"01 数据名称", category}, {"10 单位间数据流转情况", "数据来源单位1 无"},
			{"", "数据流出单位1 合成接收中心"}, {"11 与其他数据处理者的交互情况", "☑4无交互"},
		}})
	}
	docs := []Document{inventoryWordFixture(t, "", tables), batchCrossFixtureReport("report-a", "合成甲系统", "260001",
		"", "本系统将预约信息对外提供给其他数据处理者合成接收中心。", "", "")}
	var statuses []string
	for _, item := range PlanAuditSubchecks(docs, Unit{}) {
		if item.Key == crossDataFlowKey {
			statuses = append(statuses, item.Status)
		}
	}
	if !slices.Equal(statuses, []string{"issue_found"}) {
		t.Fatalf("不能借用同名接收方的对外提供事实：%v", statuses)
	}
}

// TestDataFlowPersonalReviewAdvice 用途 验证相同数据项的质量意见归并后不丢失条件性填报提示。
// 参数 t 为合成报告信息清单与表六已填数据量的测试环境。
// 返回值 无。
func TestDataFlowPersonalReviewAdvice(t *testing.T) {
	const title = "注册信息（客户手机号）"
	f := branchWordFixture(t, "表六（1/1）数据摸底调查表", [][]string{
		{"01 数据名称", title}, {"06 个人信息涉及情况", "√4不涉及"}, {"07 数据总量", "√1 9GB □2___万条"},
	})
	f.Lines = append(f.Lines, Line{Location: "第 15 段", Text: "定级对象名称：注册系统"})
	r := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx", Lines: wordLines([]string{
		"定级对象名称：注册系统", "（四）承载数据", "本系统承载的数据包括" + title + "，不涉及个人信息。",
	})}
	checks := planFilingPersonalConditions(f, filingSubcheckTables(f, 6)[0])
	refs := []Evidence{r.evidenceAt("第 3 段", title), r.evidenceAt("第 3 段", "不涉及个人信息")}
	quality := &QualityReview{Status: "complete", Findings: []QualityFinding{{
		Category: "text", Type: "fact_conflict", Severity: "advisory", Message: "客户手机号与不涉及个人信息矛盾", Evidence: refs,
	}}}
	cards := BuildAuditConclusions(&Coverage{Subchecks: checks, Quality: quality}, nil, f, r)
	if len(cards) != 1 || len(cards[0].Evidence) < 4 || strings.Count(cards[0].Reason, "万条") != 1 {
		t.Fatalf("合并时应保留一次条件提示，实际 %d 张，%s", len(cards), checks[0].Message)
	}
}

// TestDataFlowPublishedDefect 用途 验证从实填字段、本地贯通核对、覆盖回执直至最终卡片不丢失缺陷级别。
// 参数 t 为带独立数据处理者声明及交互否定的合成审批场景。
// 返回值 无。
func TestDataFlowPublishedDefect(t *testing.T) {
	docs := flowFixture(t, "本系统向独立数据处理者合成接收中心提供预约信息。", "", "合成接收中心", "☑4无交互")
	plan := PlanAuditSubchecks(docs, Unit{})
	_, issues := InitialPreparedAuditReview(docs, plan)
	coverage := &Coverage{Subchecks: plan}
	recordRequiredFieldGaps(coverage)
	cards := BuildAuditConclusions(coverage, issues, docs...)
	var count int
	for _, card := range cards {
		if card.CheckKey != crossDataFlowKey && card.CheckKey != filingInternalFlowField {
			continue
		}
		count++
		if card.Conclusion != "defect" || len(card.Evidence) < 4 || !strings.Contains(card.Reason, "预约信息") {
			t.Errorf("流转发布 %s %s %s 证据%d", card.CheckKey, card.Conclusion, card.Reason, len(card.Evidence))
		}
	}
	if count != 1 {
		t.Errorf("流转结论张数 %d", count)
	}
}

// TestDataFlowIndependentSources 用途 明确流出方的核验不得删除另一处来源单位归属待核。
// 参数 t 为填有独立来源和明确流出方的合成表六。
// 返回值 无。
func TestDataFlowIndependentSources(t *testing.T) {
	tables := batchCrossFixtureTables()[:5]
	tables[4].rows = [][]string{
		{"01 数据名称", "预约信息"},
		{"10 单位间数据流转情况", "数据来源单位1 合成历史中心"},
		{"", "数据流出单位1 合成接收中心"},
		{"11 与其他数据处理者的交互情况", "☑4无交互"},
	}
	docs := []Document{inventoryWordFixture(t, "", tables), batchCrossFixtureReport("report-a", "合成甲系统", "260001",
		"", "本系统将预约信息对外提供给其他数据处理者合成接收中心。", "", "")}
	plan := PlanAuditSubchecks(docs, Unit{})
	cards := BuildAuditConclusions(&Coverage{Subchecks: plan}, nil, docs...)
	if !slices.ContainsFunc(cards, func(item AuditConclusion) bool {
		return item.CheckKey == filingInternalFlowField && item.Conclusion == "pending"
	}) {
		t.Error("丢失独立来源核对")
	}
}
