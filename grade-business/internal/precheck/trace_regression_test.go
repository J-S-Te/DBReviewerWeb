package precheck

import (
	"net/http"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestTracePartialQualityRetained 用途 在有失败窗口时确认有效质量意见经 HTTP 和数据库仍保留。
// 参数 t 为隔离测试上下文。
// 返回值 无，缺少已核验的正文意见时失败。
func TestTracePartialQualityRetained(t *testing.T) {
	service, filing := newTestBatch(t)
	serveTestReviewer(t, service, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		out := reviewerReply{Mode: "partial"}
		out.Coverage = &filingcontract.Coverage{Status: "partial", Quality: &filingcontract.QualityReview{Status: "partial", Findings: []filingcontract.QualityFinding{{Message: "正文错字"}}}}
		writeTestResult(w, m, out)
	})
	result := assertQueuedResult(t, service, filing, "deepseek").Coverage
	if result == nil || result.Quality == nil || result.Quality.Status != "partial" || len(result.Quality.Findings) != 1 {
		t.Error("未保留部分窗口质量结果")
	}
}

// TestTraceVisionReasonUsesTechnicalDiagnostic 用途 确认图像核验节点使用技术状态而不是审阅意见。
// 参数 t 为测试环境。
// 返回值 无。
func TestTraceVisionReasonUsesTechnicalDiagnostic(t *testing.T) {
	job := Job{Status: "succeeded", Coverage: &filingcontract.Coverage{Gaps: []filingcontract.CoverageGap{{
		Kind: filingcontract.GapKindVisualUnverified, Reason: "请核对图中的平台名称、保护等级和备案编号。",
	}}}}
	const missingModel = "未配置视觉模型"
	nodes := reviewStages(job, false, 0, 0, visionStageDiagnostic(job.Coverage, missingModel))
	if nodes[3].Status != "skipped" || nodes[3].Reason != missingModel {
		t.Fatalf("应显示实际配置原因：%+v", nodes[3])
	}
	job.Coverage.VisionSkipReason = "图像已定位，本批未授权外发目标图"
	nodes = reviewStages(job, true, 0, 0, visionStageDiagnostic(job.Coverage, ""))
	if nodes[3].Reason != job.Coverage.VisionSkipReason {
		t.Fatalf("应显示批次授权状态：%+v", nodes[3])
	}
}
