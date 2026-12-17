package precheck

import (
	"testing"

	"grade-business/internal/filingcontract"
)

// TestLegacyReviewWithoutCoverageCannotRecommendPass 用途 验证历史摘要无覆盖时转人工。
// 参数 t 为旧格式结果的测试上下文。
// 返回值 无。
func TestLegacyReviewWithoutCoverageCannotRecommendPass(t *testing.T) {
	var checks []filingcontract.Result
	for _, rule := range filingcontract.Rules() {
		checks = append(checks, filingcontract.Result{RuleID: rule.ID, Status: "pass"})
	}
	got := recommendReview(Job{Status: "succeeded", Source: "deepseek", Checks: checks})
	if got == nil || got.Action != "manual_review" {
		t.Fatalf("缺少覆盖记录的任务应进入人工核实：%+v", got)
	}
}
