package filingaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestQualityAcrossWindowLimit 用途 检查跨窗去重后所有独立事实均可进入发布，失败窗口有原件范围。
// 参数 t 为模拟跨对象质量核对的测试上下文。
// 返回值 无，后续窗口丢失、数量或出处异常时失败。
func TestQualityAcrossWindowLimit(t *testing.T) {
	results := make([]qualityCallResult, 3)
	for i := range 124 {
		ref := Evidence{AttachmentID: fmt.Sprint(i / 62), FileName: "同名报告.docx", Location: fmt.Sprintf("第 %d 段", i%62+1), Quote: "按排"}
		finding := QualityFinding{Category: "text", Type: "typo", Severity: "review", Wrong: "按排", Correct: "安排", Message: "疑似错字", Evidence: []Evidence{ref}}
		results[i%3].findings = append(results[i%3].findings, finding, finding)
	}
	windows := make([]qualityWindow, len(results))
	review, err := collectQualityWindows(windows, results, nil)
	if err != nil || review.Status != "complete" || len(review.Findings) != 124 || review.Dropped != 0 {
		t.Fatalf("合并应保留 124 条独立意见，实际 %d，状态 %s，错误 %v", len(review.Findings), review.Status, err)
	}
	if review.Findings[123].ConclusionID() != results[2].findings[len(results[2].findings)-1].ConclusionID() {
		t.Fatal("最后一项出处或顺序丢失")
	}
}

// TestCatalogUnavailableBeforeInference 用途 验证目录拒绝不会计为推理或泄漏输入，仍能结算本次预留。
// 参数 t 为本地模拟传输及预算的测试上下文。
// 返回值 无，没有目录诊断或发送了推理时失败。
func TestCatalogUnavailableBeforeInference(t *testing.T) {
	d := newDeepSeek(defaultDeepSeekConfig(), "credential-fixture")
	d.client.Transport = catalogTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "GET" {
			t.Fatal("不应发出推理请求")
		}
		return catalogResponse(403, "private-payload"), nil
	})
	var events int
	ctx := WithModelRequestGate(t.Context(), func(context.Context, int64) error { return nil })
	ctx = WithUsageObserver(ctx, func(ctx context.Context, u Usage) {
		events++
		raw, _ := json.Marshal(u.Trace)
		if !strings.Contains(string(raw), "catalogFailure") || !strings.Contains(string(raw), "forbidden") ||
			!strings.Contains(string(raw), "403") || strings.Contains(string(raw), "private") || u.Content != nil ||
			u.HTTPStatus != 0 || u.Trace.RequestSentUnixMS != 0 || u.Reported {
			t.Errorf("目录诊断不完整或混入推理记录 %s", raw)
		}
		if tokens, ok := ModelRequestReservation(ctx); !ok || tokens == 0 {
			t.Error("缺少可退回的预留")
		}
	})
	_, err := d.complete(ctx, []byte(`{"model":"DeepSeek-V4.1-Flash","messages":[{"role":"user","content":"private-payload"}]}`), nil)
	if err == nil || events != 1 {
		t.Fatalf("目录失败应有独立的安全诊断，实际 %d", events)
	}
}

// TestQualityMissingLocations 用途 验证超长记录和模型失败都列出可复查范围，同时不暴露窗口正文。
// 参数 t 为合成材料测试上下文。
// 返回值 无，定位缺失或技术中断误判完成时失败。
func TestQualityMissingLocations(t *testing.T) {
	cfg := defaultDeepSeekConfig()
	cfg.SemanticQuality = true
	model := newDeepSeek(cfg, "fixture")
	model.client.Transport = catalogTransport(func(req *http.Request) (*http.Response, error) {
		return catalogResponse(403, "private"), nil
	})
	doc := auditFixture(report, "样本.docx", "材料内容", strings.Repeat("超长内容", 1100))
	doc.AttachmentID = "unique-id"
	review, err := model.ReviewQuality(t.Context(), []Document{doc})
	raw, _ := json.Marshal(review)
	if err == nil || review.Status != "partial" || !strings.Contains(string(raw), "unfinishedRanges") ||
		!strings.Contains(string(raw), doc.Lines[0].Location) || !strings.Contains(string(raw), doc.Lines[1].Location) ||
		!strings.Contains(string(raw), "unique-id") || strings.Contains(string(raw), "超长内容") {
		t.Fatalf("待核范围未准确保留 %s", raw)
	}
}
