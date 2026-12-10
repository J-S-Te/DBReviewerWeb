package filingaudit

import "testing"

// TestSingleObjectFallbackBindsUniqueReport 用途 验证唯一备案表和唯一报告在单位一致且核心名相似时自动绑定。
func TestSingleObjectFallbackBindsUniqueReport(t *testing.T) {
	form := Document{Kind: form, AttachmentID: "form", FileName: "柯城区档案馆备案表.docx", Lines: []Line{
		{Location: "封面", Text: "备案单位：柯城区档案馆"},
		{Location: "表二 01", Text: "定级对象名称：柯城区档案馆业务系统"},
		{Location: "表二 02", Text: "定级对象编号：260001"},
	}}
	report := Document{Kind: report, AttachmentID: "report", FileName: "柯城区档案馆定级报告.docx", Lines: []Line{
		{Location: "R01", Text: "责任单位：柯城区档案馆"},
		{Location: "R02", Text: "定级对象名称：《柯城区档案馆信息系统》"},
		{Location: "R02 编号", Text: "定级对象编号：260001"},
	}}
	matched := semanticPairedReport(form, []Document{form}, []Document{report})
	if matched.AttachmentID != report.AttachmentID {
		t.Fatalf("单对象批次应自动绑定唯一报告，实际 %+v", matched)
	}

	// 地名写错但核心系统名高度重合，且整个报告名称被括号包住的排版差异，仍应绑定。
	form.Lines[1].Text = "定级对象名称：衢州市柯城区馆室一体化系统"
	report.Lines[1].Text = "定级对象名称：（台州市柯城区馆室一体化系统）"
	matched = semanticPairedReport(form, []Document{form}, []Document{report})
	if matched.AttachmentID != report.AttachmentID {
		t.Fatalf("跨地名但核心名称高度重合的单对象应绑定，实际 %+v", matched)
	}
}
