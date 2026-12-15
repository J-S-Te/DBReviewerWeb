package filingaudit

import (
	"fmt"
	"slices"
	"strings"
)

// publishComprehensive 用途 将新增的实质疑点纳入可复核结论，字段回执仍由原管线发布。
// 参数 cards 是已归并的主审卡，index 为当前批次的原件索引。
// 返回值 保留既有复核标识并补齐跨章、逐类数据、个人权益论证及同图疑点的卡片。
func (r *ComprehensiveReview) publishComprehensive(cards []AuditConclusion, index conclusionSourceIndex) []AuditConclusion {
	if r == nil {
		return cards
	}
	r.Published = true
	seen := make(map[string]bool)
	for _, row := range groupedDataPublications(r.Items) {
		if row.Status != "pending" && row.Status != "defect" && !row.personalAdvice() {
			continue
		}
		rule, title := row.publicationTarget()
		if rule == "" {
			continue
		}
		refs := index.bindEvidence(row.Evidence)
		if !row.reviewable(refs) || strings.TrimSpace(row.Message) == "" {
			r.limit(maskPersonalData(title) + "缺少可定位的核对依据，未形成可复核结论。")
			continue
		}
		id := row.publicationID(refs)
		if seen[id] {
			continue
		}
		seen[id] = true
		domain, label := auditConclusionDomain(rule)
		card := AuditConclusion{ID: id, Domain: domain, DomainLabel: label, Title: maskPersonalData(title),
			CheckKey: row.Key, RuleIDs: []string{rule}, Sources: []string{"全面审核"}, Conclusion: row.Status,
			ScopeKey: row.ObjectID, Reason: maskPersonalData(row.Message), Evidence: refs, qualityFactConflict: true, storageGapOnly: row.storageGapOnly}
		if row.storageGapOnly && len(refs) >= 2 {
			// 取证层已将表六值和报告原句放在前两位，保留其余同格多选。
			card.preferredEvidence = slices.Clone(refs[:2])
			for _, ref := range refs[2:] {
				if ref.materialKey() == refs[0].materialKey() && conditionalSelectedOption.MatchString(ref.Quote) {
					card.preferredEvidence = append(card.preferredEvidence, ref)
				}
			}
		}
		if row.Domain == "topology" && !strings.Contains(card.Reason, maskPersonalData(row.Subject)) {
			card.Reason = maskPersonalData(row.Subject) + " · " + card.Reason
		}
		if !row.mergeExisting(cards, card) {
			cards = append(cards, card)
		}
	}
	return consolidateStorageReviews(cards)
}

// groupedDataPublications 用途 将同表、同清单、同一地点缺口合为一个复核任务，保留逐类明细。
// 参数 items 为所有对象尚未发布的原始核对结果。
// 返回值 独立的发卡列表，不修改原始核对内容。
func groupedDataPublications(items []ComprehensiveItem) []ComprehensiveItem {
	result := make([]ComprehensiveItem, 0, len(items))
	groups := make(map[string]int)
	names := make(map[int][]string)
	for _, row := range items {
		if row.Domain != "data" || row.Key != filingReportDataPair || row.Status != "pending" ||
			!row.storageGapOnly && !strings.HasPrefix(row.Message, detailedGradeMatch+"，报告 R04未能唯一确认") || len(row.Evidence) < 2 ||
			row.Evidence[0].WordAnchor.Table == 0 || !separateMaterialSources(row.Evidence[0], row.Evidence[1]) {
			result = append(result, row)
			continue
		}
		// 忽略类别名后，同对象、同表且全部证据和核对结果一致才属于共同地点缺口。
		common := row
		common.Subject = ""
		key := common.publicationID(row.Evidence)
		if index, ok := groups[key]; ok {
			if !slices.Contains(names[index], row.Subject) {
				names[index] = append(names[index], row.Subject)
			}
			continue
		}
		groups[key] = len(result)
		names[len(result)] = []string{row.Subject}
		result = append(result, row)
	}
	for index, subjects := range names {
		if len(subjects) > 1 {
			result[index].Subject = fmt.Sprintf("%d 类数据的主存储位置", len(subjects))
			message := strings.Replace(result[index].Message, "该类数据", "这些数据", 1)
			if len(subjects) > 3 {
				result[index].Message = result[index].Subject + "待核。" + message
			} else {
				result[index].Message = strings.Join(subjects, "、") + "。" + message
			}
		}
	}
	return result
}

// personalAdvice 用途 限定只新增有独立依据的个人权益论证建议，不开放其他明细发卡。
// 参数 无。
// 返回值 是否为个人权益论证建议。
func (row ComprehensiveItem) personalAdvice() bool {
	return row.Domain == "privacy" && row.Key == personalImpactKey && row.Status == "attention"
}

// publicationTarget 用途 只发布独立复核维度与有据的个人权益建议，不重复发布首轮子项和论证摘录。
// 参数 无。
// 返回值 所属业务规则和具体标题，已有主审路径的项返回空值。
func (row ComprehensiveItem) publicationTarget() (string, string) {
	switch row.Domain {
	case "privacy":
		if row.personalAdvice() {
			return "protection_level", row.Subject
		}
	case "data":
		return carriedDataRuleID, "表六与报告 R04 · " + row.Subject
	case "topology":
		return "assets", "拓扑资产与 R02 对照"
	case "consistency", "reasoning":
		if !slices.ContainsFunc(reviewRelations, func(pair reviewRelation) bool { return pair.Key == row.Key }) {
			return "", ""
		}
		switch row.Key {
		case "business_data", "deployment_storage":
			return carriedDataRuleID, row.Subject
		case "responsibility":
			return "responsible_entity", row.Subject
		case "service_boundary":
			return "business_description", row.Subject
		default:
			return "protection_level", row.Subject
		}
	}
	return "", ""
}

// reviewable 用途 检查绑定原件后是否仍能回查该类核对的必要依据。
// 参数 refs 为绑定后的证据。单侧缺项允许定位已有的一侧。
// 返回值 可回查为真，跨章至少有同报告的两处独立引文，因果链和边界待核可携带补充论据。
func (row ComprehensiveItem) reviewable(refs []Evidence) bool {
	if len(refs) == 0 {
		return false
	}
	if row.Domain == "topology" {
		ref := refs[0]
		return ref.AttachmentID != "" && ref.Location != "" && (ref.Kind == "image" || ref.Kind == "image_location")
	}
	for _, ref := range refs {
		if ref.AttachmentID == "" || !ref.HasDirectQuote() || !hasPhysicalReviewLocation(ref) {
			return false
		}
	}
	if row.Domain == "data" {
		return row.Status == "pending" || len(refs) >= 2 && separateMaterialSources(refs[0], refs[1])
	}
	if len(refs) != 2 {
		switch row.Key {
		case "service_boundary":
			// 仅限同报告边界待核，第三处必须是独立可定位的直接用户陈述。
			if row.Status != "pending" || (len(refs) != 3 && len(refs) != 4) || !actualServiceUser(refs[2].Quote) ||
				sameCausalLocation(refs[0], refs[2]) || sameCausalLocation(refs[1], refs[2]) {
				return false
			}
			// 四处时首条是直接接入原句，末条为另段的原始边界，不能将普通设备连接当入口。
			if len(refs) == 4 {
				route, _ := directUserRoute(refs[0].Quote)
				if route == "" || sameCausalLocation(refs[0], refs[3]) ||
					!(relationPerimeter.MatchString(refs[3].Quote) || declaredNetworkScope.MatchString(refs[3].Quote)) {
					return false
				}
			}
		case "business_consequence", "service_consequence", "business_interest", "service_interest":
			if len(refs) < 3 || len(refs) > 4 {
				return false
			}
		default:
			return false
		}
	}
	for i, ref := range refs {
		if ref.materialKey() != refs[0].materialKey() {
			// 仅服务对象存疑允许在报告的两处证据后补入已配对表二的内部人员选项。
			if row.Key == "service_consequence" && row.Status == "pending" &&
				i == 2 && len(refs) == 3 && internalAudienceSelection(ref.Quote) != "" {
				continue
			}
			return false
		}
		for _, prior := range refs[:i] {
			if prior.Location == ref.Location && prior.Quote == ref.Quote {
				return false
			}
		}
	}
	return true
}

// publicationID 用途 隔离不同对象、同段不同数据和不同图像的复核决定。
// 参数 refs 为按原始对照顺序绑定的证据。
// 返回值 不含业务原文的稳定批注标识。
func (row ComprehensiveItem) publicationID(refs []Evidence) string {
	parts := []string{row.ObjectID, row.Domain, row.Key, row.Subject, row.Status, row.Message}
	for _, ref := range refs {
		parts = append(parts, ref.AttachmentID, ref.FileName, ref.ScopeID, ref.Location, ref.VisualRegionID, ref.Quote)
	}
	return "comprehensive:" + usageDigest([]byte(strings.Join(parts, "\x00")))
}

// mergeExisting 用途 保留同图一张待核卡，复用已有同类别、同位置的确定性结论。
// 参数 cards 为已发布卡片，next 为本条明细生成的候选卡。
// 返回值 已有卡片接收该条事实时为真。
func (row ComprehensiveItem) mergeExisting(cards []AuditConclusion, next AuditConclusion) bool {
	if row.Domain != "topology" && row.Domain != "data" {
		return false
	}
	for i := range cards {
		prior := &cards[i]
		if prior.Conclusion != next.Conclusion || !slices.Contains(prior.RuleIDs, next.RuleIDs[0]) {
			continue
		}
		if strings.HasPrefix(prior.ID, "comprehensive:") && (row.Domain == "data" || prior.ScopeKey != row.ObjectID) {
			continue
		}
		if row.Domain == "topology" {
			image := next.Evidence[0]
			key := topologyWarningKey{image.materialKey(), image.Location, image.VisualRegionID}
			if topologyConclusionImage(*prior, map[topologyWarningKey]bool{key: true}) != key {
				continue
			}
			if next.Conclusion == "defect" && !strings.Contains(prior.Reason, row.Subject) {
				continue
			}
			if !strings.Contains(prior.Reason, next.Reason) {
				mergeTopologyCardNotice(prior, next)
			}
			return true
		}
		if prior.CheckKey != next.CheckKey || !(strings.HasSuffix(prior.Title, " · "+row.Subject) ||
			strings.Contains(prior.Reason, "“"+row.Subject+"”") || strings.HasPrefix(prior.Reason, row.Subject+"：")) {
			continue
		}
		// 同一表六值格和报告原句已由本地分级规则发布，保留其依据并补充详细出处。
		if len(next.Evidence) >= 2 && len(prior.Evidence) == 2 &&
			sameEvidenceLocationSet(prior.Evidence, next.Evidence[:2]) &&
			strings.Contains(prior.Reason, "数据级别不一致") && strings.Contains(next.Reason, "级别不一致") {
			prior.Evidence = appendUniqueEvidence(prior.Evidence, next.Evidence...)
			prior.Title = next.Title
			prior.Sources = append(prior.Sources, next.Sources...)
			return true
		}
		if !sameEvidenceLocationSet(prior.Evidence, next.Evidence) &&
			!(row.Status == "defect" && len(next.Evidence) >= 2 && sameEvidenceLocationSet(prior.Evidence, next.Evidence[:2])) {
			continue
		}
		if strings.TrimPrefix(prior.Reason, row.Subject+"：") == next.Reason || row.Status == "defect" {
			return true
		}
	}
	return false
}

// NeedsPublication 用途 识别历史批次中留在明细、尚未进入统一发布的独立待核或个人权益建议。
// 参数 无。
// 返回值 有待重新发布的疑点时为真，不回写历史快照。
func (r *ComprehensiveReview) NeedsPublication() bool {
	return r != nil && !r.Published && slices.ContainsFunc(r.Items, func(row ComprehensiveItem) bool {
		if row.Status != "pending" && !row.personalAdvice() {
			return false
		}
		rule, _ := row.publicationTarget()
		return rule != ""
	})
}

// processingOnly 用途 防止把数据处理活动当成可与部署环境核对的具体存储地点。
// 参数 text 为模型引用的承载数据原句。
// 返回值 只描述活动且未给出地点时为真。
func processingOnly(text string) bool {
	return storageProcessingClause(text) != "" && reportStorageClause(text) == "" && !reportStoragePlace.MatchString(text)
}

// storageReviewOwner 用途 限定存储缺证的归并对象，排除历史意见、人工判定及范围不明的结论。
// 参数 card 为表六与报告的对照卡。
// 返回值 有唯一对象和明确主存储缺证依据时为真。
func storageReviewOwner(card AuditConclusion) bool {
	return card.Conclusion == "pending" && card.CheckKey == filingReportDataPair &&
		!card.CarriedOver && !card.Quality && card.Conflict == "" && card.owner != ambiguousObjectOwner &&
		!slices.Contains(card.Sources, "human") && strings.HasPrefix(card.ID, "comprehensive:") &&
		card.ScopeKey != "" && (card.storageGapOnly || strings.Contains(card.Reason, detailedGradeMatch+"，报告 R04未能唯一确认"))
}

// consolidateStorageReviews 用途 将同一地点缺证的各条回执归入唯一可定位的表六对照卡。
// 参数 cards 为已绑定原文但尚未按阅读顺序重排的终审卡片。
// 返回值 保留独立问题和完整证据的卡片，原始子项明细不变。
func consolidateStorageReviews(cards []AuditConclusion) []AuditConclusion {
	var masters []int
	for i, card := range cards {
		if storageReviewOwner(card) {
			masters = append(masters, i)
		}
	}
	if len(masters) == 0 {
		return cards
	}
	merged := make(map[int]int)
	for i, card := range cards {
		if card.Conclusion != "pending" || card.owner == ambiguousObjectOwner {
			continue
		}
		for _, target := range masters {
			if !sameStorageReview(cards[target], card) {
				continue
			}
			if _, exists := merged[i]; exists {
				delete(merged, i)
				break
			}
			merged[i] = target
		}
	}
	for i, card := range cards {
		if target, ok := merged[i]; ok {
			dst := &cards[target]
			mergeConclusionSources(dst, card)
			dst.Sources = appendUniqueStrings(dst.Sources, card.Sources...)
			dst.RuleIDs = appendUniqueStrings(dst.RuleIDs, card.RuleIDs...)
			if card.CheckKey == "deployment_storage" {
				dst.preferredEvidence = append(dst.preferredEvidence, card.Evidence[0])
				dst.Reason += "R02 的部署环境仅供参照，不能单独证明主存储地点。"
			}
		}
	}
	result := cards[:0]
	for i, card := range cards {
		if _, ok := merged[i]; !ok {
			result = append(result, card)
		}
	}
	return result
}

// sameStorageReview 用途 验证待并入的各条结论确实指向同一处存储位置缺证。
// 参数 master 是逐类表六对照结论，other 为同一批次的其他卡片。
// 返回值 仅位置缺口、具备共有的物理原件依据且无独立冲突时为真。
func sameStorageReview(master, other AuditConclusion) bool {
	shared := func(ref Evidence) bool {
		return ref.AttachmentID != "" && ref.HasDirectQuote() && slices.ContainsFunc(master.Evidence, func(prior Evidence) bool {
			return sameConclusionEvidencePosition(prior, ref)
		})
	}
	if slices.Contains(other.Sources, "human") || other.Quality || other.Conflict != "" || other.CarriedOver {
		return false
	}
	switch other.CheckKey {
	case "":
		// 无字段编号的摘要必须有同一处可回查的报告原文。
		return other.Reason == carriedStorageGeneric && slices.Equal(other.RuleIDs, []string{carriedDataRuleID}) &&
			slices.Contains(other.Sources, "summary") && len(other.Evidence) == 1 && len(master.Evidence) > 1 &&
			separateMaterialSources(master.Evidence[0], other.Evidence[0]) && issueTextCites(master.Evidence, other.Evidence[0])
	case filingReportDataPair:
		if !carriedPairOnlyStorageGap(other.Reason) || len(master.Evidence) < 2 {
			return false
		}
		var form, report bool
		for _, ref := range other.Evidence {
			if shared(ref) {
				form = form || ref.AttachmentID == master.Evidence[0].AttachmentID
				report = report || ref.AttachmentID == master.Evidence[1].AttachmentID
			}
		}
		return form && report && separateMaterialSources(master.Evidence[0], master.Evidence[1])
	case "report_data_storage_location":
		if (other.Reason != processingLocationGap && other.Reason != carriedStorageGeneric) || len(other.Evidence) == 0 {
			return false
		}
		// 同一原段可同时来自子项、缺口和汇总，不能按回执条数认定为独立问题。
		refs := deduplicateEvidence(other.Evidence, false)
		return len(refs) == 1 && shared(refs[0])
	case "deployment_storage":
		return master.ScopeKey == other.ScopeKey && len(other.Evidence) == 2 &&
			processingOnly(other.Evidence[1].Quote) && shared(other.Evidence[1])
	}
	return false
}
