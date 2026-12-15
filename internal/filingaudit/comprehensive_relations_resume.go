package filingaudit

import "slices"

// RelationWindowReceipt 只索引已有的连续验收明细，校验摘要绑定本窗和明细内容。
type RelationWindowReceipt struct {
	Start  int    `json:"start"`
	Rounds int    `json:"rounds,omitempty"`
	Count  int    `json:"count"`
	Digest string `json:"digest,omitempty"`
	// 只对核验通过且明确基于前因后果的关系保存来源序号，用于同窗客体、程度的补证。
	ImpactSources map[string][2]string `json:"impactSources,omitempty"`
}

// relationWindowPlan 仅在本轮内存中保留原文，调度顺序与发布顺序分离。
type relationWindowPlan struct {
	owner, key string
	rounds     int
	window     relationWindow
	items      map[string]ComprehensiveItem
	current    ComprehensiveReview
	failures   []relationQuoteFailure
}

// planRelationReview 用途 按当前材料重新组窗，绑定审核档案、对象、同组原件和完整请求范围。
// 参数 objects 为本轮对象，out 接收客观范围限制，first 为首轮记录，prior 为同批跨章检查点。
// 返回值 按材料原始顺序排列的窗口及复用明细，未配对材料不参与跨对象核对。
func (d *ModelClient) planRelationReview(objects []semanticObject, out *ComprehensiveReview, first *Coverage,
	prior *ComprehensiveReview,
) []*relationWindowPlan {
	focus := relationFocus(first)
	profile := d.Profile()
	var plans []*relationWindowPlan
	for _, obj := range objects {
		if obj.unresolved {
			out.limit("存在归属不明的材料，未跨对象比对。")
			continue
		}
		windows := d.relationWindows(obj, out, focus)
		if len(windows) == 0 {
			continue
		}
		scope, err := fingerprint(profile, obj.id, obj.documents)
		if err != nil {
			out.limit("跨章材料无法编码，未能核对该对象。")
			continue
		}
		for _, window := range windows {
			key, err := fingerprint(scope, window, window.incomplete)
			if err != nil {
				out.limit(window.subjects() + " · 跨章证据无法编码。")
				continue
			}
			plan := &relationWindowPlan{owner: obj.id, key: key, window: window}
			plan.resumeItems(prior)
			plans = append(plans, plan)
		}
	}
	return plans
}

// resumeItems 用途 仅恢复本窗已通过验证的跨章明细，损坏、越界或错版的索引不能跳过复核。
// 参数 previous 为上一轮内部检查点，可为空。
// 返回值 无，已核或待核明细独立复制到本窗计划中。
func (plan *relationWindowPlan) resumeItems(previous *ComprehensiveReview) {
	plan.items = make(map[string]ComprehensiveItem)
	plan.window.accepted = make(map[reviewRelation][]relationSource)
	if previous == nil || previous.Published || previous.Status != "partial" {
		return
	}
	receipt := previous.RelationWindows[plan.key]
	plan.rounds = max(0, receipt.Rounds)
	if receipt.Start < 0 || receipt.Count <= 0 || receipt.Count > len(plan.window.Pairs) ||
		receipt.Start > len(previous.Items)-receipt.Count {
		return
	}
	items := previous.Items[receipt.Start : receipt.Start+receipt.Count]
	digest, err := fingerprint(plan.key, items, receipt.ImpactSources)
	if err != nil || digest != receipt.Digest {
		return
	}
	for _, item := range items {
		if item.ObjectID == plan.owner && (item.Status == "checked" || item.Status == "pending") {
			item.Evidence = slices.Clone(item.Evidence)
			plan.items[item.Key] = item
		}
	}
	for _, pair := range plan.window.Pairs {
		ids, ok := receipt.ImpactSources[pair.Key]
		item := plan.items[pair.Key]
		if !ok || pair != pair.consequence() || item.Status != "checked" || len(item.Evidence) != 2 {
			continue
		}
		impact := relationReceipt{
			Key: pair.Key, Result: "consistent", Basis: "impact",
			Left: aiCitation{ids[0], item.Evidence[0].Quote}, Right: aiCitation{ids[1], item.Evidence[1].Quote},
		}
		if chain, reason := plan.window.evidenceChain(pair, impact, nil); reason == "" {
			plan.window.accepted[pair] = chain
		}
	}
}

// missingPairs 用途 保留完整的本窗来源上下文，仅向模型索要尚未取得有效回执的关系。
// 参数 items 为本窗已验收明细，包含证据有效但仍须人工判断的关系。
// 返回值 具有相同原文及章节边界的待审子集，原窗口不变。
func (w relationWindow) missingPairs(items map[string]ComprehensiveItem) relationWindow {
	w.Pairs = slices.DeleteFunc(slices.Clone(w.Pairs), func(pair reviewRelation) bool {
		_, ok := items[pair.Key]
		return ok
	})
	return w
}

// appendTo 用途 按首次核验顺序合并本窗新旧明细，不复制旧的执行失败原因。
// 参数 out 为接收本窗结果的跨章检查点。
// 返回值 无，仍有送审关系缺少回执时标记可续审。
func (plan *relationWindowPlan) appendTo(out *ComprehensiveReview) {
	for _, reason := range plan.current.Limitations {
		out.limit(reason)
	}
	for _, item := range plan.current.Items {
		plan.items[item.Key] = item
	}
	start := len(out.Items)
	for _, pair := range plan.window.verificationOrder() {
		if item, ok := plan.items[pair.Key]; ok {
			out.Items = append(out.Items, item)
		}
	}
	added := out.Items[start:]
	receipt := RelationWindowReceipt{Start: start, Count: len(added), Rounds: plan.rounds}
	if len(plan.window.accepted) > 0 {
		receipt.ImpactSources = make(map[string][2]string)
		for pair, chain := range plan.window.accepted {
			receipt.ImpactSources[pair.Key] = [2]string{chain[0].SourceID, chain[1].SourceID}
		}
	}
	if len(added) != 0 {
		digest, err := fingerprint(plan.key, added, receipt.ImpactSources)
		if err != nil {
			out.limit(plan.window.subjects() + " · 跨章回执无法编码。")
			receipt.Count = 0
		} else {
			receipt.Digest = digest
		}
	}
	out.RelationWindows[plan.key] = receipt
	if receipt.Count != len(plan.window.Pairs) {
		out.RelationRetryable = true
	}
}
