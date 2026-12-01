package filingaudit

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestDeepSeekSendsBeyondFirstWindow 用途 验证超出原单件预算的正文有独立的审核请求。
// 参数 t 为本地模型替身及合成报告的测试上下文。
// 返回值 无。
func TestDeepSeekSendsBeyondFirstWindow(t *testing.T) {
	const tail = "审核必须看到的末尾字段"
	var tailRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if strings.Contains(string(body), tail) && !strings.Contains(string(body), "fileReviews") {
			tailRequests.Add(1)
		}
		writeBatchCompletion(w, "S1", "固定占位引用")
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	doc := Document{AttachmentID: "report", FileName: "长报告.docx", Kind: report}
	for index := range 75 {
		doc.Lines = append(doc.Lines, Line{fmt.Sprintf("第 %d 段", index+1), strings.Repeat("测试正文", 60)})
	}
	doc.Lines = append(doc.Lines, Line{"第 76 段", tail})
	if _, err := model.AssessBatch(t.Context(), []Document{doc}, Unit{}, nil); err != nil {
		t.Fatal(err)
	}
	if tailRequests.Load() != 1 {
		t.Fatalf("末尾字段未被准确送审，包含末尾字段的请求数为 %d", tailRequests.Load())
	}
}

// TestUnreadableSupplementKeepsOtherMaterialsInSummary 用途 验证局部缺件后仍汇总已审原件。
// 参数 t 为两份可读材料、损坏附件及本地模型接口的测试上下文。
// 返回值 无。
func TestUnreadableSupplementKeepsOtherMaterialsInSummary(t *testing.T) {
	const common = "已有可核对的备案对象"
	var summaries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if strings.Contains(string(body), "fileReviews") {
			summaries.Add(1)
		}
		writeBatchCompletion(w, "S1", common)
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	result, err := model.AssessBatch(t.Context(), []Document{
		auditFixture(form, "备案表.docx", common), auditFixture(report, "定级报告.docx", common),
		{AttachmentID: "extra", FileName: "损坏补充材料.docx", Kind: "supporting"},
	}, Unit{}, nil)
	if !errors.Is(err, ErrNoEvidence) || summaries.Load() != 1 || len(result.Checks) != 11 ||
		result.Coverage == nil || result.Coverage.Status != "partial" {
		t.Fatalf("损坏附件影响了可审核材料的汇总：汇总 %d 次，结果 %d，错误 %v",
			summaries.Load(), len(result.Checks), err)
	}
}

// TestAuditVisualPagesIncludeAnchors 用途 验证扫描页和正文签章锚点被优先选取。
// 参数 t 为 PDF 原文位置测试上下文。
// 返回值 无。
func TestAuditVisualPagesIncludeAnchors(t *testing.T) {
	pages := AuditVisualPages([]Line{
		{"第 1 页", "正文"}, {"第 4 页", ""},
		{"第 7 页", "主管人员签字"}, {"第 7 页", "备案单位盖章"},
	})
	if !slices.Equal(pages, []int{4, 7}) {
		t.Fatalf("优先页选择错误：%v", pages)
	}
}

// TestSummaryReceivesCrossMaterialAnchors 用途 确认单件模型遗漏引用时汇总仍可核对关键字段。
// 参数 t 为两份已送审但未返回字段引文的合成材料。
// 返回值 无。
func TestSummaryReceivesCrossMaterialAnchors(t *testing.T) {
	_, sources := summarySources([]reviewedDocument{
		{doc: auditFixture(form, "备案表.docx", "定级时间：2026年9月18日", "内部说明不进入汇总")},
		{doc: auditFixture(report, "定级报告.docx", "定级日期：2026-09-19")},
	})
	if len(sources) != 2 || sources[0].Prompt.Text != "定级时间：2026年9月18日" ||
		sources[1].Prompt.Text != "定级日期：2026-09-19" {
		t.Fatalf("关键字段或收敛范围不正确：%+v", sources)
	}
}
