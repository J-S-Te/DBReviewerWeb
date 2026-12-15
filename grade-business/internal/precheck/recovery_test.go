package precheck

import (
	"context"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestCatalogStageSeparate 用途 验证模型目录问题只在诊断中显示，实发调用计数不变。
// 参数 t 为合成目录故障与实际推理回执的测试上下文。
// 返回值 无，缺少故障或将目录计入推理时失败。
func TestCatalogStageSeparate(t *testing.T) {
	issue := &filingaudit.CatalogFailure{HTTPStatus: 403, Attempts: 1, Reason: "forbidden", Message: "模型列表访问被拒绝"}
	calls := []stageDetailCall{
		{catalogFailure: issue},
		{StageDetailRequest: StageDetailRequest{ID: "ok", Kind: "quality"}},
	}
	detail := buildStageDetail(filingaudit.ReviewingMaterials, Job{}, calls)
	if detail.RequestCount != 1 || len(detail.Requests) != 1 || detail.Requests[0].ID != "ok" ||
		len(detail.CatalogFailures) != 1 || detail.CatalogFailures[0].HTTPStatus != 403 {
		t.Fatalf("错误计入实际推理 %+v", detail)
	}
}

// TestResumeSnapshotParts 用途 验证质量清单、跨章补审标记与独立重试条件。
// 参数 t 为不同快照组合的测试上下文。
// 返回值 无，误重试已经完成的窗口或丢失可补窗口时失败。
func TestResumeSnapshotParts(t *testing.T) {
	result := filingaudit.BatchResult{Quality: &filingaudit.QualityReview{Status: "complete"},
		Relations: &filingaudit.ComprehensiveReview{Status: "partial", RelationRetryable: true}}
	q, r := snapshotWork(result, true)
	if q || !r {
		t.Fatal("应仅续审跨章")
	}
	result.Relations.RelationRetryable = false
	result.Quality.Status = "partial"
	q, r = snapshotWork(result, true)
	if !q || r {
		t.Fatal("应仅续审质量")
	}
	result.Quality.UnfinishedRanges = []filingaudit.QualityRange{{Reason: "单句超长"}}
	q, r = snapshotWork(result, true)
	if q || r {
		t.Fatal("只有人工缺口不得重发")
	}
	result.Quality.UnfinishedRanges[0].Retryable = true
	result.Relations = nil
	q, r = snapshotWork(result, true)
	if !q || !r {
		t.Fatal("不能遗漏首次未运行的跨章")
	}
}

type relationRecoveryProbe struct {
	varyingSnapshotModel
	recovered bool
}

// ReviewRelationsResuming 用途 模拟仅在读回验收索引后才可完成的第二轮跨章审核。
// 参数 ctx 为当前任务，docs 为原件，first 为首轮覆盖，prior 为已存的跨章回执。
// 返回值 本次已核结果。
func (probe *relationRecoveryProbe) ReviewRelationsResuming(ctx context.Context, docs []filingaudit.Document,
	first *filingaudit.Coverage, prior *filingaudit.ComprehensiveReview,
) *filingaudit.ComprehensiveReview {
	probe.recovered = prior != nil && prior.RelationWindows["sample"].Rounds == 1
	return probe.ReviewRelations(ctx, docs, first)
}

// TestCatalogBudgetAndRelationRecovery 用途 验证同一任务目录失败退回预留且跨章窗口可单独从数据库恢复。
// 参数 t 为一次性 PostgreSQL 库和模拟审核客户端的测试上下文。
// 返回值 无，退还、诊断、同版恢复或公开字段边界错误时失败。
func TestCatalogBudgetAndRelationRecovery(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES('filing','AI-RECOVERY','测试系统','测试单位','测试机构','2') RETURNING id::text`).Scan(&filing); err != nil {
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
	ctx := t.Context()
	run := &claim.run
	if err := run.reserveModelBudget(ctx, filingaudit.ModelBatchLimits{Calls: 1, Tokens: 40}, 40); err != nil {
		t.Fatal(err)
	}
	issue := &filingaudit.CatalogFailure{HTTPStatus: 403, Reason: "forbidden", Attempts: 1}
	run.saveProviderUsage(ctx, filingaudit.Usage{Stage: "deepseek", Model: "fixture", Outcome: "catalog_failed",
		Trace: &filingaudit.ModelCallTrace{CallKind: "catalog", CatalogFailure: issue}}, -40)
	var calls, tokens int
	err = pool.QueryRow(ctx, `SELECT ai_budget_calls,ai_budget_tokens FROM filing_prechecks WHERE id=$1`, job.ID).Scan(&calls, &tokens)
	if err != nil || calls != 0 || tokens != 0 {
		t.Fatalf("未发送的预算没有结清 %d %d %v", calls, tokens, err)
	}
	events, err := service.stageCalls(ctx, filing, job.ID, "deepseek")
	if err != nil || len(events) != 1 || events[0].catalogFailure == nil || events[0].catalogFailure.HTTPStatus != 403 {
		t.Fatalf("目录故障未落库 %v", err)
	}
	totals, err := run.loadModelUsageSummary(ctx)
	if err != nil || len(totals) != 1 || totals[0].Calls != 0 {
		t.Fatalf("目录失败不能算作推理 %+v %v", totals, err)
	}
	checkRelationRecovery(t, run)
}

// checkRelationRecovery 用途 确认质量已通过时仍能补审跨章，成功后整案复用。
// 参数 t 为带数据库的测试上下文，run 为有授权的有效任务租约。
// 返回值 无，重复调用、缺失回执或泄漏内部索引时失败。
func checkRelationRecovery(t *testing.T, run *aiExecution) {
	ctx := t.Context()
	model := &relationRecoveryProbe{}
	run.service.WithAssessor(model)
	materials := []Material{{ID: "report", FileName: "样例.docx", Digest: strings.Repeat("a", 64)}}
	key := auditSnapshotKey(materials, filingaudit.Unit{}, run.service.profile(), run.targetImages)
	previous := filingaudit.BatchResult{Checks: []filingaudit.Result{{RuleID: "protection_level", Status: "pass"}},
		Quality: &filingaudit.QualityReview{Status: "complete"},
		Relations: &filingaudit.ComprehensiveReview{Status: "partial", RelationRetryable: true,
			RelationWindows: map[string]filingaudit.RelationWindowReceipt{"sample": {Rounds: 1}}}}
	if err := run.Save(ctx, key, previous); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		batch, err := run.assessAuditSnapshot(ctx, model, nil, materials, filingaudit.Unit{},
			func(string, []filingaudit.MaterialReview, int) error { return nil })
		if err != nil || batch.Relations == nil || batch.Relations.Status != "complete" ||
			batch.Relations.RelationWindows != nil || !model.recovered || model.relationCalls != 1 ||
			model.qualityCalls != 0 || model.calls != 0 {
			t.Fatalf("应只对跨章补审一次，命中=%v 主审=%d 质量=%d 跨章=%d 错误=%v",
				model.recovered, model.calls, model.qualityCalls, model.relationCalls, err)
		}
	}
}
