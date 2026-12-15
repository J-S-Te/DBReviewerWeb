package filingaudit

import (
	"slices"
	"strings"
)

// settleConclusionPlaceholders 用途 以已完成或已定位的同范围回执收口覆盖占位。
// 参数 items 为候选结论，passed 为已通过与不适用的检查点索引。
// 返回值 保留具体待核和独立位置，去掉已被同一事实解释的占位。
func settleConclusionPlaceholders(items []AuditConclusion, passed map[checkedConclusionScope][]AuditConclusion) []AuditConclusion {
	byScope := make(map[checkedConclusionScope][]int)
	for i, item := range items {
		key := conclusionCheckpointScope(item)
		if key.scope != "" && key.check != "" && !item.placeholder {
			byScope[key] = append(byScope[key], i)
		}
	}
	hidden := make([]bool, len(items))
	for index, item := range items {
		if !item.placeholder || item.Conclusion != "pending" {
			continue
		}
		key := conclusionCheckpointScope(item)
		if slices.ContainsFunc(passed[key], func(candidate AuditConclusion) bool {
			return conclusionResolvesPlaceholder(candidate, item)
		}) {
			hidden[index] = true
			continue
		}
		matches := slices.DeleteFunc(slices.Clone(byScope[key]), func(i int) bool {
			return !conclusionResolvesPlaceholder(items[i], item)
		})
		if len(matches) == 1 {
			prior := &items[matches[0]]
			retainPlaceholderLocations(prior, item)
			hidden[index] = true
		}
	}
	kept := items[:0]
	for index, item := range items {
		if !hidden[index] {
			kept = append(kept, item)
		}
	}
	return kept
}

// conclusionPublicationScopes 用途 对齐持久化问题与本批已登记的检查范围。
// 参数 coverage 为回执与缺口账本，包含已有的公开发布键。
// 返回值 发布键对应的唯一范围，存在歧义时不外推归属。
func conclusionPublicationScopes(coverage *Coverage) map[string]string {
	scopes := make(map[string]string)
	add := func(key, scope string) {
		if key == "" || scope == "" {
			return
		}
		if prior, exists := scopes[key]; exists && prior != scope {
			scope = ""
		}
		scopes[key] = scope
	}
	for _, check := range coverage.Subchecks {
		add(check.PublicationKey, check.ScopeKey)
	}
	for _, gap := range coverage.Gaps {
		add(gap.PublicationKey, gap.SubcheckScopeKey)
	}
	return scopes
}

type checkedConclusionScope struct {
	rule, check, scope string
}

// conclusionCheckpointScope 用途 将各通道的具体检查点关联到同一核验范围。
// 参数 item 为有检查点归属的结论。
// 返回值 带业务规则、标准检查点以及原检查范围的标识。
func conclusionCheckpointScope(item AuditConclusion) checkedConclusionScope {
	return checkedConclusionScope{auditConclusionRule(item), settledSemanticCheckKey(item.CheckKey), item.checkpointScope}
}

// conclusionScopesConflict 用途 阻止共享原件位置覆盖另一个已经登记的检查范围。
// 参数 first、second 为进入同批终审的候选结论。
// 返回值 两个范围均已登记且互不相同时为真。
func conclusionScopesConflict(first, second AuditConclusion) bool {
	return first.checkpointScope != "" && second.checkpointScope != "" &&
		first.checkpointScope != second.checkpointScope
}

// conclusionResolvesPlaceholder 用途 判断真实回执能否解释同一检查范围内的占位。
// 参数 candidate 为具体回执，item 为同范围的未核占位。
// 返回值 结清或已有足够具体的同源回执时为真。
func conclusionResolvesPlaceholder(candidate, item AuditConclusion) bool {
	if candidate.Conclusion == "not_applicable" {
		return true
	}
	if candidate.Conclusion == "attention" || candidate.Blocker == "execution" {
		return false
	}
	located := slices.ContainsFunc(item.Evidence, hasPhysicalReviewLocation)
	if located && candidate.Conclusion == "pending" &&
		!slices.ContainsFunc(candidate.Evidence, hasPhysicalReviewLocation) {
		return true
	}
	return slices.ContainsFunc(candidate.Evidence, func(ref Evidence) bool {
		if !hasPhysicalReviewLocation(ref) {
			return false
		}
		if !located {
			return true
		}
		return slices.ContainsFunc(item.Evidence, func(other Evidence) bool {
			if sameConclusionEvidencePosition(ref, other) {
				return true
			}
			return !other.HasDirectQuote() && ref.HasDirectQuote() && ref.materialKey() == other.materialKey()
		})
	})
}

// retainPlaceholderLocations 用途 保留同范围占位能提供的查阅位置。
// 参数 prior 为具体问题，item 为已被归并的待核占位。
// 返回值 无，非实填的定位线索不会提升为结论证据。
func retainPlaceholderLocations(prior *AuditConclusion, item AuditConclusion) {
	if prior.Conclusion != "pending" {
		return
	}
	for _, ref := range item.Evidence {
		if !hasPhysicalReviewLocation(ref) || slices.ContainsFunc(prior.Evidence, func(proof Evidence) bool {
			return sameConclusionEvidencePosition(proof, ref) || proof.HasDirectQuote()
		}) {
			continue
		}
		ref.Quote, ref.HighlightSnippet = "", ""
		prior.ReviewLocations = mergeIssueReviewLocations(prior.ReviewLocations,
			[]IssueReviewLocation{{Evidence: ref, Label: "查阅位置"}})
	}
	prior.ReviewLocations = mergeIssueReviewLocations(prior.ReviewLocations, item.ReviewLocations)
}

// summaryIssueContent 用途 从旧版汇总批注提取用于判断状态的业务句子。
// 参数 message 为规则生成的摘要，可能带原件名称前缀。
// 返回值 去掉原件名称前缀的文本。
func summaryIssueContent(message string) string {
	if name, body, ok := strings.Cut(message, "："); ok {
		name = strings.ToLower(strings.TrimSpace(name))
		for _, ext := range []string{".docx", ".doc", ".pdf"} {
			if strings.HasSuffix(name, ext) {
				return strings.TrimSpace(body)
			}
		}
	}
	return message
}

// summaryClauseKey 用途 去掉平台添加的状态和尾部句号，保留小数点、标识符和否定词。
// 参数 text 为规则回执或待核摘要中的完整分句。
// 返回值 同规则内用于精确匹配的文本。
func summaryClauseKey(text string) string {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "【待核实】"))
	return strings.TrimSuffix(text, "。")
}

// resolveSummaryCopies 用途 避免无出处摘要把已核字段降级或复制有坐标的同一待核。
// 参数 issues、checks 为本轮问题和原始子项，docs 用于排除多对象归属歧义。
// 返回值 去掉单对象、唯一同规则同内容实证副本后的问题，不改变原切片。
func resolveSummaryCopies(issues []Issue, checks []AuditSubcheck, docs []Document) []Issue {
	forms, reports := splitFormReports(docs)
	if len(docs) == 0 || len(forms) > 1 || len(reports) > 1 || hasAmbiguousObjectNumbers(docs) {
		return issues
	}
	type fact struct{ rule, reason string }
	seen := map[fact]string{}
	for _, check := range checks {
		if check.Key == "" || check.Message == "" || !slices.ContainsFunc(check.Evidence, func(ref Evidence) bool { return hasPhysicalReviewLocation(ref) && ref.HasDirectQuote() }) {
			continue
		}
		// 摘要生成时按分号、换行拆分，回执同时登记完整内容和独立分句。
		for _, line := range append(protectionMessageLines(check.Message), check.Message) {
			key := fact{check.RuleID, summaryClauseKey(line)}
			if key.reason == "" {
				continue
			}
			id := check.Key + "|" + check.ScopeKey
			if prior, ok := seen[key]; ok && prior != id {
				id = ""
			}
			seen[key] = id
		}
	}
	return slices.DeleteFunc(slices.Clone(issues), func(issue Issue) bool {
		if issue.Source != "summary" || issue.Status != "pending" || issue.TerminalFinding || issue.CheckKey != "" || issue.Field != "" || HasDirectQuote(issue.Evidence) {
			return false
		}
		return seen[fact{issue.RuleID, summaryClauseKey(summaryIssueContent(issue.Message))}] != ""
	})
}
