package precheck

import (
	"testing"

	"grade-business/internal/filingcontract"
)

// TestReviewerQualityApplicability 用途 校验报告质量复核不适用与真正未完成的业务口径。
// 参数 t 为合成审核服务回执的测试上下文。
// 返回值 无，缺件被视为通过或无需复核被计为模型失败时失败。
func TestReviewerQualityApplicability(t *testing.T) {
	coverage := &filingcontract.Coverage{Status: "complete", Quality: &filingcontract.QualityReview{Status: "skipped"}}
	if codes, incomplete := auditCoverageGaps(coverage); incomplete || len(codes) != 0 {
		t.Fatalf("无报告时不产生质量故障 %v", codes)
	}
	coverage.Comprehensive = &filingcontract.ComprehensiveReview{Status: "complete", MaterialNotice: "缺少定级报告"}
	if codes, incomplete := auditCoverageGaps(coverage); !incomplete || len(codes) != 0 {
		t.Fatalf("缺件应保留待核，不能算作执行错误 %v", codes)
	}
	coverage.Comprehensive = nil
	for _, state := range []string{"disabled", "partial"} {
		coverage.Quality.Status = state
		if codes, incomplete := auditCoverageGaps(coverage); !incomplete || len(codes) == 0 {
			t.Fatalf("不可将 %s 当成通过", state)
		}
	}
}
