package precheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"grade-business/internal/filingcontract"
)

// newTestBatch 用途 用隔离业务表和带摘要的原件清单建立可通过 HTTP 领取的审核批次。
// 参数 t 提供当前用例专属的 PostgreSQL 模式。
// 返回值 未连接服务的预审实例及数据库生成的备案编号。
func newTestBatch(t *testing.T) (*Service, string) {
	t.Helper()
	service := New(isolatedPool(t), testSnapshot)
	return service, newCheckpointFiling(t, service, "AI-TEST-001")
}

// newCheckpointFiling 用途 登记同一测试模式下具有独立业务身份的备案。
// 参数 t 为测试上下文，service 为隔离平台实例，number 为测试备案编号。
// 返回值 与合成清单具有相同材料版本的业务主键。
func newCheckpointFiling(t *testing.T, service *Service, number string) string {
	t.Helper()
	var filing string
	err := service.pool.QueryRow(t.Context(), `INSERT INTO business_cases
        (kind,number,system_name,organization_name,assessment_org,level,material_revision)
        VALUES('filing',$1,'测试系统','测试单位','测试机构','2',1) RETURNING id::text`, number).Scan(&filing)
	if err != nil {
		t.Fatal(err)
	}
	return filing
}

type checkpointAssessorProbe struct {
	receipts      sync.Map
	calls         atomic.Int32
	stopAfterSave chan context.CancelFunc
	changeUnit    atomic.Bool
	changed       atomic.Bool
}

// serveCheckpointReviewer 用途 由受控审核端按平台发来的续审标识存取回执，仅在新增观察时回传用量。
// 参数 t 为测试上下文，service 为具备真实队列和用量存储的预审服务。
// 返回值 可触发关停及名录变更的测试审核服务状态。
func serveCheckpointReviewer(t *testing.T, service *Service) *checkpointAssessorProbe {
	t.Helper()
	probe := &checkpointAssessorProbe{stopAfterSave: make(chan context.CancelFunc, 1)}
	service.WithUnitSource(func(context.Context, string) (filingcontract.Unit, error) {
		name := "合成单位甲"
		if probe.changed.Load() {
			name = "合成单位乙"
		}
		return filingcontract.Unit{Name: name}, nil
	})
	serveTestReviewer(t, service, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		if r.URL.Path != "/v1/audits" || !m.AuthorizeText || len(m.Attachments) != 1 || len(m.ResumeKey) != 64 {
			t.Error("审核服务未收到授权、原件或稳定的续审标识")
			w.WriteHeader(400)
			return
		}
		id := m.Attachments[0].ID
		item, hit := probe.receipts.LoadOrStore(m.ResumeKey, id)
		out := reviewerReply{}
		out.Checks = []filingcontract.Result{{RuleID: "object_number", Status: "manual", Message: item.(string)}}
		if !hit {
			probe.calls.Add(1)
			stages := []string{filingcontract.ReviewingMaterials}
			if m.AuthorizeImages {
				stages = []string{filingcontract.ComparingMaterials, filingcontract.ObservingImages}
			}
			for _, stage := range stages {
				usage := filingcontract.Usage{Model: "DeepSeek-V4.1-Flash", Stage: stage,
					Outcome: "success", Reported: true, CacheReported: true, PromptTokens: 420,
					CacheHitTokens: 100, CacheMissTokens: 320, CompletionTokens: 140, ReasoningTokens: 50,
					DurationMS: 124, HTTPStatus: 200, FinishReason: "stop", Validation: "valid", ReasoningEffort: "low"}
				if err := json.NewEncoder(w).Encode(reviewerEvent{Version: 1, Type: "usage", Usage: &usage}); err != nil {
					t.Error(err)
					return
				}
				out.Usage = append(out.Usage, usage)
			}
			out.Calls = len(out.Usage)
		}
		items := []filingcontract.MaterialReview{{AttachmentID: id, FileName: "合成备案表.docx", Status: "reviewed"}}
		sendTestProgress(t, service, id, w, filingcontract.ReviewingMaterials, items, 1)
		if !hit {
			select {
			case stop := <-probe.stopAfterSave:
				stop()
				return
			default:
			}
			if probe.changeUnit.Swap(false) {
				probe.changed.Store(true)
			}
		}
		writeTestResult(w, m, out)
	})
	return probe
}

// TestPrecheckAIStoreIntegration 用途 验证同案复用、旧批次可查、显式重审和付费用量持久化。
// 参数 t 提供隔离的 PostgreSQL 模式和合成备案。
// 返回值 无。
func TestPrecheckAIStoreIntegration(t *testing.T) {
	service, filing := newTestBatch(t)
	pool := service.pool
	other := newCheckpointFiling(t, service, "AI-TEST-002")
	model := serveCheckpointReviewer(t, service)
	run := func(ctx context.Context, id string, force bool) Job {
		job, err := service.startWithAuthorization(ctx, id, force, "test-actor")
		if err != nil {
			t.Fatal(err)
		}
		if err := service.runOne(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		job, err = service.Get(t.Context(), id, job.ID)
		if err != nil || job.Stale || job.Status != "succeeded" || job.Source != "deepseek" ||
			len(job.Checks) != len(filingcontract.Rules()) || job.Checks[0].Message != id {
			t.Fatalf("工作进程写入的结论不正确，状态=%s，原因=%s，错误=%v", job.Status, job.Failure, err)
		}
		return job
	}
	first := run(t.Context(), filing, false)
	repeated := run(t.Context(), filing, false)
	if model.calls.Load() != 1 || repeated.ID == first.ID || !reflect.DeepEqual(first.Checks, repeated.Checks) {
		t.Fatal("重复发起应复用已核验结论并保留独立批次")
	}
	archived, err := service.Get(t.Context(), filing, first.ID)
	if err != nil || !reflect.DeepEqual(archived.StageDurationsMS, first.StageDurationsMS) {
		t.Fatalf("历史批次应保留阶段耗时，错误=%v", err)
	}
	if _, err := service.Get(t.Context(), other, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("其他备案不应读到同案缓存或批次，错误=%v", err)
	}
	run(t.Context(), other, false)
	forced := run(t.Context(), filing, true)
	var records int
	var allOutput int64
	err = pool.QueryRow(t.Context(), `SELECT count(*),sum(completion_tokens)
        FROM filing_precheck_ai_usage WHERE usage_reported AND cache_reported`).Scan(&records, &allOutput)
	if err != nil || model.calls.Load() != 3 || records != 3 || allOutput != 420 {
		t.Fatalf("只应记录真实请求并按备案隔离，调用 %d，记录 %d，输出 %d，错误 %v", model.calls.Load(), records, allOutput, err)
	}
	err = pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_precheck_ai_usage
        WHERE job_id=$1 AND stage='deepseek' AND reasoning_tokens=50 AND duration_ms=124 AND http_status=200
        AND finish_reason='stop' AND validation_status='valid' AND reasoning_effort='low'`, forced.ID).Scan(&records)
	if err != nil || records != 1 {
		t.Fatalf("强制重审的新调用应单独计量，记录 %d，错误 %v", records, err)
	}
	followup := run(filingcontract.WithTargetImageAuthorization(t.Context()), filing, true)
	err = pool.QueryRow(t.Context(), `SELECT count(DISTINCT stage) FROM filing_precheck_ai_usage
        WHERE job_id=$1 AND stage IN ('deepseek_compare','deepseek_vision')`, followup.ID).Scan(&records)
	if err != nil || records != 2 {
		t.Fatalf("续审和视觉核验都应独立计量，记录=%d，错误=%v", records, err)
	}
	resumeAfterWorkerStop(t, service, model, filing)
	assertDirectoryChange(t, service, model, filing)
}

// assertDirectoryChange 用途 验证审核期间名录发生变化时拦截旧结论。
// 参数 t、service、model、filing 为隔离测试、预审服务、可变名录的模拟审核端和备案。
// 返回值 无，变化后的名录仍被当成有效结论时失败。
func assertDirectoryChange(t *testing.T, service *Service, model *checkpointAssessorProbe, filing string) {
	t.Helper()
	job, err := service.startWithAuthorization(t.Context(), filing, true, "test-actor")
	if err != nil {
		t.Fatal(err)
	}
	model.changeUnit.Store(true)
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	result, err := service.Get(t.Context(), filing, job.ID)
	if err != nil || !result.Stale || result.Status != "failed" || result.Failure == "" || result.InitialReview != nil ||
		len(result.Checks) != 0 || result.AuthorizedBy != "test-actor" {
		t.Fatalf("名录变化必须阻止发布旧批次，状态=%s，过期=%v，错误=%v", result.Status, result.Stale, err)
	}
}

// resumeAfterWorkerStop 用途 验证强制重审任务换领后只继续缺失步骤。
// 参数 t、service、model、filing 为测试环境、队列服务、受控审核端和备案标识。
// 返回值 无，未主动移交或同一回执产生重复用量时失败。
func resumeAfterWorkerStop(t *testing.T, service *Service, model *checkpointAssessorProbe, filing string) {
	t.Helper()
	job, err := service.startWithAuthorization(t.Context(), filing, true, "test-actor")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	model.stopAfterSave <- cancel
	if err := service.runOne(ctx, filing); !errors.Is(err, context.Canceled) {
		t.Fatalf("第一个工人应在保存检查点后退出，错误=%v", err)
	}
	result, err := service.Get(t.Context(), filing, job.ID)
	if err != nil || result.Status != "running" || result.ResumeWaitStartedAt == nil {
		t.Fatalf("中断任务应保持等待恢复，状态=%s，错误=%v", result.Status, err)
	}
	calls := model.calls.Load()
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	result, err = service.Get(t.Context(), filing, job.ID)
	if err != nil || result.Status != "succeeded" || calls != model.calls.Load() {
		t.Fatalf("重新领取应复用同任务已保存的结论，状态=%s，错误=%v，新增调用 %d", result.Status, err, model.calls.Load()-calls)
	}
	var n int
	err = service.pool.QueryRow(t.Context(), "SELECT count(*) FROM filing_precheck_ai_usage WHERE job_id=$1", job.ID).Scan(&n)
	if err != nil || n != 1 {
		t.Fatalf("换领不得重复计量已落库的用量，次数=%d，错误=%v", n, err)
	}
}

// TestPrecheckRejectsInvalidForce 用途 验证明示重审只接受唯一的布尔值。
// 参数 t 提供 HTTP 路由测试上下文。
// 返回值 无。
func TestPrecheckRejectsInvalidForce(t *testing.T) {
	mux := http.NewServeMux()
	New(nil, nil).Register(mux)
	for _, query := range []string{"?force=", "?force=1", "?force=false&force=true"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/filings/fixture/prechecks"+query, nil))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("非法重审参数 %q 得到状态 %d", query, response.Code)
		}
	}
}

// TestForcePrecheckClaimConflict 用途 验证普通任务可在领取前升级为强制，但运行后返回冲突。
// 参数 t 提供隔离 PostgreSQL 与 HTTP 路由。
// 返回值 无。
func TestForcePrecheckClaimConflict(t *testing.T) {
	pool := isolatedPool(t)
	service := New(pool, func(context.Context, string) (Snapshot, error) { return Snapshot{Revision: 1}, nil })
	const queued = "00000000-0000-4000-8000-100000000001"
	const running = "00000000-0000-4000-8000-100000000002"
	first, err := startAuthorized(t, service, queued)
	if err != nil {
		t.Fatal(err)
	}
	same, err := service.startWithAuthorization(t.Context(), queued, true, "test-actor")
	if err != nil || same.ID != first.ID {
		t.Fatalf("排队中的任务应原子提升优先复算设置：%+v，%v", same, err)
	}
	var force bool
	if err := pool.QueryRow(t.Context(), `SELECT force_ai FROM filing_prechecks WHERE id=$1`, first.ID).Scan(&force); err != nil || !force {
		t.Fatalf("已排队任务未被标记强制重审：%v", err)
	}
	active, err := startAuthorized(t, service, running)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_prechecks
		SET status='running',lease_until=now()+interval '1 minute' WHERE id=$1`, active.ID); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	service.Register(mux)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/filings/"+running+"/prechecks?force=true", nil)
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("普通任务已领取时显式重审应返回冲突，实际 %d", response.Code)
	}
}

type checkpointTimeoutProbe struct {
	timeouts []bool
	calls    atomic.Int32
	claims   atomic.Int32
	keys     sync.Map
}

// newTimeoutBatch 用途 为超时与补审准备用于区分模型证据和受信名录差异的两份附件。
// 参数 t 为需要隔离数据库的测试上下文。
// 返回值 真实平台预审队列和随机备案编号。
func newTimeoutBatch(t *testing.T) (*Service, string) {
	t.Helper()
	service, filing := newTestBatch(t)
	service.source = func(ctx context.Context, id string) (Snapshot, error) {
		snapshot, err := testSnapshot(ctx, id)
		digest := snapshot.Materials[0].Digest
		snapshot.Materials = []Material{
			{ID: "form", Kind: "filing_form", FileName: "备案表.docx", Digest: digest},
			{ID: "report", Kind: "classification_report", FileName: "定级报告.docx", Digest: digest},
		}
		return snapshot, err
	}
	service.WithUnitSource(func(context.Context, string) (filingcontract.Unit, error) {
		return filingcontract.Unit{Code: "91330000000000000B"}, nil
	})
	return service, filing
}

// checkpointEvidence 用途 构造独立服务已核验的名录差异与模型取证结果。
// 参数 verified 为本次累计完成取证的规则数。
// 返回值 带原件引文和段号的确定性及模型回执。
func checkpointEvidence(verified int) []filingcontract.Result {
	checks := []filingcontract.Result{{RuleID: filingcontract.UnitInformationRuleID, Status: "fail",
		Message: "名录与备案表代码不同", Evidence: []filingcontract.Evidence{{
			AttachmentID: "form", FileName: "备案表.docx", Location: "第 1 段", Quote: "统一社会信用代码：91330000000000000A",
		}},
	}}
	rows := []struct{ id, text string }{
		{"assets", "机房内设两台业务交换机"},
		{"business_description", "系统提供单位内部档案查询"},
		{"carried_data", "业务数据库保存档案目录"},
	}
	for i, line := range rows[:verified] {
		checks = append(checks, filingcontract.Result{RuleID: line.id, Status: "pass", Message: line.text,
			Evidence: []filingcontract.Evidence{{AttachmentID: "report", FileName: "定级报告.docx",
				Location: fmt.Sprintf("第 %d 段", i+2), Quote: line.text}}})
	}
	return checks
}

// checkpointTimeoutService 用途 模拟独立服务按本轮实际新增结果发出超时和已保存进度标记。
// 参数 t 为隔离数据库测试，model 持有服务端的模拟检查点与各轮结果。
// 返回值 接收 HTTP 回执的真实预审服务及备案标识。
func checkpointTimeoutService(t *testing.T, model *checkpointTimeoutProbe) (*Service, string) {
	t.Helper()
	service, filing := newTimeoutBatch(t)
	serveTestReviewer(t, service, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		key, _ := model.keys.LoadOrStore(filing, m.ResumeKey)
		if len(m.ResumeKey) != 64 || key != m.ResumeKey || !m.AuthorizeText || len(m.Attachments) != 2 ||
			m.Unit == nil || m.Unit.Code != "91330000000000000B" {
			t.Error("续审必须保留原备案、附件、受信名录和检查点标识")
		}
		index := int(model.claims.Add(1)) - 1
		var out reviewerReply
		if index < len(model.timeouts) {
			out.Mode, out.TimedOut, out.Retryable = "partial", true, true
			out.SavedProgress = model.timeouts[index]
			if out.SavedProgress {
				model.calls.Add(1)
			}
			out.Coverage = &filingcontract.Coverage{Status: "partial", Gaps: []filingcontract.CoverageGap{
				{Kind: filingcontract.GapKindModelIncomplete, Reason: "终审超时"},
			}}
		}
		out.Checks = checkpointEvidence(int(model.calls.Load()))
		sendTestProgress(t, service, filing, w, filingcontract.ReviewingMaterials, nil, len(m.Attachments))
		writeTestResult(w, m, out)
	})
	return service, filing
}

// TestCheckpointTimeoutRetriesUntilSuccess 用途 验证新增核验结果重置超时退避，且同批次可继续超过队列尝试次数。
// 参数 t 提供隔离 PostgreSQL 与合成材料。
// 返回值 无。
func TestCheckpointTimeoutRetriesUntilSuccess(t *testing.T) {
	model := &checkpointTimeoutProbe{timeouts: []bool{false, false, true, false, false, true, true}}
	service, filing := checkpointTimeoutService(t, model)
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	for i, delay := range []float64{15, 30, 15, 30, 60, 15, 15} {
		if err := service.runOne(t.Context(), filing); err != nil {
			t.Fatal(err)
		}
		assertCheckpointResumeWait(t, service, filing, job.ID, i+1, delay)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	result, err := service.Get(t.Context(), filing, job.ID)
	if err != nil || result.Status != "succeeded" || result.Source != "deepseek" ||
		result.Fallback != "" || model.calls.Load() != 3 || int(model.claims.Load()) <= maxPrecheckAttempts || len(result.Checks) == 0 {
		t.Fatalf("恢复后应复用已核验项并在原批次写入 AI 结果：%+v，%v", result, err)
	}
}

// TestCheckpointTimeoutWithoutProgressPublishesPartial 用途 验证连续三次无新增规则后原批次收口并发布合并证据。
// 参数 t 提供隔离 PostgreSQL、合成原件和模型替身。
// 返回值 无。
func TestCheckpointTimeoutWithoutProgressPublishesPartial(t *testing.T) {
	model := &checkpointTimeoutProbe{timeouts: []bool{true, false, false, false}}
	service, filing := checkpointTimeoutService(t, model)
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := service.runOne(t.Context(), filing); err != nil {
			t.Fatal(err)
		}
		assertCheckpointResumeWait(t, service, filing, job.ID, i+1, 0)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	result, err := service.Get(t.Context(), filing, job.ID)
	if err != nil || result.ID != job.ID || result.Status != "succeeded" || result.FinishedAt == nil ||
		result.ResumeWaitStartedAt != nil || result.Source != "deepseek" || result.Fallback == "" ||
		result.Coverage == nil || result.Coverage.Status != "partial" || len(result.Coverage.Gaps) == 0 {
		t.Fatalf("第三次无新增规则应结束原批次并发布部分核验结果：%+v，%v", result, err)
	}
	assertTimeoutPublishedEvidence(t, result)
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	if model.claims.Load() != 4 {
		t.Fatalf("已发布部分结论的批次又被续领，共 %d 次", model.claims.Load())
	}
}

// TestCheckpointDeadlineCountsAsModelTimeout 用途 验证服务报告批次截止时仍按模型超时退避。
// 参数 t 为真实隔离队列与超时回执的测试上下文。
// 返回值 无，模型超时挤占技术失败次数时失败。
func TestCheckpointDeadlineCountsAsModelTimeout(t *testing.T) {
	service, filing := checkpointTimeoutService(t, &checkpointTimeoutProbe{timeouts: []bool{false}})
	job, err := startAuthorized(t, service, filing)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	assertCheckpointResumeWait(t, service, filing, job.ID, 1, 15)
	var streak int
	err = service.pool.QueryRow(t.Context(), "SELECT ai_timeouts_without_progress FROM filing_prechecks WHERE id=$1", job.ID).Scan(&streak)
	if err != nil || streak != 1 {
		t.Fatalf("截止时间到达应计入无进展超时，次数=%d，错误=%v", streak, err)
	}
}

// TestCheckpointVisualProgressSurvivesRestart 用途 验证图像出现完整新观察后只重置一次超时计数。
// 参数 t 为隔离数据库、合成原件和模拟服务提供测试上下文。
// 返回值 无，换领丢失图像授权、续审标识或退避计数时失败。
func TestCheckpointVisualProgressSurvivesRestart(t *testing.T) {
	service, filing := newTestBatch(t)
	ctx := filingcontract.WithTargetImageAuthorization(t.Context())
	var keys sync.Map
	var id string
	// 第三轮首次拿到完整图像观察，重启后同一观察仍可读但不再算新增。
	for index, delay := range []float64{15, 30, 15, 30, 60, 0} {
		worker := New(service.pool, testSnapshot)
		serveTestReviewer(t, worker, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
			key, _ := keys.LoadOrStore(filing, m.ResumeKey)
			if len(m.ResumeKey) != 64 || key != m.ResumeKey || !m.AuthorizeImages {
				t.Error("进程重启后应保留续审标识和图像授权")
			}
			ref := filingcontract.Evidence{AttachmentID: filing, Kind: "image_location", Quote: "机房"}
			status := "partial"
			if index >= 2 {
				ref.Kind, ref.Quote = "image", "机房内可见两台业务交换机"
				status = "observed"
			}
			out := reviewerReply{Mode: "partial", TimedOut: true, Retryable: true, SavedProgress: index == 2}
			out.Checks = []filingcontract.Result{{RuleID: "assets", Status: "manual", Message: "图像观察",
				TopologyStatus: status, Evidence: []filingcontract.Evidence{ref}}}
			out.Coverage = &filingcontract.Coverage{Status: "partial", Gaps: []filingcontract.CoverageGap{
				{Kind: filingcontract.GapKindModelIncomplete, Reason: "跨章比对未完成"},
			}}
			writeTestResult(w, m, out)
		})
		if index == 0 {
			job, err := worker.startWithAuthorization(ctx, filing, false, "test-actor")
			if err != nil {
				t.Fatal(err)
			}
			id = job.ID
		}

		if err := worker.runOne(t.Context(), filing); err != nil {
			t.Fatal(err)
		}
		if delay > 0 {
			assertCheckpointResumeWait(t, worker, filing, id, index+1, delay)
			continue
		}
		result, err := worker.Get(t.Context(), filing, id)
		if err != nil || result.Status != "succeeded" || result.Source != "deepseek" ||
			result.Coverage == nil || result.Coverage.Status != "partial" || len(result.Checks) == 0 ||
			result.Checks[0].TopologyStatus != "observed" || len(result.Checks[0].Evidence) != 1 ||
			result.Checks[0].Evidence[0].Kind != "image" {
			t.Fatalf("三次无进展后应保留已取得的图像观察，状态=%s，错误=%v", result.Status, err)
		}
	}
}

// assertCheckpointResumeWait 用途 核对同批次等待、退避和尝试次数，并推进隔离数据库的等待时钟。
// 参数 t、service、filing、job 为测试、预审服务、备案和批次标识，attempt、expected 为领取序号及预期秒数，零表示只检查等待状态。
// 返回值 无。
func assertCheckpointResumeWait(t *testing.T, service *Service, filing, job string, attempt int, expected float64) {
	t.Helper()
	waiting, err := service.Get(t.Context(), filing, job)
	if err != nil || waiting.Status != "running" || waiting.Stage != "" ||
		waiting.StageStartedAt != nil || waiting.Fallback != errResumeTimedOutReview.Error() {
		t.Fatalf("第 %d 次领取超时应保留原批次等待续审：%+v，%v", attempt, waiting, err)
	}
	if expected > 0 {
		var delay float64
		err = service.pool.QueryRow(t.Context(), `SELECT extract(epoch FROM lease_until-statement_timestamp())
			FROM filing_prechecks WHERE id=$1`, job).Scan(&delay)
		if err != nil || delay < expected-3 || delay > expected {
			t.Fatalf("第 %d 次领取应等待约 %g 秒，实际 %g 秒：%v", attempt, expected, delay, err)
		}
	}
	tag, err := service.pool.Exec(t.Context(), `UPDATE filing_prechecks SET lease_until=now()-interval '1 second'
		WHERE id=$1 AND claim_token IS NULL AND attempt=0 AND lease_until>statement_timestamp()`, job)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("续审应释放领取，保留等待期及崩溃次数：%v", err)
	}
}

// assertTimeoutPublishedEvidence 用途 核对发布结果同时保留已验模型证据与独立的确定性字段发现。
// 参数 t 为测试上下文，result 为从数据库读取的已终结批次。
// 返回值 无。
func assertTimeoutPublishedEvidence(t *testing.T, result Job) {
	t.Helper()
	var verified, local bool
	for _, check := range result.Checks {
		switch check.RuleID {
		case "assets":
			verified = check.Status == "pass" && slices.ContainsFunc(check.Evidence, func(ref filingcontract.Evidence) bool {
				return ref.AttachmentID == "report" && ref.Location == "第 2 段" && ref.Quote == "机房内设两台业务交换机"
			})
		case filingcontract.UnitInformationRuleID:
			local = check.Status == "fail" && slices.ContainsFunc(check.Evidence, func(ref filingcontract.Evidence) bool {
				return ref.AttachmentID == "form" && ref.Location == "第 1 段" &&
					strings.Contains(ref.Quote, "91330000000000000A")
			})
		}
	}
	if !verified || !local {
		t.Fatalf("部分结论应同时保留模型已验项与本地名录差异，实际 %+v", result.Checks)
	}
}
