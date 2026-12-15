package precheck

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"grade-business/internal/filingcontract"
)

// TestIndependentPrecheckBatches 用途 验证不同备案同时执行，且历史审核可单独读取。
// 参数 t 提供隔离数据库和可阻塞的独立审核服务。
// 返回值 无，跨案串批、重复提交或并行调度失效时失败。
func TestIndependentPrecheckBatches(t *testing.T) {
	service, systemC := newTestBatch(t)
	systemB := newCheckpointFiling(t, service, "AI-TEST-002")
	claims := make(chan string, 4)
	resume := make(chan struct{})
	serveTestReviewer(t, service, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		if len(m.Attachments) != 1 || !m.AuthorizeText {
			t.Error("每一批次只能领取本案原件和授权")
			w.WriteHeader(400)
			return
		}
		id := m.Attachments[0].ID
		claims <- id
		select {
		case <-resume:
			out := reviewerReply{}
			out.Checks = []filingcontract.Result{{RuleID: "object_number", Status: "manual", Message: id}}
			writeTestResult(w, m, out)
		case <-r.Context().Done():
		}
	})
	c, err := startAuthorized(t, service, systemC)
	if err != nil {
		t.Fatal(err)
	}
	b, err := startAuthorized(t, service, systemB)
	if err != nil || c.ID == b.ID {
		t.Fatalf("两个备案应有各自的审核批次：%v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		service.Run(ctx)
	}()
	defer func() { cancel(); <-stopped }()
	started := map[string]bool{}
	for range 2 {
		select {
		case id := <-claims:
			started[id] = true
		case <-time.After(2 * time.Second):
			t.Fatal("另一个备案应在首个模型调用阻塞时进入自己的审核")
		}
	}
	if !started[systemC] || !started[systemB] {
		t.Fatal("执行中的审核批次归属不正确")
	}
	active, err := startAuthorized(t, service, systemC)
	if err != nil || active.ID != c.ID || active.Status != "running" {
		t.Fatalf("执行中的重复点击应继续使用原批次：%v", err)
	}
	close(resume)
	waitBatchCheck(t, service, systemC, c.ID)
	waitBatchCheck(t, service, systemB, b.ID)
	cancel()
	<-stopped
	if _, err := service.Get(t.Context(), systemB, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("读取其他备案的批次应返回未找到：%v", err)
	}
	repeat, err := startAuthorized(t, service, systemC)
	if err != nil || repeat.ID == c.ID {
		t.Fatalf("再次发起应产生新批次并保留旧结果：%v", err)
	}
	active, err = startAuthorized(t, service, systemC)
	if err != nil || active.ID != repeat.ID || active.Status != "queued" {
		t.Fatalf("新批次排队时应复用同一批次：%v", err)
	}
	if err := service.runOne(t.Context(), systemC); err != nil {
		t.Fatal(err)
	}
	waitBatchCheck(t, service, systemC, repeat.ID)
	waitBatchCheck(t, service, systemC, c.ID)
}

// waitBatchCheck 用途 等待指定批次完成，并验证结果只属于该备案。
// 参数 t、service、filing、job 分别为验证上下文、服务、备案和批次号。
// 返回值 无。
func waitBatchCheck(t *testing.T, service *Service, filing, job string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		result, err := service.Get(t.Context(), filing, job)
		if err != nil {
			t.Fatal(err)
		}
		if result.Status == "succeeded" {
			if len(result.Checks) != len(filingcontract.Rules()) || !slices.ContainsFunc(result.Checks, func(check filingcontract.Result) bool {
				return check.RuleID == "object_number" && check.Message == filing
			}) {
				t.Fatalf("批次结果与备案不符：%+v", result)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("等待批次结果超时")
}

// TestBatchProgressPersistsMaterialResults 用途 验证逐件处理和终审进度可轮询且保留于本批次。
// 参数 t 提供隔离数据库、两个合成附件和服务端阶段回执。
// 返回值 无，流式进度未在终态前落库或阶段耗时缺失时失败。
func TestBatchProgressPersistsMaterialResults(t *testing.T) {
	service, filing := newTimeoutBatch(t)
	serveTestReviewer(t, service, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		if !m.AuthorizeImages || len(m.Attachments) != 2 {
			t.Error("两个附件和图像授权应随本次审核送达")
			w.WriteHeader(400)
			return
		}
		reviews := []filingcontract.MaterialReview{{AttachmentID: m.Attachments[0].ID, FileName: "备案表.docx", Status: "reviewed", ManualChecks: 1}}
		sendTestProgress(t, service, filing, w, filingcontract.ReviewingMaterials, reviews, 2)
		assertStoredMaterials(t, service, filing, filingcontract.ReviewingMaterials, 1)
		reviews = append(reviews, filingcontract.MaterialReview{AttachmentID: m.Attachments[1].ID, FileName: "定级报告.docx", Status: "reviewed"})
		for _, stage := range []string{filingcontract.ObservingImages, filingcontract.ComparingMaterials, filingcontract.SummarizingReview} {
			sendTestProgress(t, service, filing, w, stage, reviews, 2)
			assertStoredMaterials(t, service, filing, stage, 2)
		}
		writeTestResult(w, m, reviewerReply{})
	})
	ctx := filingcontract.WithTargetImageAuthorization(t.Context())
	first, err := service.startWithAuthorization(ctx, filing, false, "test-actor")
	if err != nil || first.Status != "queued" {
		t.Fatalf("应提交独立任务，状态=%s，错误=%v", first.Status, err)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	job, err := service.Get(t.Context(), filing, first.ID)
	if err != nil || job.Status != "succeeded" || job.Source != "deepseek" || len(job.Checks) != len(filingcontract.Rules()) {
		t.Fatalf("应取得完整模型回执，状态=%s，错误=%v", job.Status, err)
	}
	if job.MaterialReviewTotal != 2 || len(job.MaterialReviews) != 2 ||
		job.MaterialReviews[0].AttachmentID != "form" || job.MaterialReviews[1].AttachmentID != "report" {
		t.Fatalf("终审完成后未保留本批次的两份材料记录：%+v", job.MaterialReviews)
	}
	for _, stage := range []string{"queued", "materials", filingcontract.ReviewingMaterials,
		filingcontract.ObservingImages, filingcontract.ComparingMaterials, filingcontract.SummarizingReview} {
		if duration, recorded := job.StageDurationsMS[stage]; !recorded || duration < 0 {
			t.Errorf("批次缺少阶段 %s 的实际耗时：%+v", stage, job.StageDurationsMS)
		}
	}
}

// assertStoredMaterials 用途 核对可供前端轮询的阶段、总数与已处理数。
// 参数 t、service、filing、stage、count 分别为测试、服务、归属、期望阶段和处理数量。
// 返回值 无。
func assertStoredMaterials(t *testing.T, service *Service, filing, stage string, count int) {
	t.Helper()
	job, err := service.Get(t.Context(), filing, "")
	if err != nil || job.Stage != stage || job.MaterialReviewTotal != 2 || len(job.MaterialReviews) != count {
		t.Errorf("预审进度未按归属保存，阶段=%s，条数=%d，错误=%v", job.Stage, len(job.MaterialReviews), err)
	}
}
