package filingaudit

import (
	"strconv"
	"strings"
)

// Coverage 记录已证实的覆盖状态及未完成的核验范围。
type Coverage struct {
	Status string        `json:"status"`
	Gaps   []CoverageGap `json:"gaps,omitempty"`
}

// CoverageGap 指向未完成核验的原件、区域和原因。
type CoverageGap struct {
	AttachmentID string `json:"attachmentId,omitempty"`
	FileName     string `json:"fileName,omitempty"`
	Location     string `json:"location,omitempty"`
	Reason       string `json:"reason"`
}

// Add 用途 在发现未完成的核验时记录问题并降低覆盖状态。
// 参数 doc 为可选的来源文档，location、reason 为范围和原因。
// 返回值 无。
func (coverage *Coverage) Add(doc Document, location, reason string) {
	coverage.Status = "partial"
	coverage.Gaps = append(coverage.Gaps, CoverageGap{
		AttachmentID: doc.AttachmentID, FileName: doc.FileName, Location: location, Reason: reason,
	})
}

// recordDocumentCoverage 用途 保留单件缺少所需图像的范围。
// 参数 coverage、doc、sources 为覆盖记录、原件及实际送检依据。
// 返回值 无。
func recordDocumentCoverage(coverage *Coverage, doc Document, sources []preparedSource) {
	imageLocations := make(map[string]bool)
	for _, source := range sources {
		if source.Prompt.Image {
			imageLocations[source.Ref.Location] = true
		}
	}
	if strings.HasSuffix(strings.ToLower(doc.FileName), ".pdf") {
		missing := make(map[string]bool)
		for _, line := range doc.Lines {
			if !missing[line.Location] && !imageLocations[line.Location] && needsPageImage(line.Text) {
				coverage.Add(doc, line.Location, "该页无文字层或含关键视觉区域，页面图像未送检")
				missing[line.Location] = true
			}
		}
	}
	switch doc.Kind {
	case form, report, expert, "authorization":
		if len(imageLocations) == 0 {
			coverage.Add(doc, "图像区域", "未提供可供模型检查的图像，请核实签章或相关图表")
		}
	}
}

// needsPageImage 用途 找到扫描页及需要检查签章、拓扑或实际选格的 PDF 页。
// 参数 text 为同一页的原文或无可读正文标记。
// 返回值 页面需要补充视觉核验时为真。
func needsPageImage(text string) bool {
	if text == "" {
		return true
	}
	for _, hint := range []string{"签字", "签名", "盖章", "签章", "拓扑图", "保护等级矩阵"} {
		if strings.Contains(text, hint) {
			return true
		}
	}
	return false
}

// AuditVisualPages 用途 选择应优先渲染的扫描、签章或关键图表页面。
// 参数 lines 为按物理页提取的 PDF 正文位置。
// 返回值 按文件顺序去重的物理页号。
func AuditVisualPages(lines []Line) []int {
	var pages []int
	seen := make(map[int]bool)
	for _, line := range lines {
		if !needsPageImage(line.Text) {
			continue
		}
		page, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(line.Location, "第 "), " 页"))
		if err == nil && page > 0 && !seen[page] {
			seen[page] = true
			pages = append(pages, page)
		}
	}
	return pages
}
