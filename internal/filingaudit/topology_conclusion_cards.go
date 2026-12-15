package filingaudit

import (
	"slices"
	"strings"
)

const topologyCountUnavailable = "暂无可复核的同设备、同范围图文数量证据"
const topologyScopeCardTitle = "拓扑资产数量的核验范围"

// BuildAuditConclusionsWithResults 用途 发布统一结论，包含与已验收拓扑对照对应的主卡。
// 参数 coverage、issues、checks、docs 为本批覆盖账本、问题、独立规则结果和原件。
// 返回值 供工作台和导出使用的同一份聚合结果。
func BuildAuditConclusionsWithResults(coverage *Coverage, issues []Issue, checks []Result, docs ...Document) []AuditConclusion {
	return buildAuditConclusions(coverage, issues, checks, docs)
}

// consolidateTopologyConclusionCards 用途 把已有逐设备实证的同图待核说明归入一张资产核验卡。
// 参数 items 为终审结论，checks 为带结构化资产对照的已核规则。
// 返回值 同图归并后的卡片。保留独立缺陷、无图文实证和归属不明的待核。
func consolidateTopologyConclusionCards(items []AuditConclusion, checks []Result) []AuditConclusion {
	items = foldFailedTopologyCounts(items)
	pictures := pairedTopologyCardImages(checks)
	if len(pictures) == 0 {
		return items
	}
	primary := make(map[topologyWarningKey]int)
	indexed := make(map[int]topologyWarningKey)
	for i, item := range items {
		if !topologyScopeCard(item) && !topologyPendingAlias(item) {
			continue
		}
		key := topologyConclusionImage(item, pictures)
		if key == (topologyWarningKey{}) {
			continue
		}
		indexed[i] = key
		prior, found := primary[key]
		if !found || topologyScopeCard(item) && !topologyScopeCard(items[prior]) {
			primary[key] = i
		}
	}

	items = slices.Clone(items)
	for i := range items {
		key, found := indexed[i]
		if !found {
			continue
		}
		parent := &items[primary[key]]
		if primary[key] != i {
			mergeTopologyCardNotice(parent, items[i])
		}
	}
	kept := make([]AuditConclusion, 0, len(items))
	for i, item := range items {
		if key, found := indexed[i]; found {
			if primary[key] != i {
				continue
			}
			item.Title, item.CheckKey = topologyScopeCardTitle, topologyAssetCountField
		}
		kept = append(kept, item)
	}
	return kept
}

// pairedTopologyCardImages 用途 从服务端验收后的比对表识别确实读取原图并匹配正文的图片。
// 参数 checks 为本批已核规则结果。
// 返回值 具有同一报告双边引文的原图集合，单边读图和本地 OCR 均不入表。
func pairedTopologyCardImages(checks []Result) map[topologyWarningKey]bool {
	pictures := make(map[topologyWarningKey]bool)
	for _, check := range checks {
		if check.RuleID != "assets" {
			continue
		}
		for _, row := range check.TopologyComparisons {
			for _, ref := range row.Evidence {
				if !topologyImageObservation(ref) {
					continue
				}
				if slices.ContainsFunc(row.Evidence, func(text Evidence) bool {
					return (text.Kind == "" || text.Kind == "text") && text.HasDirectQuote() &&
						hasPhysicalReviewLocation(text) && text.materialKey() == ref.materialKey()
				}) {
					pictures[topologyWarningKey{ref.materialKey(), ref.Location, ref.VisualRegionID}] = true
				}
			}
		}
	}
	return pictures
}

// topologyScopeCard 用途 识别可承接同图说明的数量核验范围卡片。
// 参数 item 为终审候选卡片。
// 返回值 是范围卡片且仍待核时为真，单设备数量缺陷保持独立。
func topologyScopeCard(item AuditConclusion) bool {
	return item.Conclusion == "pending" && auditConclusionRule(item) == "assets" &&
		item.CheckKey == topologyAssetCountField && item.Title == topologyScopeCardTitle
}

// topologyPendingAlias 用途 限定同图结构化对照表可承接的资产、连线及图文待核来源。
// 参数 item 为终审候选卡片。
// 返回值 是图文差异、同图数量待核或名称占位时为真。
func topologyPendingAlias(item AuditConclusion) bool {
	if item.Conclusion != "pending" || auditConclusionRule(item) != "assets" {
		return false
	}
	if strings.HasPrefix(item.CheckKey, "topology_visual_") {
		return true
	}
	switch item.CheckKey {
	case topologyAssetCountField, "report_topology_scope":
		return true
	case topologyAssetIdentityField:
		return item.placeholder || item.Title == "同图设备名称待核" ||
			strings.HasPrefix(item.Reason, strings.TrimSuffix(topologyUnmatchedReviewText(""), "。"))
	}
	return false
}

// topologyConclusionImage 用途 将范围与待核卡片唯一关联到已有图文实证的同一图像。
// 参数 item 为候选结论，pictures 为本批已完成双边比对的原图。
// 返回值 唯一原图键。跨图、相邻图片或裁切无法区分时返回空键。
func topologyConclusionImage(item AuditConclusion, pictures map[topologyWarningKey]bool) topologyWarningKey {
	refs := slices.Clone(item.Evidence)
	for _, ref := range item.ReviewLocations {
		refs = append(refs, ref.Evidence)
	}
	var selected topologyWarningKey
	for _, ref := range refs {
		if ref.Kind != "image" && ref.Kind != "image_location" && !strings.Contains(ref.Location, " · 内嵌图像 ") {
			continue
		}
		var matched topologyWarningKey
		for key := range pictures {
			if key.material != ref.materialKey() || key.location != ref.Location ||
				ref.VisualRegionID != "" && key.region != ref.VisualRegionID {
				continue
			}
			if matched != (topologyWarningKey{}) {
				return topologyWarningKey{}
			}
			matched = key
		}
		if matched == (topologyWarningKey{}) || selected != (topologyWarningKey{}) && matched != selected {
			return topologyWarningKey{}
		}
		selected = matched
	}
	return selected
}

// mergeTopologyCardNotice 用途 在主卡片保留本图不同维度的核对原因和原件来源。
// 参数 master 为资产范围卡，notice 为已覆盖其图像的附属待核。
// 返回值 无。逐设备明细仍由资产对照表提供。
func mergeTopologyCardNotice(master *AuditConclusion, notice AuditConclusion) {
	if notice.CheckKey == topologyDimensionKey("links") && len(notice.Evidence) == 1 {
		// 同图总览已逐条列出这些连线时，只追加来源，不再次展开同一条待核说明。
		label := notice.Evidence[0].Quote
		if label != "" && strings.Contains(master.Reason, "「"+label+"」") &&
			strings.TrimPrefix(notice.Reason, label+" · ") == unverifiedLinkMessage(label) {
			notice.Reason = ""
		}
	}
	// 全面审核会给同一原文提示加上主体前缀。只在已核实同图、完整行相同时合并文案。
	if strings.HasPrefix(notice.CheckKey, "topology_visual_") {
		for line := range strings.SplitSeq(master.Reason, "\n") {
			if line != "" && strings.HasSuffix(notice.Reason, " · "+line) {
				notice.Reason = ""
				break
			}
		}
	}
	if notice.Reason != "" && !strings.Contains(master.Reason, notice.Reason) {
		if master.Reason != "" {
			master.Reason += "\n"
		}
		master.Reason += notice.Reason
	}
	master.Evidence = appendUniqueEvidence(master.Evidence, notice.Evidence...)
	master.ReviewLocations = mergeIssueReviewLocations(master.ReviewLocations, notice.ReviewLocations)
	for _, source := range notice.Sources {
		if !slices.Contains(master.Sources, source) {
			master.Sources = append(master.Sources, source)
		}
	}
}

// foldFailedTopologyCounts 用途 仅合并同一原图识别失败所致的空数量提示。
// 参数 items 为已按对象和规则归属的终审卡片。
// 返回值 保留独立数量差异及其他图片的卡片，失败原因和依赖范围一起展示。
func foldFailedTopologyCounts(items []AuditConclusion) []AuditConclusion {
	regions := make(map[topologyWarningKey]bool)
	counts := make(map[topologyWarningKey]int)
	for i, card := range items {
		if !topologyScopeCard(card) || card.Reason != topologyCountUnavailable || len(card.Evidence) != 1 {
			continue
		}
		ref := card.Evidence[0]
		if ref.AttachmentID != "" && ref.Location != "" {
			key := topologyWarningKey{ref.materialKey(), ref.Location, ref.VisualRegionID}
			regions[key], counts[key] = true, i
		}
	}
	if len(regions) == 0 {
		return items
	}
	items = slices.Clone(items)
	for i, card := range items {
		if card.CheckKey != "report_topology_scope" || !topologyPendingAlias(card) ||
			!strings.Contains(card.Reason, "调用失败") {
			continue
		}
		// 失败回执可能只有原图坐标。存在多个候选裁切时不推断归属。
		k, ok := counts[topologyConclusionImage(card, regions)]
		if !ok || items[k].owner != card.owner || card.owner == ambiguousObjectOwner {
			continue
		}
		items[i].Title = "拓扑图设备及数量核验"
		items[k].Reason = "该图设备及数量尚未核验。"
		mergeTopologyCardNotice(&items[i], items[k])
		items[k].Conclusion = ""
	}
	return slices.DeleteFunc(items, func(item AuditConclusion) bool { return item.Conclusion == "" })
}
