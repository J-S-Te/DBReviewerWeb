package filingaudit

import (
	"slices"
	"strings"
)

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
// 返回值 无。保留独立缺项、其他图像及尚未证实的设备数量。
func settleTargetVisionCoverage(coverage *Coverage, doc Document) {
	if len(doc.TargetImages) != 1 {
		return
	}
	image := doc.TargetImages[0]
	key := "cloud_certificate_content"
	if image.Topology {
		key = "report_topology_scope"
	}
	receipt := slices.IndexFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.Key == key && (item.Status == "checked" || item.Status == "issue_found" ||
			!image.Topology && item.Status == "insufficient_evidence" && item.finding.Kind == "pending") &&
			len(item.Evidence) > 0 && item.Evidence[0].Kind == "image" &&
			item.Evidence[0].materialKey() == doc.materialKey() && item.Evidence[0].Location == image.Location
	})
	if receipt < 0 {
		return
	}
	item := coverage.Subchecks[receipt]
	if image.Topology && item.Status == "issue_found" && item.partial {
		return
	}
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return targetVisionSupersedesGap(gap, doc, image)
	})
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(prior AuditSubcheck) bool {
		return prior.RuleID == image.RuleID && prior.target.materialKey() == doc.materialKey() &&
			(prior.Key == key || image.Topology && sameTopologyTextTask(prior.Key)) &&
			prior.Status == "insufficient_evidence" && prior.target.Kind != "image"
	})
	if image.Topology {
		coverage.recordGap(CoverageGap{AttachmentID: doc.AttachmentID, FileName: doc.FileName, ScopeID: doc.ScopeID,
			Location: image.Location, Kind: GapKindVisualUnverified,
			Reason: "拓扑图设备数量仍需按原图和正文核对。", SubcheckRuleID: "assets",
			SubcheckKey: topologyAssetCountField, SubcheckScopeKey: fieldSubcheckScope(doc, image.Location)})
	}
}

// targetVisionSupersedesGap 用途 识别同一码位尚无视觉依据时生成的旧待核占位。
// 参数 gap、doc、image 为待核范围、所属材料和本次已核原图。
// 返回值 仅可被当前图像回执覆盖的人工检查提示时为真。
func targetVisionSupersedesGap(gap CoverageGap, doc Document, image Image) bool {
	if gap.AttachmentID != doc.AttachmentID || gap.ScopeID != doc.ScopeID ||
		gap.FileName != maskPersonalData(doc.FileName) || gap.VisualRecheck != "" || gap.visualRegion != "" {
		return false
	}
	if !image.Topology {
		paragraph, _, _ := strings.Cut(image.Location, " · ")
		return gap.Kind == GapKindVisualUnverified && gap.SubcheckKey == "cloud_certificate_content" &&
			(gap.Location == image.Location || gap.Location == paragraph)
	}
	return sameTopologyTextGap(gap, doc, image.Location) ||
		gap.SubcheckKey == "report_topology_scope" && isFieldReceiptPlaceholder(gap.SubcheckKey, gap.Reason) ||
		gap.SubcheckKey == "report_topology_scope" && gap.Reason == "请查看拓扑原图，核对设备连线与网络边界。"
}
