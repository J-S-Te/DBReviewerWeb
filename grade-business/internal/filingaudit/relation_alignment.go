package filingaudit

import (
	"slices"
	"strings"
)

// isolateInterest 用途 将同段中独立的客体句和后果句分别绑定原文，不能拆开同一句话充当两份事实。
// 参数 pair 为计划关系，r 为本分项客体回执，left、effect 为已逐字核验的原始引文。
// 返回值 唯一独立且重新通过角色检查的客体引文，歧义时保留原引文供重复检查。
func (w relationWindow) isolateInterest(pair reviewRelation, r relationReceipt, left, effect relationSource) relationSource {
	if left.SourceID != effect.SourceID || !strings.Contains(left.ref.Quote, effect.ref.Quote) {
		return left
	}
	clauses := strings.FieldsFunc(left.ref.Quote, func(c rune) bool { return strings.ContainsRune("。；;！？!?", c) })
	if len(clauses) != 2 {
		return left
	}
	for i, clause := range clauses {
		if strings.TrimSpace(clauses[1-i]) != strings.Trim(strings.TrimSpace(effect.ref.Quote), "。；;！？!?") ||
			relationEffect(clause) || relationSubject.MatchString(clauses[1-i]) {
			continue
		}
		if narrowed, reason := w.quote(pair, pair.Left, aiCitation{r.Left.SourceID, clause}); reason == "" {
			return narrowed
		}
	}
	return left
}

// validRelationResult 用途 在调整引文前和最终验收时使用同一结论枚举。
// 参数 result 为模型返回的单项复核状态。
// 返回值 允许处理的有效状态返回真。
func validRelationResult(result string) bool {
	return slices.Contains([]string{"consistent", "scope_difference", "unsupported", "conflict", "uncertain"}, result)
}

// alignImpact 用途 在程度错占后果位置时只借用同窗同分项完整四段证据里的后果，重新验证并强制待核。
// 参数 pair 为计划关系，r 为当前前因后果回执，rows 为本轮全部回执。
// 返回值 可人工复核的修正引文，缺少唯一同源证据时保持原回执交给常规验收。
func (w relationWindow) alignImpact(pair reviewRelation, r relationReceipt, rows []relationReceipt) relationReceipt {
	if (pair != businessConsequence && pair != serviceConsequence) || r.Basis != "impact" || w.incomplete[pair.Key] ||
		!validRelationResult(r.Result) ||
		relationEffect(r.Right.Quote) || !degreePhrase.MatchString(r.Right.Quote) {
		return r
	}
	for _, peer := range w.Pairs {
		if peer == pair || peer.consequence() != pair || w.incomplete[peer.Key] {
			continue
		}
		other, ok := uniqueRelationReceipt(rows, peer.Key)
		if !ok || other.Right != r.Right || other.Scope.SourceID != r.Left.SourceID ||
			!strings.Contains(r.Left.Quote, other.Scope.Quote) {
			return r
		}
		if _, reason := w.evidenceChain(peer, other, nil); reason != "" {
			return r
		}
		r.Right = other.Effect
		r.Result = "uncertain"
		return r
	}
	return r
}

// uniqueRelationReceipt 用途 仅接受当前计划键对应的唯一回执，禁止任取第一条。
// 参数 rows 为模型原始回执，key 为计划项标识。
// 返回值 匹配回执及其是否存在且唯一。
func uniqueRelationReceipt(rows []relationReceipt, key string) (relationReceipt, bool) {
	var result relationReceipt
	found := false
	for _, row := range rows {
		if row.Key != key {
			continue
		}
		if found {
			return relationReceipt{}, false
		}
		result, found = row, true
	}
	return result, found
}
