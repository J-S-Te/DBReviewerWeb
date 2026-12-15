package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

// bilateralTextPair 用途 检查两份不同原件上都有可定位的直接文字引文。
// 参数 refs 为一项结论的证据。
// 返回值 每份原件各有一条直接证据时为真。
func bilateralTextPair(refs []Evidence) bool {
	return len(refs) == 2 && separateMaterialSources(refs[0], refs[1]) &&
		!slices.ContainsFunc(refs, func(ref Evidence) bool {
			return ref.AttachmentID == "" || ref.Location == "" || ref.Kind != "" || !ref.HasDirectQuote()
		})
}

// sameBilateralFact 用途 按两份原件的物理范围和连续引文核对同一事实，允许引用顺序及上下文长度不同。
// 参数 left、right 为两个回执的双侧原文。
// 返回值 两侧均可一一对应时为真，不用附件名、同段其他文字或单侧引文代替。
func sameBilateralFact(left, right []Evidence) bool {
	if !bilateralTextPair(left) || !bilateralTextPair(right) {
		return false
	}
	for _, a := range left {
		if !slices.ContainsFunc(right, func(b Evidence) bool {
			if b.materialKey() != a.materialKey() || b.Location != a.Location || a.PDFAnchor != b.PDFAnchor ||
				a.WordAnchor != b.WordAnchor && (!originalWordParagraph.MatchString(a.Location) ||
					!compatibleIssueWordAnchor(a.WordAnchor, b.WordAnchor)) {
				return false
			}
			x, y := strings.TrimSpace(a.Quote), strings.TrimSpace(b.Quote)
			return strings.Contains(x, y) || strings.Contains(y, x)
		}) {
			return false
		}
	}
	return true
}

// coalesceNameAliases 用途 旧数学核对与核心名称检查指向同一双侧原文时使用正式检查点。
// 参数 items 为多来源回执，docs 为本批原件身份清单。
// 返回值 仅移除有唯一同状态正式回执的旧别名。
func coalesceNameAliases(items []AuditSubcheck, docs []Document) []AuditSubcheck {
	var canonical []AuditSubcheck
	for _, item := range items {
		if item.RuleID == SystemInformationRuleID && item.Key == "core_object_name" && !item.partial &&
			(item.Status == "issue_found" || item.Status == "checked") && bilateralTextPair(item.Evidence) {
			canonical = append(canonical, item)
		}
	}
	if len(canonical) == 0 {
		return items
	}
	index := conclusionSourceIndex{materials: conclusionMaterials(docs)}
	return slices.DeleteFunc(items, func(item AuditSubcheck) bool {
		if item.RuleID != SystemInformationRuleID || item.Key != "math_entity_alignment:system_name" || item.partial {
			return false
		}
		refs := index.bind(item.Evidence)
		hits := 0
		for _, current := range canonical {
			if item.Status == current.Status && sameBilateralFact(refs, index.bind(current.Evidence)) {
				hits++
			}
		}
		return hits == 1
	})
}

// groundedBilateralObstacle 用途 识别已有双侧原文的业务待核或缺陷，局部待核标记不能撤销事实。
// 参数 item 为本地或模型的字段回执。
// 返回值 双侧可回查且不是占位提醒时为真，技术未完成项独立保留。
func groundedBilateralObstacle(item AuditSubcheck) bool {
	if item.Key == "" || (item.Status != "insufficient_evidence" && item.Status != "issue_found") ||
		isFieldReceiptPlaceholder(item.Key, item.Message) {
		return false
	}
	if !bilateralTextPair(item.Evidence) {
		return item.Key == interconnectionConsistencyField && len(item.Evidence) > 2 && peerVerdict(item.Evidence) != ""
	}
	return !item.partial || hasPhysicalReviewLocation(item.Evidence[0]) && hasPhysicalReviewLocation(item.Evidence[1])
}

// settleBilateralResults 用途 优先保留双侧原件支持的矛盾或待核，避免另一审核范围的通过覆盖同一事实。
// 参数 checks 为规则摘要，coverage 为原子回执和执行状态，docs 为本批原件。
// 返回值 无，其他原件、不同表格及独立技术失败均保留。
func settleBilateralResults(checks []Result, coverage *Coverage, docs []Document) {
	if coverage == nil {
		return
	}
	coverage.Subchecks = coalesceNameAliases(coverage.Subchecks, docs)
	type field struct{ rule, key string }
	identity := func(item AuditSubcheck) field {
		if nameDifferenceKey(item.Key) {
			return field{item.RuleID, "core_object_name"}
		}
		return field{item.RuleID, item.Key}
	}
	unresolved := map[field][]AuditSubcheck{}
	first := map[string]AuditSubcheck{}
	for _, item := range coverage.Subchecks {
		if !groundedBilateralObstacle(item) {
			continue
		}
		if _, exists := first[item.RuleID]; !exists {
			first[item.RuleID] = item
		}
		id := identity(item)
		unresolved[id] = append(unresolved[id], item)
	}
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		if item.Status != "checked" || item.partial {
			return false
		}
		return slices.ContainsFunc(unresolved[identity(item)], func(prior AuditSubcheck) bool {
			if prior.Key == interconnectionConsistencyField && len(prior.Evidence) > 2 {
				return slices.ContainsFunc(prior.Evidence[1:], func(ref Evidence) bool {
					return sameBilateralFact([]Evidence{prior.Evidence[0], ref}, item.Evidence)
				})
			}
			return sameBilateralFact(prior.Evidence, item.Evidence)
		})
	})
	for i := range checks {
		check := &checks[i]
		if check.Status != "pass" {
			continue
		}
		if item, ok := first[check.RuleID]; ok {
			check.Status = "manual"
			check.Message = firstNonEmpty(item.Message, item.Title)
			check.Evidence = appendUniqueEvidence(check.Evidence, item.Evidence...)
		}
	}
	for i := range coverage.RuleExecutions {
		step := &coverage.RuleExecutions[i]
		if _, blocked := first[step.RuleID]; blocked && step.Status == "checked" {
			step.Status = "insufficient_evidence"
		}
	}
}

// nameDifferenceKey 用途 标识同一组表二与报告全名的客观差异。
// 参数 key 为当前或历史检查项标识。
// 返回值 仅名称实值核对返回真，内部格式和其他属性不参与合并。
func nameDifferenceKey(key string) bool {
	return key == "core_object_name" || key == "math_entity_alignment:system_name"
}

var genericNameRecap = regexp.MustCompile(
	`^(?:系统|定级对象)(?:的)?名称(?:存在|有|出现)?(?:明确|明显)?(?:差异|不一致|不同|冲突)$`)

// settleNameRecaps 用途 单对材料已有明确名称差异时，移除重复的无实值模型摘要。
// 参数 check 为系统信息规则，coverage 为同批原子回执，docs 为可核验的原始材料。
// 返回值 无，独立字段、带实值的其他意见、多对象和技术故障不在此处合并。
func settleNameRecaps(check *Result, coverage *Coverage, docs []Document) {
	if check.RuleID != SystemInformationRuleID || coverage == nil || !strings.Contains(check.Message, "名称") {
		return
	}
	forms, reports := splitFormReports(docs)
	if len(forms) != 1 || len(reports) != 1 || hasAmbiguousObjectNumbers(docs) {
		return
	}
	var owner *AuditSubcheck
	for i, item := range coverage.Subchecks {
		if item.RuleID != check.RuleID || !nameDifferenceKey(item.Key) || item.Status != "issue_found" || item.partial ||
			!bilateralTextPair(item.Evidence) {
			continue
		}
		if owner != nil {
			return
		}
		owner = &coverage.Subchecks[i]
	}
	if owner == nil || !slices.ContainsFunc(owner.Evidence, func(ref Evidence) bool { return ref.AttachmentID == forms[0].AttachmentID }) ||
		!slices.ContainsFunc(owner.Evidence, func(ref Evidence) bool { return ref.AttachmentID == reports[0].AttachmentID }) {
		return
	}
	lines := strings.Split(check.Message, "\n")
	kept := slices.DeleteFunc(lines, func(line string) bool { return genericNameRecap.MatchString(auditIssueTextKey(line)) })
	if len(kept) < len(lines) {
		check.Message = firstNonEmpty(strings.Join(kept, "\n"), owner.Message)
	}
}

// reconcileNameCards 用途 将名称差异和同一双侧证据的归属提醒放在一张卡片。
// 参数 cards 为已按事实去重的终审卡片，single 表示没有其他候选对象。
// 返回值 保留有效引文和归属提醒的卡片，不吞并单独检查点或人工意见。
func reconcileNameCards(cards []AuditConclusion, single bool) []AuditConclusion {
	var owners []int
	for i, c := range cards {
		if nameCardOwner(c) {
			owners = append(owners, i)
		}
	}
	remove := map[int]bool{}
	for i, c := range cards {
		if c.Conclusion != "pending" || !slices.Contains(c.RuleIDs, SystemInformationRuleID) || c.Quality || slices.Contains(c.Sources, "human") {
			continue
		}
		if c.CheckKey == "" && single && len(owners) == 1 && len(c.Evidence) == 0 && slices.Equal(c.Sources, []string{"summary"}) &&
			genericNameRecap.MatchString(auditIssueTextKey(c.Reason)) {
			remove[i] = true
		}
		if c.CheckKey != reportConclusionNameField || auditIssueTextKey(c.Reason) != auditIssueTextKey(reportConclusionNameAssociationPending) {
			continue
		}
		for _, index := range owners {
			owner := &cards[index]
			if !sameBilateralFact(owner.Evidence, c.Evidence) {
				continue
			}
			owner.Title = "表二与报告定级对象名称"
			if !strings.Contains(owner.Reason, "是否属于同一") {
				owner.Reason = strings.TrimRight(owner.Reason, "。") + "，请确认两份材料是否属于同一定级对象。"
			}
			for _, source := range c.Sources {
				if !slices.Contains(owner.Sources, source) {
					owner.Sources = append(owner.Sources, source)
				}
			}
			mergeConclusionSources(owner, c)
			remove[i] = true
			break
		}
	}
	kept := cards[:0]
	for i, c := range cards {
		if !remove[i] {
			kept = append(kept, c)
		}
	}
	return kept
}

// nameCardOwner 用途 选取可以承载名称差异的双边原件卡片。
// 参数 c 为已发布或历史卡片。
// 返回值 有明确实值的非人工名称缺陷为真。
func nameCardOwner(c AuditConclusion) bool {
	return c.Conclusion == "defect" && nameDifferenceKey(c.CheckKey) && bilateralTextPair(c.Evidence) &&
		!c.Quality && !slices.Contains(c.Sources, "human")
}

// alignPreviousNameCards 用途 旧批次的一条名称差异曾拆成多个提醒，沿用本批已保留的同源事实。
// 参数 current、previous 分别为本批和上批展示卡片。
// 返回值 用于对账的历史副本。缺少同源缺陷时保留原基线，不合并其他对象或人工意见。
func alignPreviousNameCards(current, previous []AuditConclusion) []AuditConclusion {
	if len(previous) < 2 || len(current) == 0 {
		return previous
	}
	owner := -1
	for i, c := range previous {
		if !nameCardOwner(c) {
			continue
		}
		if owner >= 0 {
			return previous
		}
		owner = i
	}
	if owner < 0 {
		return previous
	}
	refs := previous[owner].Evidence
	single := true
	matches := 0
	for _, batch := range [][]AuditConclusion{previous, current} {
		for _, card := range batch {
			for _, ref := range card.Evidence {
				if ref.AttachmentID != "" && ref.materialKey() != refs[0].materialKey() && ref.materialKey() != refs[1].materialKey() {
					single = false
				}
			}
		}
	}
	for _, card := range current {
		if nameCardOwner(card) && sameBilateralFact(card.Evidence, refs) {
			matches++
		}
	}
	if matches != 1 {
		return previous
	}
	baseline := slices.Clone(previous)
	card := &baseline[owner]
	card.Evidence = slices.Clone(card.Evidence)
	card.ReviewLocations = slices.Clone(card.ReviewLocations)
	card.Sources = slices.Clone(card.Sources)
	return reconcileNameCards(baseline, single)
}
