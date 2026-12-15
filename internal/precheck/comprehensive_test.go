package precheck

import (
	"context"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestSeparateReviewerConsent 用途 验证领取预审任务时文本许可与整图许可相互隔离。
// 参数 t 为独立 PostgreSQL 的测试上下文。
// 返回值 无，任一授权标记不符时报错。
func TestSeparateReviewerConsent(t *testing.T) {
	pool := isolatedPool(t)
	s := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	for _, tc := range []struct {
		id, actor string
		images    bool
	}{
		{"00000000-0000-4000-8000-0000000000d1", "", false},
		{"00000000-0000-4000-8000-0000000000d2", "actor", false},
		{"00000000-0000-4000-8000-0000000000d3", "actor", true},
	} {
		ctx := t.Context()
		if tc.images {
			ctx = filingcontract.WithTargetImageAuthorization(ctx)
		}
		if _, err := s.startWithAuthorization(ctx, tc.id, false, tc.actor); err != nil {
			t.Fatal(err)
		}
		job, err := s.claimFiling(ctx, tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if job.run.authorized != (tc.actor != "") || job.run.targetImages != tc.images {
			t.Fatalf("授权不符 %s text=%v images=%v", tc.id, job.run.authorized, job.run.targetImages)
		}
	}
}

// TestPartialComprehensiveRecommendation 用途 验证基础覆盖完整也必须披露跨章复核遗漏。
// 参数 t 为测试上下文。
// 返回值 无。
func TestPartialComprehensiveRecommendation(t *testing.T) {
	coverage := &filingcontract.Coverage{Status: "complete", Comprehensive: &filingcontract.ComprehensiveReview{Status: "partial", Limitations: []string{"未执行跨章复核"}}}
	coverage.Conclusions = []filingcontract.AuditConclusion{{ID: "comprehensive:123", Title: "业务等级", Conclusion: "pending", RuleIDs: []string{"protection_level"}, Reason: "双边表述不一致", Sources: []string{"comprehensive"}}}
	rec := recommendReview(Job{Status: "succeeded", Coverage: coverage})
	if !rec.Incomplete || rec.PendingIssueCount != 1 || rec.Action != "manual_review" {
		t.Fatalf("missing review: %+v", rec)
	}
}
