package precheck

import (
	"testing"

	"grade-business/internal/filingcontract"
)

// TestCorrectionGroupingBoundary 用途 验证去重关联只能引用同一轮靠前的等价判定。
// 参数 t 为本地跨服务回执验收上下文。
// 返回值 无，错版、循环、证据不同、状态冲突或缺少原文时通过即失败。
func TestCorrectionGroupingBoundary(t *testing.T) {
	old := filingcontract.CorrectionQuote{AttachmentID: "a", FileName: "甲", Location: "第2段", Quote: "承办部门：甲"}
	next := filingcontract.CorrectionQuote{AttachmentID: "b", FileName: "乙", Location: "第4段", Quote: "承办部门：乙"}
	req := filingcontract.CorrectionRequest{Requirements: []filingcontract.CorrectionRequirement{{Target: "承办部门", Requirement: "改为乙"}},
		BeforeIDs: []string{"a"}, AfterIDs: []string{"b"}}
	first := filingcontract.CorrectionItem{Source: "requirement", Title: "承办部门", Status: "resolved", Reason: "已改为乙",
		Before: []filingcontract.CorrectionQuote{old}, After: []filingcontract.CorrectionQuote{next}}
	second := first
	second.Source, second.Title, second.GroupedWith = "issue", "部门需改为乙", 1
	valid := func(a, b filingcontract.CorrectionItem) bool {
		report := filingcontract.CorrectionReport{Mode: "local", Items: []filingcontract.CorrectionItem{a, b}}
		return validCorrectionReport(report, req, map[string]string{"a": "甲", "b": "乙"}, false)
	}
	if !valid(first, second) {
		t.Fatal("合法关联被拦截")
	}
	for _, edit := range []func(*filingcontract.CorrectionItem){
		func(i *filingcontract.CorrectionItem) { i.GroupedWith = -1 },
		func(i *filingcontract.CorrectionItem) { i.GroupedWith = 2 },
		func(i *filingcontract.CorrectionItem) { i.GroupedWith = 3 },
		func(i *filingcontract.CorrectionItem) { i.ReviewKind = "external" },
		func(i *filingcontract.CorrectionItem) { i.Status = "unresolved" },
		func(i *filingcontract.CorrectionItem) {
			q := next
			q.Location = "第8段"
			i.After = []filingcontract.CorrectionQuote{q}
		},
	} {
		other := second
		edit(&other)
		if valid(first, other) {
			t.Errorf("误接受 %+v", other)
		}
	}
	other := second
	other.PriorPending = true
	if valid(first, other) {
		t.Fatal("不应将上轮待核项混入正式退回要求")
	}
	withoutQuote := first
	withoutQuote.Before = []filingcontract.CorrectionQuote{old}
	withoutQuote.Before[0].Quote = ""
	other = second
	other.Before = withoutQuote.Before
	if valid(withoutQuote, other) {
		t.Fatal("缺失原文仍被合并")
	}
	first.GroupedWith = 1
	if valid(first, second) {
		t.Fatal("接受无效自关联")
	}
}
