package precheck

import (
	"testing"

	"grade-business/internal/filingcontract"
)

// TestReviewStagesKeepSkippedVision 用途 验证无图与已核验图像两种批次具有相同五阶段。
// 参数 t 为独立阶段映射测试上下文。
// 返回值 无，顺序、跳过原因或用时不一致时失败。
func TestReviewStagesKeepSkippedVision(t *testing.T) {
	job := Job{Status: "succeeded", StageDurationsMS: map[string]int64{
		"queued": 5, "materials": 55, "deepseek": 400, "deepseek_summary": 12,
	}}
	nodes := reviewStages(job, true, 0, 0)
	if len(nodes) != 5 || nodes[3].Stage != "deepseek_vision" || nodes[3].Status != "skipped" ||
		nodes[3].DurationMS == nil || *nodes[3].DurationMS != 0 || nodes[3].Reason != "无图像（已跳过）" {
		t.Fatalf("无图材料应保留明确的跳过节点：%+v", nodes)
	}
	nodes = reviewStages(job, false, 0, 0)
	if nodes[3].Reason != "视觉核验未开启" {
		t.Fatalf("未开启视觉要有独立原因：%+v", nodes[3])
	}
	nodes = reviewStages(job, true, 0, 0, "当前未配置支持图像识别的视觉模型（DEEPSEEK_VISION_MODEL 未设置）")
	if nodes[3].Reason != "当前未配置支持图像识别的视觉模型（DEEPSEEK_VISION_MODEL 未设置）" {
		t.Fatalf("视觉模型缺失原因未传递：%+v", nodes[3])
	}
	nodes = reviewStages(job, true, 1, 80)
	if nodes[3].Status != "completed" || nodes[3].ImageCount != 1 || *nodes[3].DurationMS != 80 {
		t.Fatalf("图片实际核验量及耗时未登记：%+v", nodes[3])
	}
}

// TestReviewStagesPDFVisualTasksIntegrated 用途 验证 PDF 图像由解析器执行后不再显示为无图跳过。
// 参数 t 为独立阶段映射测试上下文。
// 返回值 无，跳过原因未改为解析执行或仍显示无图时失败。
func TestReviewStagesPDFVisualTasksIntegrated(t *testing.T) {
	job := Job{Status: "succeeded", StageDurationsMS: map[string]int64{
		"queued": 5, "materials": 55, "deepseek": 400, "deepseek_summary": 12,
	}, Coverage: &filingcontract.Coverage{PDFParses: []filingcontract.PDFParseStatus{
		{AttachmentID: "form", Status: "parsed", VisualTasks: 13, VisualDone: 13, VisualPages: 13},
		{AttachmentID: "report", Status: "parsed", VisualTasks: 15, VisualDone: 15, VisualPages: 8},
	}}}
	nodes := reviewStages(job, true, 0, 0)
	if nodes[3].Status != "skipped" || nodes[3].Reason != "PDF 图像已随材料读取执行" {
		t.Fatalf("PDF 解析视觉结果未反映到图像节点：%+v", nodes[3])
	}
	job.Coverage.PDFParses[0].VisualDone = 0
	job.Coverage.PDFParses[1].VisualDone = 0
	nodes = reviewStages(job, true, 0, 0)
	if nodes[3].Reason != "PDF 视觉任务未完成" {
		t.Fatalf("有视觉任务但无成功结果时应提示未完成：%+v", nodes[3])
	}
	for i := range job.Coverage.PDFParses {
		job.Coverage.PDFParses[i].VisualTasks = 0
	}
	nodes = reviewStages(job, true, 0, 0)
	if nodes[3].Reason != "PDF 已解析，视觉任务统计未记录" {
		t.Fatalf("旧回执应提示统计未记录，而不是无图：%+v", nodes[3])
	}
	job.Coverage = nil
	nodes = reviewStages(job, true, 0, 0)
	if nodes[3].Reason != "无图像（已跳过）" {
		t.Fatalf("没有 PDF 回执时仍应显示无图：%+v", nodes[3])
	}
}
