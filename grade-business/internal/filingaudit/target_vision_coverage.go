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
		if completeCloudVisionReceipts(doc, fallback.gap.Location, visuals) {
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
	for _, receipt := range reconcileCloudVisionPages(visuals) {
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

// reconcileCloudVisionPages 用途 以同一原件、物理证明行和对应平台为范围归并各图证据。
// 参数 visuals 为各图独立生成的核验回执，证号仅以本机摘要参与比较。
// 返回值 保留原图回执，对同一平台读数的真实冲突和证明缺项生成待核。
func reconcileCloudVisionPages(visuals []AuditSubcheck) []AuditSubcheck {
	type proofRow struct {
		materialKey
		table, row int
	}
	indexes := make(map[proofRow]int)
	var groups [][]int
	for i, item := range visuals {
		anchor := item.target.WordAnchor
		if item.Key != "cloud_certificate_content" || item.certificateReading == "" ||
			anchor.Table == 0 || anchor.Row == 0 {
			continue
		}
		key := proofRow{item.target.materialKey(), anchor.Table, anchor.Row}
		if index, found := indexes[key]; found {
			groups[index] = append(groups[index], i)
			continue
		}
		indexes[key] = len(groups)
		groups = append(groups, []int{i})
	}
	visuals = slices.Clone(visuals)
	for _, group := range groups {
		visuals = reconcileCloudCertificateRow(visuals, group)
	}
	return visuals
}

// reconcileCloudCertificateRow 用途 识别同一证明栏内的同平台读数冲突、未对应页和缺项。
// 参数 visuals、positions 为所有当前图像回执及本证明栏的回执下标。
// 返回值 同一栏经过汇总、可分别定位到各图像的回执。
func reconcileCloudCertificateRow(visuals []AuditSubcheck, positions []int) []AuditSubcheck {
	total := visuals[positions[0]].cloudProof.total
	byPlatform := make([][]int, total+1)
	for _, i := range positions {
		observation := visuals[i].cloudProof
		if observation.total != total || observation.platform < 0 || observation.platform > total {
			return visuals
		}
		byPlatform[observation.platform] = append(byPlatform[observation.platform], i)
	}
	missing := false
	for _, pages := range byPlatform[1:] {
		if len(pages) == 0 {
			missing = true
			continue
		}
		reading := visuals[pages[0]].certificateReading
		if slices.ContainsFunc(pages[1:], func(i int) bool { return visuals[i].certificateReading != reading }) {
			markCloudProofPagesPending(visuals, pages,
				"表四同一云平台备案证明栏的各页图像读数不一致，请对照原件核实平台名称、保护等级和备案编号。")
		}
	}
	if unknown := byPlatform[0]; len(unknown) > 1 {
		markCloudProofPagesPending(visuals, unknown, visuals[unknown[0]].Message)
	}
	if missing && len(byPlatform[0]) == 0 {
		item := visuals[positions[0]]
		message := "表四部分云平台缺少对应证明，请核对本栏已附图片是否覆盖全部实填平台。"
		item.Evidence = cloudProofPageEvidence(visuals, positions)
		return append(visuals, pendingCloudCertificate(item, message, item.Evidence))
	}
	return visuals
}

// markCloudProofPagesPending 用途 保留多张图共同支撑的一项原件待核。
// 参数 visuals、positions、message 为回执副本、相关图像下标及实际待核原因。
// 返回值 无，单张图像的覆盖位置保持独立。
func markCloudProofPagesPending(visuals []AuditSubcheck, positions []int, message string) {
	refs := cloudProofPageEvidence(visuals, positions)
	for _, i := range positions {
		visuals[i] = pendingCloudCertificate(visuals[i], message, refs)
	}
}

// cloudProofPageEvidence 用途 合并同一证明栏的原图及支持结论的实填证据。
// 参数 visuals、positions 为图像回执和当前待核范围的下标。
// 返回值 原图在前且相同来源只保留一次的依据列表。
func cloudProofPageEvidence(visuals []AuditSubcheck, positions []int) []Evidence {
	var refs []Evidence
	for _, i := range positions {
		if evidence := visuals[i].Evidence; len(evidence) > 0 && !slices.Contains(refs, evidence[0]) {
			refs = append(refs, evidence[0])
		}
	}
	for _, i := range positions {
		for _, ref := range visuals[i].Evidence {
			if !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	return refs
}

// completeCloudVisionReceipts 用途 核对指定证明栏的全部内嵌媒体是否已有独立视觉回执。
// 参数 doc、location、visuals 为同一备案表、待核位置和本轮图像回执，位置为空时核对所有证明栏。
// 返回值 至少匹配一张图且没有缺少、无法解码或未完成的其他同栏图像时为真。
func completeCloudVisionReceipts(doc Document, location string, visuals []AuditSubcheck) bool {
	paragraph, _, _ := strings.Cut(location, " · ")
	slot := certificateSlotLocation(doc, paragraph, "cloud")
	covered := make(map[string]bool)
	for _, image := range doc.TargetImages {
		if !cloudImageWithinSlot(doc, image, location, slot) {
			continue
		}
		if !slices.ContainsFunc(visuals, func(item AuditSubcheck) bool {
			return item.Key == "cloud_certificate_content" && isTargetImageReceipt(item, doc, image)
		}) {
			return false
		}
		covered[image.Location] = true
	}
	for _, line := range doc.Lines {
		if line.CertificateTechnology != "cloud" || line.CertificateSlot == "" ||
			(slot != "" && line.CertificateSlot != slot) || (slot == "" && location != "" && line.Location != paragraph) {
			continue
		}
		for _, name := range line.CertificateImages {
			if !covered[line.Location+" · 内嵌图像 "+name] {
				return false
			}
		}
	}
	return len(covered) != 0
}

// cloudImageWithinSlot 用途 判断目标图属于指定证明栏或旧材料中同一个原件位置。
// 参数 doc、image、location、slot 为当前备案表、原图和要比对的位置与题干段落。
// 返回值 图像及其位置与核对范围一致时为真。
func cloudImageWithinSlot(doc Document, image Image, location, slot string) bool {
	if image.Topology || image.RuleID != "filing_certificate" || image.CertificateTechnology != "cloud" {
		return false
	}
	imageParagraph, _, _ := strings.Cut(image.Location, " · ")
	if slot != "" {
		return certificateSlotLocation(doc, imageParagraph, "cloud") == slot
	}
	return location == "" || location == image.Location || location == imageParagraph
}

// settleTargetVisionCoverage 用途 用目标原图回执替代已完成的通用图像待核说明。
// 参数 coverage、doc 为终态核验台账和相应原件。
// 返回值 当前报告的拓扑待核范围是否已由原图回执重算。
func settleTargetVisionCoverage(coverage *Coverage, doc Document) bool {
	if doc.Kind == report {
		settled := false
		for _, image := range doc.TargetImages {
			if isReportTopology(doc, image) && settleTopologyImageCoverage(coverage, doc, image) {
				settled = true
			}
		}
		return settled
	}
	if doc.Kind != form || len(doc.TargetImages) == 0 {
		return false
	}
	const key = "cloud_certificate_content"
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return slices.ContainsFunc(doc.TargetImages, func(image Image) bool {
			if cloudProofReplacesFieldPlaceholder(gap, doc, image, coverage.Subchecks) {
				return true
			}
			return targetVisionSupersedesGap(gap, doc, image) &&
				completeCloudVisionReceipts(doc, gap.Location, coverage.Subchecks)
		})
	})
	receipts := coverage.Subchecks
	coverage.Subchecks = slices.DeleteFunc(slices.Clone(receipts), func(prior AuditSubcheck) bool {
		return prior.RuleID == "filing_certificate" && prior.target.materialKey() == doc.materialKey() &&
			prior.Key == key && prior.Status == "insufficient_evidence" && prior.target.Kind != "image" &&
			completeCloudVisionReceipts(doc, prior.target.Location, receipts)
	})
	return false
}

// cloudProofReplacesFieldPlaceholder 用途 以同图有原件依据的具体待核替代逐图生成的通用提示。
// 参数 gap、doc、image、receipts 为覆盖提醒、原件、同栏图像和本批视觉回执。
// 返回值 当前通用提醒已被同一材料同一张图的正式待核发现覆盖时为真。
func cloudProofReplacesFieldPlaceholder(gap CoverageGap, doc Document, image Image, receipts []AuditSubcheck) bool {
	const key, title = "cloud_certificate_content", "云平台备案证明内容"
	if gap.Kind != GapKindFieldUnverified || gap.SubcheckRuleID != "filing_certificate" ||
		gap.SubcheckKey != key || gap.Reason != title+"待人工核验" ||
		gap.AttachmentID != doc.AttachmentID || gap.FileName != maskPersonalData(doc.FileName) ||
		gap.ScopeID != doc.ScopeID || gap.Location != maskPersonalData(image.Location) ||
		gap.VisualRecheck != "" || gap.visualRegion != "" ||
		!cloudImageWithinSlot(doc, image, "", "") {
		return false
	}
	return slices.ContainsFunc(receipts, func(item AuditSubcheck) bool {
		return item.Key == key && item.ScopeKey == gap.SubcheckScopeKey &&
			item.finding.Kind == "pending" && HasDirectQuote(item.finding.Evidence) &&
			isTargetImageReceipt(item, doc, image)
	})
}

// settleTopologyImageCoverage 用途 以同图已查证的维度更新人工查验范围。
// 参数 coverage、doc、image 为本批覆盖账本、所属报告和已送审的目标整图。
// 返回值 当前图有可信回执并更新剩余待核时为真。单个设备回执仅证明该设备的数量。
func settleTopologyImageCoverage(coverage *Coverage, doc Document, image Image) bool {
	verified := make(map[string]bool)
	imageScope := fieldSubcheckScope(doc, image.Location)
	var missing, unresolved []string
	covered := make(map[[2]string]string)
	for _, item := range coverage.Subchecks {
		if item.Status == "insufficient_evidence" && strings.HasPrefix(item.Key, "topology_visual_") && item.RuleID == image.RuleID && len(item.Evidence) > 0 {
			ref := item.Evidence[0]
			if ref.Kind != "image" || ref.materialKey() != doc.materialKey() || ref.Location != image.Location || ref.VisualRegionID != visualRegionID(image) {
				continue
			}
			covered[[2]string{item.Key, item.ScopeKey}] = item.Title + "待人工核验"
			if item.Key == topologyDimensionKey("links") && item.Message == unverifiedLinkMessage(ref.Quote) {
				missing = append(missing, ref.Quote)
			} else if item.Message != "" && !slices.Contains(unresolved, item.Message) {
				unresolved = append(unresolved, item.Message)
			}
		}
		if isTargetImageReceipt(item, doc, image) && item.Status != "insufficient_evidence" {
			verified[item.Key] = true
		}
	}
	if len(verified) == 0 && len(covered) == 0 {
		return false
	}
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		if gap.Kind == GapKindFieldUnverified && gap.SubcheckRuleID == image.RuleID &&
			gap.AttachmentID == doc.AttachmentID && gap.ScopeID == doc.ScopeID && gap.Reason != "" &&
			covered[[2]string{gap.SubcheckKey, gap.SubcheckScopeKey}] == gap.Reason {
			return true
		}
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
		for _, dimension := range []string{"zones", "boundary", "deployment"} {
			if !verified[topologyDimensionKey(dimension)] {
				remaining = append(remaining, topologyVisionDimension(dimension))
			}
		}
	}
	if len(missing) > 0 {
		remaining = append(remaining, "设备连线（送核正文未能证实「"+strings.Join(missing, "」、「")+"」）")
	} else if !verified["report_topology_scope"] && !verified[topologyDimensionKey("links")] && !slices.ContainsFunc(coverage.Subchecks, func(c AuditSubcheck) bool {
		return c.Key == topologyDimensionKey("links") && covered[[2]string{c.Key, c.ScopeKey}] != ""
	}) {
		remaining = append(remaining, "设备连线（尚无可核对的端点及连接依据）")
	}
	key := "report_topology_scope"
	if len(remaining) == 0 && len(unresolved) == 0 {
		key = topologyAssetCountField
	}
	countsVerified := allTopologyCountsVerified(coverage.Subchecks, doc, image)
	quantityReason := ""
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		if !topologyCountPlanForImage(item, doc, image) {
			return false
		}
		quantityReason = item.Message
		return countsVerified
	})
	if !countsVerified && quantityReason == "" {
		remaining = append(remaining, "设备数量")
	}
	if len(remaining) == 0 && len(unresolved) == 0 && countsVerified {
		return true
	}
	// 保留视觉缺口统计。已有数量范围卡时不向其他维度重复追加数量。
	reason := quantityReason
	if len(remaining) > 0 {
		reason = "请对照拓扑原图与报告 R02，核实" + strings.Join(remaining, "、") + "。"
	}
	if len(unresolved) > 0 {
		reason = strings.TrimSpace(reason + "\n" + strings.Join(unresolved, "\n"))
	}
	coverage.recordGap(CoverageGap{AttachmentID: doc.AttachmentID, FileName: doc.FileName, ScopeID: doc.ScopeID,
		Location: image.Location, Kind: GapKindVisualUnverified,
		Reason:         reason,
		SubcheckRuleID: "assets", SubcheckKey: key,
		SubcheckScopeKey: imageScope})
	return true
}

// topologyCountPlanForImage 用途 识别视觉回包前登记的同图核数任务。
// 参数 item 为候选子项，doc 为报告，image 为本次核验的原图。
// 返回值 仅匹配同一材料、位置与图像的预登记范围，不含任何设备实测回执。
func topologyCountPlanForImage(item AuditSubcheck, doc Document, image Image) bool {
	ref := item.target
	return item.RuleID == image.RuleID && item.Key == topologyAssetCountField &&
		item.Status == "insufficient_evidence" && item.Title == topologyScopeCardTitle &&
		ref.Kind == "image_location" && ref.materialKey() == doc.materialKey() &&
		ref.Location == image.Location && ref.VisualRegionID == visualRegionID(image)
}

// allTopologyCountsVerified 用途 仅在同一原图的所有具名设备都有数量结论时关闭数量缺口。
// 参数 checks、doc、image 为逐设备回执、当前报告和目标原图。
// 返回值 每个已识别设备都已核数且无未匹配设备时为真；名称通过不代表数量通过。
func allTopologyCountsVerified(checks []AuditSubcheck, doc Document, image Image) bool {
	names := map[string]bool{}
	counts := map[string]bool{}
	for _, item := range checks {
		if item.Key != topologyAssetIdentityField && item.Key != topologyAssetCountField ||
			len(item.Evidence) == 0 || topologyCountPlanForImage(item, doc, image) {
			continue
		}
		first := item.Evidence[0]
		if first.materialKey() != doc.materialKey() || first.Location != image.Location || first.VisualRegionID != visualRegionID(image) {
			continue
		}
		if !isTargetImageReceipt(item, doc, image) || item.ScopeKey == "" || item.partial {
			return false
		}
		if item.Key == topologyAssetIdentityField {
			names[item.ScopeKey] = true
		} else {
			counts[item.ScopeKey] = true
		}
	}
	for scope := range names {
		if !counts[scope] {
			return false
		}
	}
	return len(names) > 0
}

// isTargetImageReceipt 用途 验证回执属于同一物理原件、图像位置与本轮图像内容。
// 参数 item、doc、image 为候选回执、所属报告及送审原图。
// 返回值 有效比较或明确的云证明局部结论才可替代同图通用占位。
func isTargetImageReceipt(item AuditSubcheck, doc Document, image Image) bool {
	pendingCertificate := item.Key == "cloud_certificate_content" &&
		item.Status == "insufficient_evidence" && item.finding.Kind == "pending"
	compared := len(item.Evidence) >= 2 && (item.Status == "checked" || item.Status == "issue_found")
	if item.RuleID != image.RuleID || len(item.Evidence) == 0 || !compared && !pendingCertificate {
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
	if gap.SubcheckKey == topologyOCRCheck || len(doc.TargetImages) > 1 &&
		gap.Location != "" && gap.Location != image.Location && gap.Location != "R02-07" {
		return false
	}
	if sameTopologyTextTask(gap.SubcheckKey) && isFieldReceiptPlaceholder(gap.SubcheckKey, gap.Reason) {
		return true
	}
	return (gap.SubcheckKey == "" || gap.SubcheckKey == "report_topology_scope") &&
		sameTopologyTextGap(gap, doc, image.Location)
}
