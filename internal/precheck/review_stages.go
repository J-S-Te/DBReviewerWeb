package precheck

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"grade-business/internal/filingcontract"
)

// ReviewStage 是同一备案预审批次的固定流程节点。
type ReviewStage struct {
	Stage            string `json:"stage"`
	Label            string `json:"label"`
	Status           string `json:"status"`
	DurationMS       *int64 `json:"durationMs,omitempty"`
	Reason           string `json:"reason,omitempty"`
	ImageCount       int64  `json:"imageCount,omitempty"`
	FailedImageCount int64  `json:"failedImageCount,omitempty"`
}

var fixedReviewStages = [...]ReviewStage{
	{Stage: "queued", Label: "首次排队"}, {Stage: "materials", Label: "读取材料"},
	{Stage: filingcontract.ReviewingMaterials, Label: "独立审核"},
	{Stage: filingcontract.ObservingImages, Label: "图像核验"},
	{Stage: filingcontract.SummarizingReview, Label: "汇总终审"},
}

// pdfVisualCounts 用途 汇总解析器记录和下发的 PDF 视觉任务数。
// 参数 coverage 为本批覆盖记录。
// 返回值 VLM 任务总数与已完成数；未接入 PDF 或旧回执均为 0。
func pdfVisualCounts(coverage *filingcontract.Coverage) (tasks, done int) {
	if coverage == nil {
		return 0, 0
	}
	for _, parse := range coverage.PDFParses {
		tasks += parse.VisualTasks
		done += parse.VisualDone
	}
	return tasks, done
}

// hasParsedPDF 用途 判断本批是否留下了成功解析的 PDF 回执。
// 参数 coverage 为本批覆盖记录。
// 返回值 至少一份 PDF 已解析时为真。
func hasParsedPDF(coverage *filingcontract.Coverage) bool {
	if coverage == nil {
		return false
	}
	for _, parse := range coverage.PDFParses {
		if parse.Status == "parsed" {
			return true
		}
	}
	return false
}

// reviewStages 用途 将实际任务状态和视觉核验计量投影到恒定的五段流程。
// 参数 job、vision、images、imageDuration 为本批进度、视觉开关、已核图数及实测耗时。
// 返回值 顺序固定的任务阶段。仅对已经结束的未执行节点标记跳过。
func reviewStages(job Job, vision bool, images, imageDuration int64, diagnostics ...string) []ReviewStage {
	nodes := append([]ReviewStage(nil), fixedReviewStages[:]...)
	pdfVisualTasks, pdfVisualDone := pdfVisualCounts(job.Coverage)
	terminal := job.Status == "succeeded" || job.Status == "failed" || job.Status == "cancelled"
	active := job.Stage
	switch active {
	case "local_rules", "fallback", filingcontract.ComparingMaterials:
		active = filingcontract.SummarizingReview
	case "":
		if job.Status == "queued" {
			active = "queued"
		}
	}
	for i := range nodes {
		node := &nodes[i]
		duration, reached := job.StageDurationsMS[node.Stage]
		node.Status = "pending"
		switch {
		case active == node.Stage && !terminal:
			node.Status = "current"
		case node.Stage == filingcontract.ObservingImages:
			switch {
			case images > 0:
				node.Status, node.ImageCount = "completed", images
				node.DurationMS = new(max(duration, imageDuration))
				node.Reason = fmt.Sprintf("已核验 %d 张图像", images)
			case terminal && reached:
				node.Status, node.DurationMS = "completed", &duration
				node.Reason = "图像核验已执行，未获取可确认的识别结果"
			case terminal:
				node.Status, node.DurationMS = "skipped", new(int64(0))
				node.Reason = "无图像（已跳过）"
				if !vision {
					node.Reason = "视觉核验未开启"
				} else if job.Status != "succeeded" {
					node.Reason = "本批任务未执行图像核验"
				}
				if len(diagnostics) != 0 && strings.TrimSpace(diagnostics[0]) != "" {
					node.Reason = diagnostics[0]
				}
				if pdfVisualDone > 0 {
					node.Reason = "PDF 图像已随材料读取执行"
				} else if pdfVisualTasks > 0 {
					node.Reason = "PDF 视觉任务未完成"
				} else if hasParsedPDF(job.Coverage) {
					node.Reason = "PDF 已解析，视觉任务统计未记录"
				}
			}
		case reached:
			node.Status, node.DurationMS = "completed", &duration
		case terminal && job.Status == "succeeded" && node.Stage == filingcontract.SummarizingReview:
			node.Status = "completed"
		case terminal:
			node.Status, node.DurationMS = "skipped", new(int64(0))
		}
	}
	return nodes
}

// visionStageDiagnostic 用途 从独立的运行状态选取图像核验跳过原因。
// 参数 coverage 为批次覆盖记录，configuredReason 为当前部署的技术配置诊断。
// 返回值 优先使用当次批次已记下的原因，旧批次回退至部署诊断。
func visionStageDiagnostic(coverage *filingcontract.Coverage, configuredReason string) string {
	if coverage != nil && strings.TrimSpace(coverage.VisionSkipReason) != "" {
		return coverage.VisionSkipReason
	}
	return configuredReason
}

// setReviewStages 用途 读取本批视觉实发记录并设置公开流程节点。
// 参数 ctx、job 为已鉴权的读取上下文及本次预审批次。
// 返回值 读取模型图像计量的数据库错误。
func (s *Service) setReviewStages(ctx context.Context, job *Job) error {
	var images, failed, duration int64
	enabled := false
	if s.reviewer != nil {
		if p := s.reviewer.current.Load(); p != nil {
			enabled = p.ImagesEnabled
		}
	}
	if job.Status == "succeeded" || job.Status == "failed" {
		// 同一图像重试时输出预算会改变请求摘要，使用稳定的图像范围归并。
		err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE ok),
			count(*) FILTER (WHERE NOT ok), COALESCE(max(elapsed),0)
			FROM (
				SELECT bool_or(outcome='success') AS ok, max(duration_ms) AS elapsed
				FROM filing_precheck_ai_usage
				WHERE job_id=$1 AND stage='deepseek_vision' AND call_trace->>'imageCount'='1'
				GROUP BY coalesce(nullif(call_trace->>'scopeKey',''),
					nullif(call_trace->>'inputDigest',''),id::text)
			) AS pictures`, job.ID).Scan(&images, &failed, &duration)
		if err != nil {
			return err
		}
	}
	configuredReason := ""
	diagnostic := visionStageDiagnostic(job.Coverage, configuredReason)
	if job.Coverage != nil {
		var seals []filingcontract.Evidence
		for _, item := range job.Coverage.Subchecks {
			if item.RuleID != "seals" || item.Status != "checked" {
				continue
			}
			for _, ref := range item.Evidence {
				if ref.Kind == "image" && ref.PDFAnchor.Normalized.Page > 0 && !slices.Contains(seals, ref) {
					seals = append(seals, ref)
				}
			}
		}
		images += int64(len(seals))
	}
	job.ReviewStages = reviewStages(*job, enabled, images, duration, diagnostic)
	if failed > 0 {
		for i := range job.ReviewStages {
			node := &job.ReviewStages[i]
			if node.Stage == filingcontract.ObservingImages {
				node.Status = "completed"
				node.FailedImageCount = failed
				node.DurationMS = new(max(duration, job.StageDurationsMS[node.Stage]))
				node.Reason = fmt.Sprintf("共 %d 张，成功 %d 张，失败 %d 张", images+failed, images, failed)
			}
		}
	}
	return nil
}
