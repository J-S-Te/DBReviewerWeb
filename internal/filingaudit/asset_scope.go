package filingaudit

import (
	"slices"
	"strings"
)

// cloudCustomerOnly 用途 复用同一对象表四的已启用分支，双角色、跨表或不明角色均不推断。
// 参数 docs 为本包原件，checks 为正式表四规划生成的字段回执。
// 返回值 唯一表四已核实云服务客户且未启用服务商分支时为真。
func cloudCustomerOnly(docs []Document, checks []AuditSubcheck) bool {
	forms, reports := splitFormReports(docs)
	if len(forms) != 1 || len(reports) != 1 {
		return false
	}
	scope := ""
	role, customer := false, false
	for _, check := range checks {
		if check.RuleID != "assets" || !strings.HasPrefix(check.Key, filingBranchPrefix+"cloud_") ||
			len(check.Evidence) == 0 || check.Evidence[0].materialKey() != forms[0].materialKey() {
			continue
		}
		if check.ScopeKey == "" || scope != "" && scope != check.ScopeKey {
			return false
		}
		scope = check.ScopeKey
		switch check.Key {
		case filingBranchPrefix + "cloud_role":
			if check.Status != "checked" {
				return false
			}
			role = true
		case filingBranchPrefix + "cloud_customer_location":
			customer = true
		case filingBranchPrefix + "cloud_provider_location":
			return false
		}
	}
	return role && customer
}

// shapeAssetReceipt 用途 在形成字段回执前限定报告文字审核的职责，保留真实疑点及其原始引用。
// 参数 receipt 为本次检查回执，job 为同对象语义包，checks 为已有本地回执。
// 返回值 无。跨材料缺陷、独立的结构化发现及无据提示保持原状。
func shapeAssetReceipt(receipt *semanticReceipt, job semanticJob, checks []AuditSubcheck) {
	result := &receipt.result
	if receipt.spec.RuleID != "assets" || job.bundle != bundleB || result.Status != "manual" ||
		len(result.findings) != 0 || !HasDirectQuote(result.Evidence) || result.CrossMaterial {
		return
	}
	const prefix = "模型提示（待人工核对）："
	body, ok := strings.CutPrefix(result.Message, prefix)
	if !ok {
		return
	}
	var topics []string
	var fallback string
	switch receipt.spec.CheckpointID {
	case "report_physical_environment":
		if !job.customerOnly && !cloudCustomerOnly(job.docs, checks) {
			return
		}
		// 客户运维地点不能证明服务商机房位置，不能沿用不适用的服务商空栏作为理由。
		topics = []string{"表四", "备案表", "云平台基础设施地点", "云平台运维地点"}
		fallback = "请核实定级报告 R02 的实际部署地点及负责网络管理的单位或部门。"
	case "report_equipment_deployment":
		// 图像授权、失败和缺图由视觉回执记录，不让文字模型代报执行状态。
		topics = []string{"视觉通道", "视觉模型", "文字通道", "文本通道", "本通道", "视觉核验"}
		fallback = "请对照报告 R02 核实设备类别、部署位置和数量。"
	default:
		return
	}
	if !containsOne(body, topics) {
		return
	}
	var kept []string
	for _, sentence := range strings.FieldsFunc(body, func(r rune) bool { return strings.ContainsRune("。；;\n", r) }) {
		if !containsOne(sentence, topics) {
			kept = append(kept, sentence)
			continue
		}
		// 过程说明可能和设备疑点共用一句，保留有独立核对内容的分句。
		for _, part := range strings.FieldsFunc(sentence, func(r rune) bool { return r == '，' || r == ',' }) {
			if !containsOne(part, topics) && containsOne(part, []string{"设备", "部署", "数量", "台数", "分区", "位置", "管理", "负责", "分工"}) {
				kept = append(kept, part)
			}
		}
	}
	if len(kept) == 0 {
		result.Message = fallback
	} else {
		result.Message = prefix + strings.Join(kept, "。") + "。"
	}
}

// reconcileAssetScopeCards 用途 让已完成同图同段部署核验的数量待核由图文主卡承接。
// 参数 cards 为终审候选，coverage 为本批视觉与正文原始回执。
// 返回值 合并后的卡片；证据缺口仍在账本中，跨图、独立位置意见和明确缺陷保持独立。
func reconcileAssetScopeCards(cards []AuditConclusion, coverage *Coverage) []AuditConclusion {
	if coverage == nil {
		return cards
	}
	folded := make(map[int]bool)
	for n, card := range cards {
		if card.CheckKey != "report_equipment_deployment" || card.Conclusion != "pending" ||
			card.CarriedOver || card.Conflict != "" || card.owner == ambiguousObjectOwner || auditConclusionRule(card) != "assets" ||
			!containsOne(card.Reason, []string{"数量", "台数"}) || topologyCountHasIndependentPosition(card.Reason) {
			continue
		}
		key := assetDeploymentImage(card.Evidence, coverage.Subchecks)
		if key == (topologyWarningKey{}) {
			continue
		}
		images := map[topologyWarningKey]bool{key: true}
		parent := -1
		for i, prior := range cards {
			if prior.owner != card.owner || prior.CarriedOver || !topologyScopeCard(prior) ||
				topologyConclusionImage(prior, images) != key {
				continue
			}
			if parent != -1 {
				parent = -1
				break
			}
			parent = i
		}
		if parent < 0 {
			continue
		}
		mergeTopologyCardNotice(&cards[parent], card)
		folded[n] = true
	}
	if len(folded) == 0 {
		return cards
	}
	kept := cards[:0]
	for n, card := range cards {
		if !folded[n] {
			kept = append(kept, card)
		}
	}
	return kept
}

// assetDeploymentImage 用途 从已验收的部署双边引文解析唯一对应原图。
// 参数 refs 为部署待核的原文，checks 为本批视觉回执。
// 返回值 同材料、同图像区域且覆盖全部文字引文的唯一图键，不能定位时为空。
func assetDeploymentImage(refs []Evidence, checks []AuditSubcheck) topologyWarningKey {
	var selected topologyWarningKey
	for _, check := range checks {
		if check.RuleID != "assets" || check.Key != topologyDimensionKey("deployment") || check.Status != "checked" ||
			check.partial || len(check.Evidence) < 2 || !topologyImageObservation(check.Evidence[0]) {
			continue
		}
		image := check.Evidence[0]
		if len(refs) == 0 || slices.ContainsFunc(refs, func(ref Evidence) bool {
			// 同一位置的覆盖缺口只提供导航，不能覆盖或替代实引正文。
			if ref.Quote == "" && slices.ContainsFunc(refs, func(peer Evidence) bool {
				return peer.HasDirectQuote() && evidencePosition(peer) == evidencePosition(ref)
			}) {
				return false
			}
			return ref.materialKey() != image.materialKey() || !ref.HasDirectQuote() ||
				(ref.Kind != "" && ref.Kind != "text") || !sameFieldQuote(check.Evidence[1:], ref)
		}) {
			continue
		}
		key := topologyWarningKey{image.materialKey(), image.Location, image.VisualRegionID}
		if selected != (topologyWarningKey{}) && selected != key {
			return topologyWarningKey{}
		}
		selected = key
	}
	return selected
}
