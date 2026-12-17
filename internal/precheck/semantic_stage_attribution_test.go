package precheck

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestStageDetailRestoresHistoricalSemanticTrace 用途 通过实际持久化台账核对历史严格语义调用归因。
// 参数 t 为隔离测试库和合成备案的数据上下文。
// 返回值 无。
func TestStageDetailRestoresHistoricalSemanticTrace(t *testing.T) {
	pool := isolatedPool(t)
	ctx := t.Context()
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,material_revision)
		VALUES('filing','SYNTH-ATTRIBUTION','合成系统','合成单位','合成机构' ,'2',1)
		RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) { return Snapshot{Revision: 1}, nil })
	base := os.Getenv("REVIEW_SERVICE_URL")
	endpoint, err := url.Parse(base)
	if err != nil || endpoint.Hostname() != "127.0.0.1" {
		t.Fatal("历史摘要测试只允许本机隔离审核服务")
	}
	if err := service.WithReviewer(base, os.Getenv("REVIEW_SERVICE_TOKEN"), reviewFilesTest{}); err != nil {
		t.Fatal(err)
	}
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := service.claimFiling(ctx, filing)
	if err != nil {
		t.Fatal(err)
	}
	recordSyntheticSemanticCall(t, &claim.run)
	mux := http.NewServeMux()
	service.Register(mux)
	detail := queryTestStage(t, mux, filing, job.ID, "deepseek", http.StatusOK)
	if detail.RequestCount != 1 || len(detail.Requests) != 1 || len(detail.Items) != 1 {
		t.Fatalf("历史已发送调用应恢复其原子动作：%+v", detail)
	}
	call := detail.Requests[0]
	if !call.RecoveredFromContent || call.SemanticBundle != "A" || len(call.Checkpoints) != 1 ||
		call.Checkpoints[0].Field != "report_builder" || detail.Items[0].ScopeKey != call.ObjectID ||
		!call.ContentAvailable || len(call.Returned) != 1 || call.Returned[0].Field != "report_builder" ||
		call.Returned[0].Status != "returned" || call.Returned[0].ReportedStatus != "pass" || call.Validation != "valid" {
		t.Fatalf("供应商回包及包级校验应分别记录：%+v", call)
	}
}

// recordSyntheticSemanticCall 用途 写入已有脱敏正文、没有结构化摘要的历史物理调用。
// 参数 t、run 为测试与同一备案批次的有效租约。
// 返回值 无。
func recordSyntheticSemanticCall(t *testing.T, run *aiExecution) {
	t.Helper()
	const wire = `{"semanticBundle":"A","objectId":"O0011223344556677","sources":[{"sourceId":"Ssample1"}],
		"checkpoints":[{"RuleID":"responsible_entity","CheckpointID":"report_builder","Mode":"AI_SEMANTIC","Bundle":"A"}]}`
	run.recordUsage(t.Context(), filingcontract.Usage{Stage: filingcontract.ReviewingMaterials, Outcome: "success",
		Validation: "valid", HTTPStatus: 200, Trace: &filingcontract.ModelCallTrace{CallID: "synthetic-historical"},
		Content: &filingcontract.ModelCallContent{Request: []filingcontract.ModelCallMessage{{Role: "user", Text: wire}},
			Response: `{"passed_codes":["report_builder"]}`}})
}
