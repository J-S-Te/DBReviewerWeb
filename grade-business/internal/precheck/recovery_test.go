package precheck

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestCatalogStageSeparate 用途 验证模型目录问题只在诊断中显示，实发调用计数不变。
// 参数 t 为合成目录故障与实际推理回执的测试上下文。
// 返回值 无，缺少故障或将目录计入推理时失败。
func TestCatalogStageSeparate(t *testing.T) {
	issue := &filingcontract.CatalogFailure{HTTPStatus: 403, Attempts: 1, Reason: "forbidden", Message: "模型列表访问被拒绝"}
	calls := []stageDetailCall{
		{catalogFailure: issue},
		{StageDetailRequest: StageDetailRequest{ID: "ok", Kind: "quality"}},
	}
	detail := buildStageDetail(filingcontract.ReviewingMaterials, Job{}, calls)
	if detail.RequestCount != 1 || len(detail.Requests) != 1 || detail.Requests[0].ID != "ok" ||
		len(detail.CatalogFailures) != 1 || detail.CatalogFailures[0].HTTPStatus != 403 {
		t.Fatalf("错误计入实际推理 %+v", detail)
	}
}

// 目录异常的预算退还、跨章增量核验见服务端 TestPersistedBudget 和 TestResumeAcrossRestart。
// TestCatalogBudgetAndRelationRecovery 用途 核对目录故障经真实平台接入落库且不计入推理。
// 参数 t 为一次性 PostgreSQL 库和回环审核服务的测试上下文。
// 返回值 无，丢失目录诊断、错误计费、业务缺口被平台重新送审时失败。
func TestCatalogBudgetAndRelationRecovery(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,material_revision)
		VALUES('filing','AI-RECOVERY','测试系统','测试单位','测试机构','2',1) RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1, Materials: []Material{{
			ID: "report", Kind: "classification_report", FileName: "样例.docx", Digest: strings.Repeat("a", 64),
		}}}, nil
	})
	serveTestReviewer(t, service, func(w http.ResponseWriter, _ *http.Request, in reviewerManifest) {
		issue := &filingcontract.CatalogFailure{HTTPStatus: 403, Reason: "forbidden", Attempts: 1}
		usage := &filingcontract.Usage{Stage: "deepseek", Model: "fixture", Outcome: "catalog_failed",
			Trace: &filingcontract.ModelCallTrace{CallKind: "catalog"}}
		if err := json.NewEncoder(w).Encode(reviewerEvent{
			Version: 1, Type: "catalogFailure", Usage: usage, CatalogFailure: issue,
		}); err != nil {
			t.Error(err)
		}
		writeTestResult(w, in, reviewerReply{Mode: "partial"})
	})
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err = service.runOne(ctx, filing); err != nil {
		t.Fatal(err)
	}
	current, err := service.Get(ctx, filing, job.ID)
	if err != nil || current.Status != "succeeded" || current.Fallback == "" {
		t.Fatalf("不可重试的诊断未保留 %s %v", current.Status, err)
	}
	events, err := service.stageCalls(ctx, filing, job.ID, "deepseek")
	if err != nil || len(events) != 1 || events[0].catalogFailure == nil || events[0].catalogFailure.HTTPStatus != 403 {
		t.Fatalf("目录故障未落库 %v", err)
	}
	run := aiExecution{service: service, job: job.ID}
	totals, err := run.loadModelUsageSummary(ctx)
	if err != nil || len(totals) != 1 || totals[0].Calls != 0 {
		t.Fatalf("目录失败不能算作推理 %+v %v", totals, err)
	}
}
