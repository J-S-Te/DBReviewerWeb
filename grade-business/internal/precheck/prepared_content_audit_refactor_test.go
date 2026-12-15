package precheck

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestAuditRefactorPreparedContentLifecycle 用途 验证跨进程领取、原件隔离、版本屏障和预热失败降级。
// 参数 t 为专用 grade_business_test 数据库集成测试上下文。
// 返回值 无，预热代替主审、材料换版未隔离或预热失败阻塞主审时失败。
func TestAuditRefactorPreparedContentLifecycle(t *testing.T) {
	ctx := t.Context()
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
        (kind,number,system_name,organization_name,assessment_org,level)
        VALUES('filing','PREP-001','合成系统','合成单位','合成机构','2')
        RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	original := Material{ID: "fixture", Kind: "filing_form", FileName: "备案表.docx", Digest: strings.Repeat("a", 64)}
	snapshot := Snapshot{Revision: 1, Materials: []Material{original}}
	source := func(context.Context, string) (Snapshot, error) { return snapshot, nil }
	if _, err := pool.Exec(ctx, "UPDATE business_cases SET material_revision=1 WHERE id=$1", filing); err != nil {
		t.Fatal(err)
	}

	service := New(pool, source)
	var preparations, audits atomic.Int32
	serveTestReviewer(t, service, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		if r.URL.Path != "/v1/prepare" || m.AuthorizeImages || m.AuthorizeText || m.ResumeKey != "" ||
			len(m.Attachments) != 1 || m.Attachments[0].ID != original.ID {
			t.Error("预热不应携带正式审核的授权或读取其他原件")
		}
		preparations.Add(1)
		io.WriteString(w, `{"prepared":true}`)
	})
	first, err := service.startWithAuthorization(filingcontract.WithTargetImageAuthorization(ctx), filing, false, "synthetic-operator")
	if err != nil || first.Status != "queued" || first.PreparingMaterials || preparations.Load() != 0 {
		t.Fatalf("提交时不应读取原件，状态=%s，预热=%d，错误=%v", first.Status, preparations.Load(), err)
	}
	if err := service.prepareOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var pending bool
	err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM filing_audit_warm_requests WHERE filing_id=$1)
        OR EXISTS(SELECT 1 FROM filing_audit_preparations WHERE filing_id=$1)`, filing).Scan(&pending)
	if err != nil || pending || preparations.Load() != 1 {
		t.Fatalf("预热成功后平台不应留原文缓存或租约，待处理=%v，错误=%v", pending, err)
	}

	restarted := New(pool, source)
	serveTestReviewer(t, restarted, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		if r.URL.Path == "/v1/prepare" {
			preparations.Add(1)
			io.WriteString(w, `{"prepared":false}`)
			return
		}
		call := audits.Add(1)
		if r.URL.Path != "/v1/audits" || len(m.Attachments) != 1 || m.Attachments[0].ID != original.ID ||
			m.AuthorizeText != (call == 1) || m.AuthorizeImages != (call == 1) {
			t.Error("重启后应按本批授权重新提交原件，换版后旧授权不得沿用")
		}
		writeTestResult(w, m, reviewerReply{})
	})
	if err := restarted.runOne(ctx, filing); err != nil {
		t.Fatal(err)
	}
	finished, err := restarted.Get(ctx, filing, first.ID)
	if err != nil || finished.Status != "succeeded" || finished.CreatedAt == nil || finished.FinishedAt == nil ||
		finished.CheckedRuleCount == nil || finished.PassedRules == nil || finished.ElapsedMS == nil ||
		len(finished.Checks) != len(filingcontract.Rules()) || audits.Load() != 1 || finished.Stale {
		t.Fatalf("重启后主审回执应完整落库，状态=%s，读取=%d，错误=%v", finished.Status, audits.Load(), err)
	}

	snapshot.Revision = 2
	snapshot.Materials[0].Digest = strings.Repeat("b", 64)
	if _, err := pool.Exec(ctx, "UPDATE business_cases SET material_revision=2 WHERE id=$1", filing); err != nil {
		t.Fatal(err)
	}
	old, err := restarted.Get(ctx, filing, first.ID)
	if err != nil || !old.Stale || old.InitialReview != nil {
		t.Fatalf("换版不得显示旧首审，过期=%v，错误=%v", old.Stale, err)
	}
	if err := restarted.prepareOnce(ctx); !errors.Is(err, errReviewStream) || preparations.Load() != 2 {
		t.Fatalf("异常预热回执不得算作成功，次数=%d，错误=%v", preparations.Load(), err)
	}
	next, err := restarted.Start(ctx, filing)
	if err != nil || next.ID == first.ID || next.PreparingMaterials {
		t.Fatalf("预热失败后应可直接领取新批次，错误=%v", err)
	}
	if err := restarted.runOne(ctx, filing); err != nil {
		t.Fatal(err)
	}
	result, err := restarted.Get(ctx, filing, next.ID)
	if err != nil || result.Status != "succeeded" || result.Stale || audits.Load() != 2 {
		t.Fatalf("预热失败仍应按本版原件审核，状态=%s，错误=%v", result.Status, err)
	}
}
