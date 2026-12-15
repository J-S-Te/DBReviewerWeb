package precheck

import (
	"context"
	"errors"
	"testing"

	"grade-business/internal/filingcontract"
)

// 并发预扣与重启额度见独立审核服务 TestResumeModelBudgetIsAtomicAndSurvivesReclaim。
// TestModelBudgetIsAtomicAndSurvivesReclaim 用途 核实旧租约失效而已发送的真实调用仍能留痕。
// 参数 t 为一次性 PostgreSQL 库和两次任务领取的测试上下文。
// 返回值 无，旧租约继续发送请求、回执丢失或平台重复扣款时失败。
func TestModelBudgetIsAtomicAndSurvivesReclaim(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES('filing','AI-BUDGET','测试系统','测试单位','测试机构','2') RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	job, err := service.startWithAuthorization(t.Context(), filing, false, "test-actor")
	if err != nil {
		t.Fatal(err)
	}
	claim, err := service.claimFiling(t.Context(), filing)
	if err != nil || claim.run.job != job.ID {
		t.Fatalf("领取失败：%v", err)
	}
	service.releaseStoppedReview(t.Context(), &claim.run)
	resumed, err := service.claimFiling(t.Context(), filing)
	if err != nil || resumed.run.job != job.ID || resumed.run.claim == claim.run.claim {
		t.Fatalf("续审未在原任务上取得新租约：%v", err)
	}
	if err := claim.run.BeforeRequest(t.Context()); !errors.Is(err, errAILeaseLost) {
		t.Fatalf("旧领取不应继续审核：%v", err)
	}
	if err := resumed.run.BeforeRequest(t.Context()); err != nil {
		t.Fatalf("新领取应可继续审核：%v", err)
	}
	// 旧领取已发送的调用仍然计入本批量，平台只保存真实用量，不对服务端重复扣费。
	err = claim.run.recordUsage(t.Context(), filingcontract.Usage{
		Stage: "deepseek", Reported: true, PromptTokens: 7, CompletionTokens: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	var calls, tokens, receipts int
	err = pool.QueryRow(t.Context(), `SELECT ai_budget_calls,ai_budget_tokens,
		(SELECT count(*) FROM filing_precheck_ai_usage WHERE job_id=$1 AND claim_token=$2)
		FROM filing_prechecks WHERE id=$1`, job.ID, claim.run.claim).Scan(&calls, &tokens, &receipts)
	if err != nil || calls != 0 || tokens != 0 || receipts != 1 {
		t.Fatalf("平台重复扣费或旧租约回执未留痕：%d，%d，%d，%v", calls, tokens, receipts, err)
	}
	totals, err := resumed.run.loadModelUsageSummary(t.Context())
	if err != nil || len(totals) < 1 || totals[0].Calls != 1 ||
		totals[0].InputTokens != 7 || totals[0].CompletionTokens != 4 {
		t.Fatalf("续审未能读取同批已发用量 %+v %v", totals, err)
	}
}
