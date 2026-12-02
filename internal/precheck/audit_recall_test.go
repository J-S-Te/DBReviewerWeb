package precheck

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"grade-business/internal/filingaudit"
)

type passingReview struct {
	assessmentStub
	checks []filingaudit.Result
}

// Assess 用途 模拟模型漏掉本地可证实的缺陷。
// 参数 ctx、docs、unit 分别为执行上下文、材料及单位名录。
// 返回值 各项均通过的模型结论。
func (review *passingReview) Assess(context.Context, []filingaudit.Document, filingaudit.Unit) ([]filingaudit.Result, error) {
	if review.checks != nil {
		return review.checks, nil
	}
	var result []filingaudit.Result
	for _, rule := range filingaudit.Rules() {
		result = append(result, filingaudit.Result{RuleID: rule.ID, Status: "pass"})
	}
	return result, nil
}

// TestLocalRulesOnlyFillUnverifiedModelChecks 用途 验证本地名录检查只补缺项，保留有据的模型结论。
// 参数 t 为测试上下文，材料、名录、模型结论均为合成数据。
// 返回值 无。
func TestLocalRulesOnlyFillUnverifiedModelChecks(t *testing.T) {
	const credit = "统一社会信用代码：91330000000000000A"
	const location = "第 1 段"
	proof := filingaudit.Evidence{AttachmentID: "form", Location: location, Quote: credit}
	for _, test := range []struct {
		name         string
		missingRule  string
		locationOnly bool
		pending      bool
		wantStatus   string
	}{
		{name: "全量有证据时跳过本地检查", wantStatus: "pass"},
		{name: "只补其他缺项时保留模型判断", missingRule: "classification_date", wantStatus: "pass"},
		{name: "名录规则缺项时执行本地检查", missingRule: "system_and_unit", wantStatus: "fail"},
		{name: "只有图像位置不构成结论", missingRule: "system_and_unit", locationOnly: true, wantStatus: "fail"},
		{name: "明确待核原因是有效模型结论", pending: true, wantStatus: "manual"},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := New(nil, func(context.Context, string) (Snapshot, error) {
				return Snapshot{Revision: 1}, nil
			}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
				return []filingaudit.Document{{AttachmentID: "form", Kind: "filing_form",
						Lines: []filingaudit.Line{{Location: location, Text: credit}}}},
					filingaudit.Unit{Code: "91330000000000000B"}, nil
			})
			var checks []filingaudit.Result
			for _, rule := range filingaudit.Rules() {
				item := filingaudit.Result{RuleID: rule.ID, Status: "pass",
					Message: "已核验的模型结论", Evidence: []filingaudit.Evidence{proof}}
				if rule.ID == test.missingRule {
					if !test.locationOnly {
						continue
					}
					item.Evidence[0].Kind = "image_location"
				}
				if test.pending && rule.ID == "system_and_unit" {
					item.Status, item.Message, item.Evidence = "manual", "该材料的单位角色需明确后比对", nil
				}
				checks = append(checks, item)
			}
			service.WithAssessor(&passingReview{checks: checks})
			var stages []string
			result, err := service.checkContents(t.Context(), "fixture", 1, nil, nil,
				func(stage string, _ []filingaudit.MaterialReview, _ int) error {
					stages = append(stages, stage)
					return nil
				})
			if err != nil || result.source != "deepseek" {
				t.Fatalf("混合批次应保留 AI 来源：%+v，%v", result, err)
			}
			index := slices.IndexFunc(result.checks, func(check filingaudit.Result) bool {
				return check.RuleID == "system_and_unit"
			})
			if index < 0 || result.checks[index].Status != test.wantStatus {
				t.Fatalf("名录结果应为 %s：%+v", test.wantStatus, result.checks)
			}
			wantedStages := []string{filingaudit.ReviewingMaterials}
			if test.missingRule != "" {
				wantedStages = append(wantedStages, "fallback")
				if result.coverage == nil || result.coverage.Status != "partial" ||
					!slices.ContainsFunc(result.coverage.Gaps, func(gap filingaudit.CoverageGap) bool {
						return strings.HasPrefix(gap.Reason, "AI 未完成规则核验：")
					}) {
					t.Fatalf("本地补审后仍需记录未完成的 AI 规则：%+v", result.coverage)
				}
			}
			if !slices.Equal(stages, wantedStages) {
				t.Fatalf("检查阶段应为 %v，实际 %v", wantedStages, stages)
			}
		})
	}
}

// TestUnverifiedModelPassTriggersLocalDirectoryCheck 用途 检查无证据的模型通过触发本地名录检查。
// 参数 t 为合成备案材料和服务入口的测试上下文。
// 返回值 无。
func TestUnverifiedModelPassTriggersLocalDirectoryCheck(t *testing.T) {
	service := New(nil, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{{AttachmentID: "form", Kind: "filing_form",
				Lines: []filingaudit.Line{{Location: "第 1 段", Text: "统一社会信用代码：91330000000000000A"}}}},
			filingaudit.Unit{Code: "91330000000000000B"}, nil
	})
	service.WithAssessor(&passingReview{})
	var stages []string
	result, err := service.checkContents(t.Context(), "fixture", 1, nil, nil,
		func(stage string, _ []filingaudit.MaterialReview, _ int) error {
			stages = append(stages, stage)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if result.source != "local_rules" || !slices.Equal(stages, []string{filingaudit.ReviewingMaterials, "fallback"}) {
		t.Fatalf("整批缺少有效模型结论时应走本地兜底：%s，%v", result.source, stages)
	}
	for _, check := range result.checks {
		if check.RuleID != "system_and_unit" {
			continue
		}
		if check.Status != "fail" || len(check.Evidence) == 0 || check.Evidence[0].AttachmentID != "form" {
			t.Fatalf("模型通过后没有保留名录差异及原件位置：%+v", check)
		}
		return
	}
	t.Fatal("缺少单位名录审核结果")
}

// TestLegacyReviewWithoutCoverageCannotRecommendPass 用途 验证历史摘要无覆盖时转人工。
// 参数 t 为旧格式结果的测试上下文。
// 返回值 无。
func TestLegacyReviewWithoutCoverageCannotRecommendPass(t *testing.T) {
	checks, _ := (&passingReview{}).Assess(t.Context(), nil, filingaudit.Unit{})
	got := recommendReview(Job{Status: "succeeded", Source: "deepseek", Checks: checks})
	if got == nil || got.Action != "manual_review" {
		t.Fatalf("缺少覆盖记录的任务应进入人工核实：%+v", got)
	}
}

// TestLocalLevelsDoNotCompareDifferentObjects 用途 验证本地规则不会把不同对象的等级当作同一字段冲突。
// 参数 t 为两份明确归属于不同对象的测试上下文。
// 返回值 无。
func TestLocalLevelsDoNotCompareDifferentObjects(t *testing.T) {
	docs := []filingaudit.Document{
		{AttachmentID: "A", Kind: "filing_form", Lines: []filingaudit.Line{
			{Text: "定级对象编号：A"}, {Text: "安全保护等级：第二级"},
		}},
		{AttachmentID: "B", Kind: "classification_report", Lines: []filingaudit.Line{
			{Text: "定级对象编号：B"}, {Text: "安全保护等级：第三级"},
		}},
	}
	for _, check := range filingaudit.Evaluate(docs, filingaudit.Unit{}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		if check.RuleID == "protection_level" && check.Status == "fail" {
			t.Fatalf("不同已知对象的等级被当成明确缺陷：%+v", check)
		}
	}
}
