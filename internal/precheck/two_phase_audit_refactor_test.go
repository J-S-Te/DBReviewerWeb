package precheck

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"grade-business/internal/filingcontract"
)

// TestAuditRefactorWarmStartReturnsHardRules 用途 验证首版依赖审核程序的真实回执，重提和轮询保持同案同版。
// 参数 t 为隔离 PostgreSQL 测试上下文。
// 返回值 无，未收到回执即显示正文结果、越版返回或失败无法重试时失败。
func TestAuditRefactorWarmStartReturnsHardRules(t *testing.T) {
	ctx := t.Context()
	pool := isolatedPool(t)
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
        (kind,number,system_name,organization_name,assessment_org,level,material_revision)
        VALUES('filing','WARM-FIRST','合成系统','合成单位','合成机构','2',1)
        RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	items := []Material{
		{ID: "form", FileName: "备案表.docx", Kind: "filing_form"},
		{ID: "report", FileName: "定级报告.docx", Kind: "classification_report"},
	}
	var revision atomic.Int64
	revision.Store(1)
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: revision.Load(), Materials: items}, nil
	})
	var changed, replace atomic.Bool
	service.WithUnitSource(func(ctx context.Context, id string) (filingcontract.Unit, error) {
		if changed.Load() {
			return filingcontract.Unit{Name: "新单位事实"}, nil
		}
		if replace.Swap(false) {
			if _, err := pool.Exec(ctx, "UPDATE business_cases SET material_revision=2 WHERE id=$1", id); err != nil {
				return filingcontract.Unit{}, err
			}
		}
		return filingcontract.Unit{Name: "合成单位"}, nil
	})

	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var reads atomic.Int32
	serveTestReviewer(t, service, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		if r.URL.Path != "/v1/audits" || len(m.Attachments) != 2 || m.Unit == nil || m.Unit.Name != "合成单位" {
			t.Error("主审应同时收到两张原件和本版单位名录")
		}
		enc := json.NewEncoder(w)
		if reads.Add(1) > 1 {
			// 缺失结果载荷的终态属于契约错误，不能把排队首版发布为完成。
			enc.Encode(reviewerEvent{Version: 1, Type: "result"})
			return
		}
		if err := enc.Encode(reviewerEvent{Version: 1, Type: "initial", Coverage: streamedInitialCoverage()}); err != nil {
			t.Error(err)
			return
		}
		w.(http.Flusher).Flush()
		select {
		case <-release:
			writeTestResult(w, m, reviewerReply{})
		case <-r.Context().Done():
		}
	})
	first, err := service.Start(ctx, filing)
	if err != nil || first.PreparingMaterials || reads.Load() != 0 || first.InitialReview == nil ||
		len(first.InitialReview.Findings) == 0 || first.InitialReview.Coverage == nil ||
		first.InitialReview.Coverage.Status != "partial" || len(first.InitialReview.Coverage.Subchecks) != 0 {
		t.Fatalf("排队时只应展示必传件检查及待审核范围，err=%v，原件读取=%d", err, reads.Load())
	}
	done := make(chan error, 1)
	go func() { done <- service.runOne(ctx, filing); close(done) }()
	defer func() { unblock(); <-done }()
	waitForReviewerInitial(t, service, filing, first.ID)
	warm, err := service.Start(ctx, filing)
	if err != nil || warm.ID != first.ID || warm.InitialReview == nil || warm.InitialReview.Coverage == nil || reads.Load() != 1 {
		t.Fatalf("重提应复用运行中的同一首版，err=%v，原件读取=%d", err, reads.Load())
	}
	checks := warm.InitialReview.Coverage.Subchecks
	for _, key := range []string{"core_object_name", "core_grade_formula", "core_signature_order", "filing_cover_seal", "report_seal"} {
		if !slices.ContainsFunc(checks, func(item filingcontract.AuditSubcheck) bool { return item.Key == key }) {
			t.Errorf("首版缺少本地回执 %q", key)
		}
	}
	again, err := service.Get(ctx, filing, warm.ID)
	if err != nil || again.InitialReview == nil || again.InitialReview.Coverage == nil ||
		len(again.InitialReview.Coverage.Subchecks) != len(checks) {
		t.Fatalf("轮询应读到同一份已落库首版，err=%v", err)
	}
	changed.Store(true)
	outdated, err := service.Start(ctx, filing)
	if !errors.Is(err, errAIInputSuperseded) || outdated.InitialReview != nil {
		t.Fatalf("重提不得返回运行批次绑定的旧单位首版，err=%v", err)
	}
	changed.Store(false)
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// 在读取本次提交的材料清单之后换版，提交方仍持有上一版附件快照。
	replace.Store(true)
	superseded, err := service.Start(ctx, filing)
	if !errors.Is(err, errAIInputSuperseded) || superseded.InitialReview != nil {
		t.Fatalf("提交不得发布已换版的首版，err=%v", err)
	}
	revision.Store(2)
	next, err := service.Start(ctx, filing)
	if err != nil || next.ID == first.ID || next.PreparingMaterials {
		t.Fatalf("换版后应领取新任务，err=%v", err)
	}
	if err := service.runOne(ctx, filing); err != nil {
		t.Fatal(err)
	}
	ended, err := service.Get(ctx, filing, next.ID)
	if err != nil || ended.Status != "failed" || ended.Stale || ended.Failure == "" || reads.Load() != 2 {
		t.Fatalf("异常回执应结束排队并给出失败原因，状态=%s，err=%v", ended.Status, err)
	}
	retry, err := service.Start(ctx, filing)
	if err != nil || retry.ID == next.ID || retry.Status != "queued" || retry.PreparingMaterials {
		t.Fatalf("失败后应可重新发起审核，err=%v", err)
	}
}

// streamedInitialCoverage 用途 构造带有嵌图位置和图像缺口的跨材料首版回执。
// 参数 无。
// 返回值 含硬规则和视觉依据的首版覆盖记录。
func streamedInitialCoverage() *filingcontract.Coverage {
	return &filingcontract.Coverage{
		Status: "partial",
		Gaps: []filingcontract.CoverageGap{{
			Kind: filingcontract.GapKindVisualUnverified, AttachmentID: "report", Location: "第4段", Reason: "批准区域无法裁切",
		}},
		Subchecks: []filingcontract.AuditSubcheck{
			{Key: "core_object_name", Status: "pass"},
			{Key: "core_grade_formula", Status: "manual"},
			{Key: "core_signature_order", Status: "pass"},
			{Key: "filing_cover_seal", Status: "manual", Evidence: []filingcontract.Evidence{{
				AttachmentID: "form", Location: "第2段", WordAnchor: filingcontract.WordEvidenceAnchor{Paragraph: 2},
				VisualRegionID: "fixture-region",
			}}},
			{Key: "report_seal", Status: "manual"},
		},
	}
}

// waitForReviewerInitial 用途 在终态尚未发送时核验轮询能读到首版及原件位置。
// 参数 t 为测试上下文，service 为平台实例，filing 和 id 为备案及其批次编号。
// 返回值 无，原件定位丢失或首版超时未落库时失败。
func waitForReviewerInitial(t *testing.T, service *Service, filing, id string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		job, err := service.Get(t.Context(), filing, id)
		if err != nil {
			t.Fatal(err)
		}
		initial := job.InitialReview
		if initial != nil && initial.Coverage != nil && len(initial.Coverage.Subchecks) > 0 {
			coverage := initial.Coverage
			if job.Status != "running" || len(coverage.Gaps) != 1 || coverage.Gaps[0].AttachmentID != "report" ||
				coverage.Gaps[0].Location != "第4段" || coverage.Gaps[0].Kind != filingcontract.GapKindVisualUnverified {
				t.Fatal("流式首版不得遗失定级报告的视觉缺口及位置")
			}
			for _, item := range coverage.Subchecks {
				if item.Key == "filing_cover_seal" && len(item.Evidence) == 1 {
					anchor := item.Evidence[0]
					if anchor.AttachmentID == "form" && anchor.WordAnchor.Paragraph == 2 && anchor.VisualRegionID == "fixture-region" {
						return
					}
				}
			}
			t.Fatal("流式首版不得遗失备案表嵌图定位")
		}
		select {
		case <-deadline:
			t.Fatalf("首版未在终态之前落库，状态=%s", job.Status)
		case <-tick.C:
		}
	}
}
