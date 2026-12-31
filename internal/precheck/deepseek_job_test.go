package precheck

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestPrecheckReportsRunningProgress 用途 验证轮询可读到后端正在执行的真实阶段。
// 参数 t 提供隔离数据库和可观察的独立审核服务。
// 返回值 无，阶段未按流式服务进度落库时失败。
func TestPrecheckReportsRunningProgress(t *testing.T) {
	service, id := newTestBatch(t)
	serveTestReviewer(t, service, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		assertProgressStage(t, service, id, "running", "materials")
		sendTestProgress(t, service, id, w, filingcontract.ReviewingMaterials, nil, len(m.Attachments))
		assertProgressStage(t, service, id, "running", "deepseek")
		writeTestResult(w, m, reviewerReply{})
	})
	if _, err := startAuthorized(t, service, id); err != nil {
		t.Error(err)
		return
	}
	assertProgressStage(t, service, id, "queued", "")
	if err := service.runOne(t.Context(), id); err != nil {
		t.Error(err)
		return
	}
	assertProgressStage(t, service, id, "succeeded", "")
}

// assertProgressStage 用途 通过轮询接口的数据格式核对队列和阶段。
// 参数 t、service、id、status、stage 分别为测试、服务、备案和两个期望状态值。
// 返回值 无。
func assertProgressStage(t *testing.T, service *Service, id, status, stage string) {
	t.Helper()
	job, err := service.Get(t.Context(), id, "")
	if err != nil {
		t.Error(err)
		return
	}
	raw, err := json.Marshal(job)
	if err != nil {
		t.Error(err)
		return
	}
	var result struct {
		Status string `json:"status"`
		Stage  string `json:"progressStage"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Error(err)
		return
	}
	if result.Status != status || result.Stage != stage {
		t.Errorf("预期 %s/%s，实际 %s/%s", status, stage, result.Status, result.Stage)
	}
}

// TestDeepSeekJobProfileAndRetry 用途 核对 PDF 签章适用时模型失败、独立重审和历史结果保留。
// 参数 t 提供显式隔离的 PostgreSQL 和任务上下文。
// 返回值 无。
func TestDeepSeekJobProfileAndRetry(t *testing.T) {
	service, id := newTestBatch(t)
	service.source = func(ctx context.Context, filing string) (Snapshot, error) {
		snapshot, err := testSnapshot(ctx, filing)
		snapshot.Materials[0].Kind = "classification_report"
		snapshot.Materials[0].FileName = "定级报告.pdf"
		return snapshot, err
	}
	var selected atomic.Value
	var calls atomic.Int32
	selected.Store(reviewerProfile{Revision: "test", Profile: "local", TextEnabled: false, ImagesEnabled: false})
	profile := func() reviewerProfile { return selected.Load().(reviewerProfile) }
	serveTestReviewerProfile(t, service, profile, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		if m.AuthorizeText != profile().TextEnabled || len(m.Attachments) != 1 || m.Attachments[0].Kind != "classification_report" {
			t.Error("预审应按当前审核档案决定是否授权文本处理")
		}
		var out reviewerReply
		if m.AuthorizeText && calls.Add(1) == 1 {
			out.Mode = "partial"
			out.Checks = []filingcontract.Result{{RuleID: "seals", Status: "manual", Message: "未收到可核实的签章结论"}}
			out.Coverage = &filingcontract.Coverage{Status: "partial", RuleExecutions: []filingcontract.RuleExecution{
				{RuleID: "seals", Status: "execution_failed"},
			}}
		}
		writeTestResult(w, m, out)
	})
	local := assertQueuedResult(t, service, id, "local_rules")
	selected.Store(reviewerProfile{Revision: "test", Profile: "deepseek-high", TextEnabled: true, ImagesEnabled: false})
	if _, err := service.reviewer.inspect(t.Context()); err != nil {
		t.Fatal(err)
	}
	previous, err := service.Get(t.Context(), id, local.ID)
	if err != nil || !previous.Stale {
		t.Fatalf("启用 DeepSeek 后仍复用了原本地结果: %v", err)
	}
	fallback := assertQueuedResult(t, service, id, "deepseek")
	if fallback.Failure != "" || fallback.Fallback == "" || fallback.ID == local.ID ||
		calls.Load() != 1 || fallback.Coverage == nil ||
		!slices.ContainsFunc(fallback.Coverage.RuleExecutions, func(receipt filingcontract.RuleExecution) bool {
			return receipt.RuleID == "seals" && receipt.Status == "execution_failed"
		}) || slices.ContainsFunc(fallback.Checks, func(check filingcontract.Result) bool {
		return check.RuleID == "seals" && check.Status == "fail"
	}) || fallback.StageDurationsMS["fallback"] != 0 {
		t.Fatalf("模型失败应登记签章规则技术缺项，不运行本地缺陷兜底：%+v", fallback)
	}

	finished := assertQueuedResult(t, service, id, "deepseek")
	same, err := service.Get(t.Context(), id, "")
	if err != nil || same.ID != finished.ID || same.Fallback != "" || calls.Load() != 2 {
		t.Fatalf("最新批次未保留独立的模型结果: %v", err)
	}
	history, err := service.Get(t.Context(), id, fallback.ID)
	if err != nil || history.Fallback != fallback.Fallback || history.Source != "deepseek" {
		t.Fatalf("新审核覆盖了失败回退批次: %v", err)
	}
	selected.Store(reviewerProfile{Revision: "test", Profile: "deepseek-max", TextEnabled: true, ImagesEnabled: false})
	current := assertQueuedResult(t, service, id, "deepseek")
	prior, err := service.Get(t.Context(), id, finished.ID)
	if err != nil || !prior.Stale || current.Stale || calls.Load() != 3 {
		t.Fatal("思考参数变化没有更新结论")
	}
}

// assertQueuedResult 用途 通过真实队列发起并读取一次已完成的预审。
// 参数 t、service、id、source 分别为测试、任务服务、备案和期望来源。
// 返回值 已持久化的完成任务。
func assertQueuedResult(t *testing.T, service *Service, id, source string) Job {
	t.Helper()
	var job Job
	var err error
	if source == "local_rules" {
		job, err = service.Start(t.Context(), id)
	} else {
		job, err = startAuthorized(t, service, id)
	}
	if err != nil || job.Status != "queued" {
		t.Fatalf("应排队处理得到 %s，错误 %v", job.Status, err)
	}
	if err := service.runOne(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	complete, err := service.Get(t.Context(), id, job.ID)
	if err != nil || complete.Status != "succeeded" || complete.Source != source || len(complete.Checks) != len(filingcontract.Rules()) {
		t.Fatalf("预期 succeeded/%s，得到 %s/%s，错误 %v", source, complete.Status, complete.Source, err)
	}
	return complete
}
