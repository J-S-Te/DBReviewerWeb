package filingaudit

import (
	"slices"
	"strings"
)

type cloudVisionFallback struct {
	job  int
	spec checkpointRegistration
	gap  CoverageGap
}

// restoreCloudVisionFallbacks 用途 仅给尚未完成图像核验的表四发布原始人工查验提示。
// 参数 jobs、coverage、visuals、fallbacks 为当前对象语义包、覆盖台账、核验结果和候补提示。
// 返回值 无。对同一已验原图的差异或待核直接使用视觉回执的实际文案。
func restoreCloudVisionFallbacks(jobs []semanticJob, coverage *Coverage, visuals []AuditSubcheck,
	fallbacks []cloudVisionFallback,
) {
	for _, fallback := range fallbacks {
		job := &jobs[fallback.job]
		doc := job.docs[0]
		if slices.ContainsFunc(doc.TargetImages, func(image Image) bool {
			return targetVisionSupersedesGap(fallback.gap, doc, image) &&
				slices.ContainsFunc(visuals, func(item AuditSubcheck) bool {
					return item.Key == fallback.spec.CheckpointID && isTargetImageReceipt(item, doc, image)
				})
		}) {
			continue
		}
		coverage.recordGap(fallback.gap)
		job.local = append(job.local, semanticReceipt{spec: fallback.spec, result: Result{
			RuleID: fallback.spec.RuleID, Status: "manual", Message: fallback.gap.Reason,
			CheckKeys: []string{fallback.spec.CheckpointID}, structuredOnly: true,
		}})
	}
}

// mergeTargetVisionReceipts 用途 把独立图像核验回执纳入规则及覆盖账本。
// 参数 checks、coverage、visuals 为文本结果、覆盖及已验视觉结果。
// 返回值 按正式目录排列的结论，其他子项的待核不被覆盖。
func mergeTargetVisionReceipts(checks []Result, coverage *Coverage, visuals []AuditSubcheck) []Result {
	if len(visuals) == 0 {
		return checks
	}
	results := make(map[string]Result, len(checks))
	for _, check := range checks {
		results[check.RuleID] = check
	}
	for _, receipt := range visuals {
		if receipt.Status == "" {
			continue
		}
		coverage.Subchecks = append(coverage.Subchecks, receipt)
		result := Result{RuleID: receipt.RuleID, Status: "pass", Message: receipt.Message,
			CheckKeys: []string{receipt.Key}, Evidence: receipt.Evidence, structuredOnly: true}
		if receipt.finding.Kind != "" {
			result.findings = []reviewFinding{receipt.finding}
		}
		if receipt.Status == "insufficient_evidence" {
			result.Status = "manual"
		}
		if receipt.Status == "issue_found" {
			result.Status, result.findings = "fail", []reviewFinding{receipt.finding}
		}
		mergeSemanticResult(results, result)
	}
	return orderedRules(results, catalog)
}

// settleTargetVisionCoverage 用途 用同一原图的有效回执替代原来未观察图像的通用说明。
// 参数 coverage、doc 为终态核验台账和相应原件。
// 返回值 当前报告的拓扑待核范围是否已由原图回执重算。
func settleTargetVisionCoverage(coverage *Coverage, doc Document) bool {
	if len(doc.TargetImages) != 1 {
		return false
	}
	image := doc.TargetImages[0]
	const key = "cloud_certificate_content"
	if image.Topology {
		return settleTopologyImageCoverage(coverage, doc, image)
	}
	if !slices.ContainsFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.Key == key && isTargetImageReceipt(item, doc, image)
	}) {
		return false
	}
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return targetVisionSupersedesGap(gap, doc, image)
	})
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(prior AuditSubcheck) bool {
		return prior.RuleID == image.RuleID && prior.target.materialKey() == doc.materialKey() &&
			prior.Key == key && prior.Status == "insufficient_evidence" && prior.target.Kind != "image"
	})
	return false
}

// settleTopologyImageCoverage 用途 以同图已查证的维度更新人工查验范围。
// 参数 coverage、doc、image 为本批覆盖账本、所属报告和已送审的目标整图。
// 返回值 当前图有可信回执并更新剩余待核时为真。单个设备回执仅证明该设备的数量。
func settleTopologyImageCoverage(coverage *Coverage, doc Document, image Image) bool {
	verified := make(map[string]bool)
	for _, item := range coverage.Subchecks {
		if isTargetImageReceipt(item, doc, image) && item.Status != "insufficient_evidence" {
			verified[item.Key] = true
		}
	}
	if len(verified) == 0 {
		return false
	}
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return targetVisionSupersedesGap(gap, doc, image)
	})
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.RuleID == image.RuleID && item.Status == "insufficient_evidence" &&
			item.target.materialKey() == doc.materialKey() && item.target.Kind != "image" &&
			sameTopologyTextTask(item.Key) && item.finding.Subject == "" &&
			(item.Key == "report_topology_scope" || isFieldReceiptPlaceholder(item.Key, item.Message))
	})
	var remaining []string
	if !verified["report_topology_scope"] {
		for _, dimension := range []string{"zones", "boundary", "deployment", "links"} {
			if !verified[topologyDimensionKey(dimension)] {
				remaining = append(remaining, topologyVisionDimension(dimension))
			}
		}
	}
	key := "report_topology_scope"
	if len(remaining) == 0 {
		key = topologyAssetCountField
	}
	remaining = append(remaining, "设备数量")
	coverage.recordGap(CoverageGap{AttachmentID: doc.AttachmentID, FileName: doc.FileName, ScopeID: doc.ScopeID,
		Location: image.Location, Kind: GapKindVisualUnverified,
		Reason:         "请对照拓扑原图与报告 R02，核实" + strings.Join(remaining, "、") + "。",
		SubcheckRuleID: "assets", SubcheckKey: key,
		SubcheckScopeKey: fieldSubcheckScope(doc, image.Location)})
	return true
}

// isTargetImageReceipt 用途 验证回执属于同一物理原件、图像位置与本轮图像内容。
// 参数 item、doc、image 为候选回执、所属报告及送审原图。
// 返回值 有效比较或明确的云证明局部结论才可替代同图通用占位。
func isTargetImageReceipt(item AuditSubcheck, doc Document, image Image) bool {
	if item.RuleID != image.RuleID || len(item.Evidence) < 2 ||
		item.Status != "checked" && item.Status != "issue_found" &&
			!(item.Key == "cloud_certificate_content" && item.Status == "insufficient_evidence" && item.finding.Kind == "pending") {
		return false
	}
	ref := item.Evidence[0]
	return ref.Kind == "image" && ref.Location == image.Location &&
		ref.materialKey() == doc.materialKey() && ref.VisualRegionID == visualRegionID(image)
}

// targetVisionSupersedesGap 用途 识别同一码位尚无视觉依据时生成的旧待核占位。
// 参数 gap、doc、image 为待核范围、所属材料和本次已核原图。
// 返回值 仅可被当前图像回执覆盖的人工检查提示时为真。
func targetVisionSupersedesGap(gap CoverageGap, doc Document, image Image) bool {
	if gap.AttachmentID != doc.AttachmentID || gap.ScopeID != doc.ScopeID ||
		maskPersonalData(gap.FileName) != maskPersonalData(doc.FileName) || gap.VisualRecheck != "" || gap.visualRegion != "" {
		return false
	}
	if !image.Topology {
		paragraph, _, _ := strings.Cut(image.Location, " · ")
		return gap.Kind == GapKindVisualUnverified && gap.SubcheckKey == "cloud_certificate_content" &&
			(gap.Location == image.Location || gap.Location == paragraph)
	}
	if gap.SubcheckKey == topologyOCRCheck {
		return false
	}
	if sameTopologyTextTask(gap.SubcheckKey) && isFieldReceiptPlaceholder(gap.SubcheckKey, gap.Reason) {
		return true
	}
	return (gap.SubcheckKey == "" || gap.SubcheckKey == "report_topology_scope") &&
		sameTopologyTextGap(gap, doc, image.Location)
}
