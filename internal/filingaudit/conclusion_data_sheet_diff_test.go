package filingaudit

import "testing"

// TestConclusionDiffComparesPhysicalSheetsAcrossGrouping 用途 验证旧批次逐张与新批次合卡能逐一对账。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestConclusionDiffComparesPhysicalSheetsAcrossGrouping(t *testing.T) {
	first, second, third := conclusionDiffSheetFixture(1), conclusionDiffSheetFixture(2), conclusionDiffSheetFixture(3)
	old := []AuditConclusion{first, second}
	current := []AuditConclusion{conclusionDiffGroupFixture(first, second)}
	got, fixed, diff := CompareAuditConclusions(current, old)
	if len(got) != 1 || got[0].Change != "existing" || len(fixed) != 0 ||
		diff.Existing != 2 || diff.CurrentTotal != 2 || diff.RecallMatched != 2 {
		t.Fatalf("合卡不应误报任意附表已修复：%+v / %+v / %+v", got, fixed, diff)
	}

	got, fixed, diff = CompareAuditConclusions([]AuditConclusion{conclusionDiffGroupFixture(first, third)},
		[]AuditConclusion{conclusionDiffGroupFixture(first, second)})
	if len(got) != 1 || got[0].Change != "changed" || len(fixed) != 1 || fixed[0].ID != second.ID ||
		diff.New != 1 || diff.Existing != 1 || diff.Fixed != 1 || diff.RecallMatched != 1 {
		t.Fatalf("同字段在不同附表上须各自对账：%+v / %+v / %+v", got, fixed, diff)
	}
}

// TestConclusionDiffKeepsSameNumberInSeparateForms 用途 验证同张次及同文本不能跨原件匹配。
// 参数 t 为两个独立备案表的相同字段问题。
// 返回值 无。
func TestConclusionDiffKeepsSameNumberInSeparateForms(t *testing.T) {
	old, current := conclusionDiffSheetFixture(1), conclusionDiffSheetFixture(1)
	current.ScopeKey = "另一附件的检查范围"
	current.Evidence[0].AttachmentID, current.Evidence[0].FileName = "another", "另一备案表.docx"
	got, fixed, diff := CompareAuditConclusions([]AuditConclusion{current}, []AuditConclusion{old})
	if len(got) != 1 || got[0].Change != "new" || len(fixed) != 1 || diff.Matched != 0 {
		t.Fatalf("不得仅凭张次与文案跨文件归因：%+v / %+v / %+v", got, fixed, diff)
	}
}

// conclusionDiffSheetFixture 用途 构造历史口径一张附表一个问题的测试卡片。
// 参数 sheet 为附表实际序号。
// 返回值 带真实附件归属、段落和历史张次标签的独立缺陷。
func conclusionDiffSheetFixture(sheet int) AuditConclusion {
	doc := Document{AttachmentID: "form", FileName: "备案表.docx", Kind: form}
	location, title := "", ""
	switch sheet {
	case 1:
		location, title = "第 201 段", "[表六第1张]"
	case 2:
		location, title = "第 221 段", "[表六第2张]"
	case 3:
		location, title = "第 241 段", "[表六第3张]"
	}
	return AuditConclusion{
		ID: location, ScopeKey: location, Title: "月增长量", Domain: "data", Conclusion: "defect",
		CheckKey: "filing_form_branch_monthly_growth", Reason: title + " 月增长量未填写",
		Evidence: []Evidence{doc.evidenceAt(location, "月增长量：　")},
	}
}

// conclusionDiffGroupFixture 用途 构造前台合卡并保留各张物理附表定位的测试快照。
// 参数 items 为同质缺陷的原始逐表卡片。
// 返回值 统一终审卡片及可独立对账的附表成员。
func conclusionDiffGroupFixture(items ...AuditConclusion) AuditConclusion {
	group := items[0]
	group.Title = "【表六多张】月增长量"
	group.Reason = "月增长量未填写"
	for _, item := range items {
		group.DataSheets = append(group.DataSheets, AuditConclusionDataSheet{
			Number: conclusionDiffSheetNumber(item), ID: item.ID, ScopeKey: item.ScopeKey, Evidence: item.Evidence,
		})
	}
	return group
}
