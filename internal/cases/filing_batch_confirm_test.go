package cases

import (
	"bytes"
	"errors"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestSelectedRoutineItemsRejectsMixedScope 用途 验证缺失分类、阻断、冲突和旧版结论不能混入常规确认。
// 参数 t 为不依赖数据库的单元测试上下文。
// 返回值 无。
func TestSelectedRoutineItemsRejectsMixedScope(t *testing.T) {
	routine := filingcontract.AuditConclusion{ID: "ok", Conclusion: "pending", ReviewCategory: "routine_manual", ReviewKind: "material"}
	for _, bad := range []filingcontract.AuditConclusion{
		{Conclusion: "defect", ReviewCategory: "routine_manual", ReviewKind: "material"},
		{Conclusion: "pending", ReviewCategory: "routine_manual", ReviewKind: "technical"},
		{Conclusion: "pending", ReviewCategory: "routine_manual", ReviewKind: "external", Blocker: "object"},
		{Conclusion: "pending", ReviewKind: "material", Title: "盖章", CheckKey: "report_seal"},
		{Conclusion: "pending", ReviewCategory: "routine_manual", ReviewKind: "external", Conflict: "尚有争议"},
		{Conclusion: "pending", ReviewCategory: "routine_manual", ReviewKind: "unknown"},
	} {
		bad.ID = "bad"
		got, err := selectedRoutineItems([]filingcontract.AuditConclusion{routine, bad}, []string{"ok", "bad"})
		if !errors.Is(err, ErrInvalid) || len(got) != 0 {
			t.Errorf("非法目标未拦截，类型 %q，阻断 %q，错误 %v", bad.ReviewKind, bad.Blocker, err)
		}
	}
}

// TestBenchmarkPackage 用途 验证仅提取校验过的主材料对，拒绝压缩包重复及越界成员。
// 参数 t 为包内合成材料测试上下文。
// 返回值 无。
func TestBenchmarkPackage(t *testing.T) {
	parts := []filingPackageFixtureMember{{"备案表.docx", "form"}, {"定级报告.docx", "report"}, {"附件.txt", "secret"}}
	parse := func(items []filingPackageFixtureMember) error {
		raw := buildFilingPackage(t, items...)
		pair, err := benchmarkPackage(bytes.NewReader(raw), int64(len(raw)))
		if err == nil && (string(pair[0].Data) != "form" || string(pair[1].Data) != "report") {
			t.Fatal("归档成员选择错误")
		}
		return err
	}
	if err := parse(parts); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{"../越界.txt", "备案表.docx"} {
		if parse(append(parts, filingPackageFixtureMember{entry, "payload"})) == nil {
			t.Fatal("应拒绝的归档", entry)
		}
	}
}

// TestCorrectedIssueDirection 用途 防止人工补录被误当成机器误报，或对无缺陷的待核生成禁报。
// 参数 t 为纠偏方向测试。
// 返回值 无。
func TestCorrectedIssueDirection(t *testing.T) {
	item := issueItem{Issue: filingcontract.Issue{Kind: "advisory", Source: "deepseek"}, Review: &issueDecision{Decision: "dismissed"}}
	if src := issueCorrection(item, false); src.category != falsePositive || src.severity != "attention" {
		t.Fatal(src)
	}
	item.Kind = "pending"
	if issueCorrection(item, false).category != "" {
		t.Fatal("待核不能直接当成误报回流")
	}
	item.Source = "human"
	item.Kind = "defect"
	if issueCorrection(item, false).category != "" {
		t.Fatal("人工问题不能标成机器误报")
	}
	item.Review.Decision = "confirmed"
	if issueCorrection(item, true).category != falseNegative {
		t.Fatal("漏报未进入样本")
	}
}

// TestReviewableConclusions 用途 验证直接提交技术卡编号也无法将故障确认为业务缺陷。
// 参数 t 为不连接数据库的回执测试上下文。
// 返回值 无，技术卡可选、旧批次可用性错误或解析失败被忽略时失败。
func TestReviewableConclusions(t *testing.T) {
	cards, err := reviewableConclusions([]byte(`{"conclusions":[
		{"id":"task","conclusion":"pending","reviewKind":"technical"},
		{"id":"manual","conclusion":"pending","reviewKind":"material"}]}`))
	if err != nil || len(cards) != 1 || cards[0].ID != "manual" {
		t.Fatalf("可人工确认范围错误 %v %v", cards, err)
	}
	if empty, err := reviewableConclusions([]byte(`{"conclusions":[]}`)); err != nil || empty == nil {
		t.Error("空结论批次应保留可用状态")
	}
	if _, err := reviewableConclusions([]byte("{")); err == nil {
		t.Error("无效回执不能发布")
	}
}
