package precheck

import (
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestIncompleteReviewReclaimsSameBatch 用途 验证技术缺项续审、累计预算和补查未成功时的终态。
// 参数 t 提供隔离数据库和合成预审资料。
// 返回值 无。
func TestIncompleteReviewReclaimsSameBatch(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		retryable bool
		until     int
		claims    int
		message   string
	}{
		{"缺项后恢复", true, 1, 2, ""},
		{"持续缺项", true, 10, maxPrecheckAttempts, "自动补审"},
		{"累计终审预算耗尽", false, 10, 1, "累计时间上限"},
		{"整案请求预算耗尽", false, 10, 1, "整案模型预算"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			service, filing := newTimeoutBatch(t)
			var claims, originalReviews, supplementReviews atomic.Int32
			var recovered sync.Map
			serveTestReviewer(t, service, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
				if len(m.ResumeKey) != 64 || !m.AuthorizeText || len(m.Attachments) != 2 {
					t.Error("补审必须使用本批次原件、授权与固定续审标识")
				}
				claim := int(claims.Add(1))
				if _, hit := recovered.LoadOrStore(m.ResumeKey, true); !hit {
					originalReviews.Add(1)
				}
				supplementReviews.Add(1)
				sendTestProgress(t, service, filing, w, filingcontract.ComparingMaterials, nil, len(m.Attachments))
				out := reviewerReply{}
				out.Checks = checkpointEvidence(1)
				if claim <= scenario.until {
					out.Mode, out.Retryable = "partial", scenario.retryable
					gap := filingcontract.CoverageGap{Kind: filingcontract.GapKindModelIncomplete,
						AttachmentID: "report", Reason: "系统信息缺少有原件引用的结果"}
					if !scenario.retryable {
						gap.Kind, gap.Reason = filingcontract.GapKindBudgetSkipped, scenario.message
					}
					out.Coverage = &filingcontract.Coverage{Status: "partial", Gaps: []filingcontract.CoverageGap{gap}}
				}
				writeTestResult(w, m, out)
			})
			job, err := startAuthorized(t, service, filing)
			if err != nil {
				t.Fatal(err)
			}
			for claim := 1; claim <= scenario.claims; claim++ {
				if err := service.runOne(t.Context(), filing); err != nil {
					t.Fatal(err)
				}
				result, err := service.Get(t.Context(), filing, job.ID)
				if err != nil {
					t.Fatal(err)
				}
				if claim == scenario.claims {
					if result.ID != job.ID || result.Status != "succeeded" || result.FinishedAt == nil ||
						(scenario.message == "" && result.Fallback != "") ||
						!strings.Contains(result.Fallback, scenario.message) {
						t.Fatalf("预审未在本批次正确结案：状态 %s，说明 %q", result.Status, result.Fallback)
					}
					assertTimeoutPublishedEvidence(t, result)
					continue
				}
				if result.Status != "running" || result.ResumeWaitStartedAt == nil ||
					!strings.Contains(result.Fallback, "自动补审") {
					t.Fatalf("技术缺项应保留运行中的原批次：状态 %s，说明 %q", result.Status, result.Fallback)
				}
				advanceIncompleteTestLease(t, service, job.ID, claim)
			}
			if int(claims.Load()) != scenario.claims || int(originalReviews.Load()) != 1 ||
				int(supplementReviews.Load()) != scenario.claims {
				t.Fatalf("应仅补查缺项：领取 %d，独立审查 %d，补审 %d",
					int(claims.Load()), int(originalReviews.Load()), int(supplementReviews.Load()))
			}
		})
	}
}

// advanceIncompleteTestLease 用途 确认补审已移交租约且保留计数，跳过合成批次的退避等待。
// 参数 t、service、job、attempt 为测试、隔离预审服务、批次和应保留的领取次数。
// 返回值 无。
func advanceIncompleteTestLease(t *testing.T, service *Service, job string, attempt int) {
	t.Helper()
	tag, err := service.pool.Exec(t.Context(), `UPDATE filing_prechecks SET lease_until=now()-interval '1 second'
		WHERE id=$1 AND claim_token IS NULL AND attempt=$2 AND lease_until>statement_timestamp()`, job, attempt)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("补审应保留领取次数 %d：%v", attempt, err)
	}
}

// TestMaterialReadTimeoutIsBounded 用途 验证持续材料超时有明确终态，后续领取可在正文恢复后结案。
// 参数 t 提供隔离数据库和模拟材料读取错误。
// 返回值 无。
func TestMaterialReadTimeoutIsBounded(t *testing.T) {
	for _, until := range []int{1, maxPrecheckAttempts} {
		service, filing := newTimeoutBatch(t)
		var reads atomic.Int32
		serveTestReviewer(t, service, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
			if int(reads.Add(1)) <= until {
				http.Error(w, "读取原件超时", http.StatusGatewayTimeout)
				return
			}
			out := reviewerReply{}
			out.Checks = checkpointEvidence(1)
			writeTestResult(w, m, out)
		})
		job, err := startAuthorized(t, service, filing)
		if err != nil {
			t.Fatal(err)
		}
		for claim := 1; claim <= min(until+1, maxPrecheckAttempts); claim++ {
			if err := service.runOne(t.Context(), filing); err != nil {
				t.Fatal(err)
			}
			result, err := service.Get(t.Context(), filing, job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if claim < maxPrecheckAttempts && claim <= until {
				if result.Status != "running" || result.ResumeWaitStartedAt == nil {
					t.Fatalf("可恢复的读取超时应保留同一批次：状态 %s", result.Status)
				}
				advanceIncompleteTestLease(t, service, job.ID, claim)
				continue
			}
			want := "succeeded"
			if until == maxPrecheckAttempts {
				want = "failed"
			}
			if result.Status != want || result.FinishedAt == nil || int(reads.Load()) != claim ||
				(want == "failed" && !strings.Contains(result.Failure, "材料正文")) {
				t.Fatalf("材料超时终态有误：状态 %s，详情 %q", result.Status, result.Failure)
			}
		}
	}
}
