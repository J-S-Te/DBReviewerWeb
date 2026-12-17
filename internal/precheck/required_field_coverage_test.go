package precheck

import (
	"context"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestRequiredFieldCoverageReadback 用途 验证缺栏位的模型批次保存独立字段状态，刷新后仍可复查。
// 参数 t 为隔离 PostgreSQL 与本地替代模型的测试上下文。
// 返回值 无。若字段记录未入库、失去原件定位或被模型通过掩盖则失败。
func TestRequiredFieldCoverageReadback(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,material_revision)
		VALUES('filing','FIELD-COVERAGE-01','测试系统','合成单位甲','测试机构' ,'2',1) RETURNING id::text`).Scan(&filing)
	if err != nil {
		t.Fatal(err)
	}
	service := New(pool, func(ctx context.Context, id string) (Snapshot, error) {
		snapshot, err := testSnapshot(ctx, id)
		snapshot.Materials = append(snapshot.Materials, Material{ID: "report", Kind: "classification_report", FileName: "合成定级报告.docx"})
		return snapshot, err
	})
	replayReview(t, service, "required", filing)
	started, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	job, err := service.Get(t.Context(), filing, started.ID)
	if err != nil || job.Status != "succeeded" || job.Coverage == nil || job.Coverage.Status != "partial" {
		t.Fatalf("应读回成功办结且字段仍有缺口的批次：%+v，%v", job, err)
	}
	assertRequiredFieldReceipts(t, job)
}

// assertRequiredFieldReceipts 用途 核对独立字段范围、真实原件锚点和人工复核建议。
// 参数 t、job 为测试上下文和从数据库读回的批次。
// 返回值 无。已核字段和缺栏未分别发布时失败。
func assertRequiredFieldReceipts(t *testing.T, job Job) {
	t.Helper()
	receipts := make(map[string]filingcontract.AuditSubcheck)
	for _, item := range job.Coverage.Subchecks {
		receipts[item.Key] = item
	}
	name, credit := receipts["filing_unit_name"], receipts["filing_unit_credit_code"]
	if name.Status != "checked" || name.ScopeKey == "" || len(name.Evidence) != 1 ||
		name.Evidence[0].WordAnchor.Paragraph != 1 ||
		credit.Status != "insufficient_evidence" || name.ScopeKey != credit.ScopeKey {
		t.Fatalf("名录名称证据与缺少信用代码应分别记录：%+v", receipts)
	}
	if rec := recommendReview(job); rec == nil || rec.Action != "manual_review" {
		t.Fatalf("字段缺口应保留为人工复核建议：%+v", rec)
	}
}
