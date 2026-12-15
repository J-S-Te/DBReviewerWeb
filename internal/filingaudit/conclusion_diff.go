package filingaudit

import (
	"slices"
	"strconv"
	"strings"
)

// ConclusionRecall 保存一个结论类别的跨批次召回统计。
type ConclusionRecall struct {
	Expected int     `json:"expected"`
	Matched  int     `json:"matched"`
	Rate     float64 `json:"rate"`
}

// ConclusionDiff 汇总本次与上一批次的统一结论变化。
type ConclusionDiff struct {
	Unverified      []AuditConclusion           `json:"unverified,omitempty"`
	New             int                         `json:"new"`
	Changed         int                         `json:"changed"`
	Existing        int                         `json:"existing"`
	Fixed           int                         `json:"fixed"`
	PreviousTotal   int                         `json:"previousTotal"`
	CurrentTotal    int                         `json:"currentTotal"`
	Matched         int                         `json:"matched"`
	ConsistencyRate float64                     `json:"consistencyRate"`
	PreviousCounts  map[string]int              `json:"previousCounts"`
	CurrentCounts   map[string]int              `json:"currentCounts"`
	Recalls         map[string]ConclusionRecall `json:"recalls"`
	RecallExpected  int                         `json:"recallExpected"`
	RecallMatched   int                         `json:"recallMatched"`
	RecallRate      float64                     `json:"recallRate"`
}

// ComparePreviousConclusions 用途 发布同版本差异，将消失但未获同范围通过回执的问题单列。
// 参数 previous 为上一成功批次的结论。
// 返回值 无，写回当前批次的结论变化与两组历史事项。
func (c *Coverage) ComparePreviousConclusions(previous []AuditConclusion) {
	previous = alignPreviousNameCards(c.Conclusions, previous)
	previous = alignPreviousEvidenceAliases(c.Conclusions, previous)
	current, missing, diff := CompareAuditConclusions(c.Conclusions, previous)
	c.Conclusions = current
	c.FixedConclusions = nil
	for _, item := range missing {
		if c.CheckpointVerified(auditConclusionRule(item), item.CheckKey, item.Evidence, true) {
			c.FixedConclusions = append(c.FixedConclusions, item)
		} else {
			item.Change = ""
			diff.Unverified = append(diff.Unverified, item)
		}
	}
	diff.Fixed = len(c.FixedConclusions)
	c.ConclusionDiff = &diff
}

// alignPreviousEvidenceAliases 用途 避免同源摘要在去重后被计为已修复或历史漏审。
// 参数 current 为本次发布卡，previous 为同版历史卡。
// 返回值 仅当两批都有唯一且同范围的待核主卡时，过滤历史副本中的重复机器意见。
func alignPreviousEvidenceAliases(current, previous []AuditConclusion) []AuditConclusion {
	if len(previous) < 2 || len(current) == 0 {
		return previous
	}
	match := func(batch []AuditConclusion, alias AuditConclusion) string {
		found := ""
		for _, c := range batch {
			if alias.CheckKey == "" {
				if !storageReviewOwner(c) || !sameStorageReview(c, alias) {
					continue
				}
			} else if !peerReviewOwner(c) || !samePeerQuestion(c, alias) {
				continue
			}
			if found != "" {
				return ""
			}
			found = c.ScopeKey
		}
		return found
	}
	return slices.DeleteFunc(slices.Clone(previous), func(c AuditConclusion) bool {
		if c.Conclusion != "pending" || !(c.CheckKey == "" && c.Reason == carriedStorageGeneric ||
			c.CheckKey == interconnectionConsistencyField && !peerReviewOwner(c)) {
			return false
		}
		scope := match(previous, c)
		return scope != "" && scope == match(current, c)
	})
}

// CheckpointVerified 用途 在重审和材料补正中共用同一范围的结清条件。
// 参数 rule、key 是原规则与检查点，prior 为旧出处，sameRevision 表示附件身份是否保持不变。
// 返回值 唯一通过且没有对应缺口时为真。不同版本只允许相同文件名与子范围接续。
func (c *Coverage) CheckpointVerified(rule, key string, prior []Evidence, sameRevision bool) bool {
	if c == nil || rule == "" || key == "" {
		return false
	}
	var matched *AuditSubcheck
	for i := range c.Subchecks {
		check := &c.Subchecks[i]
		if check.RuleID != rule || check.Key != key {
			continue
		}
		if len(prior) != 0 && !sameDiffMaterial(prior, check.Evidence, sameRevision) {
			continue
		}
		// 仅旧版补正允许无范围的唯一回执接续无出处事项。
		if len(prior) == 0 && (sameRevision || len(check.Evidence) != 0 || check.ScopeKey != "") {
			return false
		}
		if matched != nil || check.Status != "checked" || check.partial {
			return false
		}
		matched = check
	}
	return matched != nil && !slices.ContainsFunc(c.Gaps, func(gap CoverageGap) bool {
		return gap.SubcheckRuleID == rule && (gap.SubcheckKey == "" || gap.SubcheckKey == key) &&
			(gap.SubcheckScopeKey == "" || matched.ScopeKey == "" || gap.SubcheckScopeKey == matched.ScopeKey)
	})
}

// sameDiffMaterial 用途 对齐旧问题的全部原件范围，防止一份共享材料掩盖另一侧对象变化。
// 参数 prior、current 是先后两批证据，sameRevision 表示是否还要匹配原附件 ID。
// 返回值 旧证据的每个文件和子范围均有对应时为真。
func sameDiffMaterial(prior, current []Evidence, sameRevision bool) bool {
	for _, left := range prior {
		if !slices.ContainsFunc(current, func(right Evidence) bool {
			if left.ScopeID != right.ScopeID {
				return false
			}
			if !sameRevision {
				return left.FileName != "" && left.FileName == right.FileName
			}
			return left.AttachmentID != "" && left.AttachmentID == right.AttachmentID &&
				(left.FileName == "" || right.FileName == "" || left.FileName == right.FileName)
		}) {
			return false
		}
	}
	return true
}

// CompareAuditConclusions 用途 计算原始集合差异，保留旧接口的消失项统计。正式发布须用 ComparePreviousConclusions。
// 参数 current、previous 为本次和上一批次结论。
// 返回值 更新后的本次结论、已修复结论及汇总。
func CompareAuditConclusions(current, previous []AuditConclusion) ([]AuditConclusion, []AuditConclusion, ConclusionDiff) {
	if !slices.ContainsFunc(current, hasDataSheetOccurrences) &&
		!slices.ContainsFunc(previous, hasDataSheetOccurrences) {
		return compareConclusionOccurrences(current, previous)
	}
	actual, parents := expandConclusionDataSheets(current)
	baseline, _ := expandConclusionDataSheets(previous)
	compared, fixed, diff := compareConclusionOccurrences(actual, baseline)
	for i, item := range compared {
		parent := &current[parents[i]]
		if i == 0 || parents[i-1] != parents[i] {
			parent.Change, parent.PreviousConclusion = item.Change, item.PreviousConclusion
		} else if parent.Change != item.Change {
			parent.Change = "changed"
		}
	}
	return current, fixed, diff
}

// hasDataSheetOccurrences 用途 判定一张展示卡片是否包含多张物理附表。
// 参数 item 为当前或历史批次的结论。
// 返回值 使用逐表对账的结论为真。
func hasDataSheetOccurrences(item AuditConclusion) bool {
	return len(item.DataSheets) > 0
}

// expandConclusionDataSheets 用途 用已保存的物理明细恢复可一一对账的检查事实。
// 参数 items 为当前或历史批次原卡片，旧批次可没有明细字段。
// 返回值 可单独对账的事实和其对应的上层卡片下标。
func expandConclusionDataSheets(items []AuditConclusion) ([]AuditConclusion, []int) {
	var facts []AuditConclusion
	var parents []int
	for index, item := range items {
		if len(item.DataSheets) == 0 {
			facts = append(facts, item)
			parents = append(parents, index)
			continue
		}
		for _, sheet := range item.DataSheets {
			fact := item
			fact.ID, fact.ScopeKey = sheet.ID, sheet.ScopeKey
			fact.Evidence, fact.ReviewLocations = sheet.Evidence, sheet.ReviewLocations
			fact.DataSheets, fact.CitationPreview = nil, nil
			label := "[表六第" + strconv.Itoa(sheet.Number) + "张] "
			fact.Title = label + conclusionDataSheetPrefix.ReplaceAllString(item.Title, "")
			fact.Reason = label + conclusionDataSheetPrefix.ReplaceAllString(item.Reason, "")
			facts = append(facts, fact)
			parents = append(parents, index)
		}
	}
	return facts, parents
}

// compareConclusionOccurrences 用途 逐条对照本次事实和历史事实的变动。
// 参数 current、previous 为已经展开到独立检查事实的两个批次。
// 返回值 本次事实状态、已修复事实和批次对账统计。
func compareConclusionOccurrences(current, previous []AuditConclusion) ([]AuditConclusion, []AuditConclusion, ConclusionDiff) {
	used := make([]bool, len(previous))
	diff := ConclusionDiff{PreviousTotal: len(previous), CurrentTotal: len(current),
		PreviousCounts: conclusionCounts(previous), CurrentCounts: conclusionCounts(current),
		Recalls: make(map[string]ConclusionRecall)}
	expected := make(map[string]int)
	matchedByType := make(map[string]int)
	for _, prior := range previous {
		expected[prior.Conclusion]++
	}
	for index := range current {
		item := &current[index]
		match := -1
		best := 0
		for priorIndex, prior := range previous {
			if used[priorIndex] || prior.Domain != item.Domain {
				continue
			}
			score := auditConclusionMatchScore(*item, prior)
			if score > best {
				best, match = score, priorIndex
			}
		}
		if match < 0 {
			item.Change = "new"
			diff.New++
			continue
		}
		used[match] = true
		prior := previous[match]
		diff.Matched++
		matchedByType[prior.Conclusion]++
		item.PreviousConclusion = prior.Conclusion
		if item.Conclusion != prior.Conclusion || conclusionDiffReason(*item) != conclusionDiffReason(prior) ||
			!sameDiffMaterial(prior.Evidence, item.Evidence, true) || !sameDiffMaterial(item.Evidence, prior.Evidence, true) {
			item.Change = "changed"
			diff.Changed++
		} else {
			item.Change = "existing"
			diff.Existing++
		}
	}
	var fixed []AuditConclusion
	for index, prior := range previous {
		if !used[index] {
			prior.Change = "fixed"
			fixed = append(fixed, prior)
			diff.Fixed++
		}
	}
	for kind, total := range expected {
		recall := ConclusionRecall{Expected: total, Matched: matchedByType[kind]}
		if total > 0 {
			recall.Rate = float64(recall.Matched) / float64(total)
		}
		diff.Recalls[kind] = recall
	}
	allRecall := ConclusionRecall{Expected: len(previous), Matched: diff.Matched}
	if allRecall.Expected > 0 {
		allRecall.Rate = float64(allRecall.Matched) / float64(allRecall.Expected)
	}
	diff.Recalls["all"] = allRecall
	if diff.PreviousTotal > 0 {
		diff.ConsistencyRate = float64(diff.Matched) / float64(diff.PreviousTotal)
	}
	if defect := diff.Recalls["defect"]; defect.Expected > 0 {
		diff.RecallExpected, diff.RecallMatched, diff.RecallRate = defect.Expected, defect.Matched, defect.Rate
	}
	return current, fixed, diff
}

func auditConclusionTextsOverlap(first, second string) bool {
	a, b := auditConclusionTextKey(first), auditConclusionTextKey(second)
	return a != "" && b != "" && (a == b || strings.Contains(a, b) || strings.Contains(b, a))
}

func conclusionCounts(items []AuditConclusion) map[string]int {
	counts := map[string]int{"defect": 0, "pending": 0, "attention": 0, "conflict": 0}
	for _, item := range items {
		counts[item.Conclusion]++
	}
	return counts
}

// conclusionDiffReason 用途 从批次对比中移除单表或多表的展示标签。
// 参数 item 为当前或历史批次的独立事实。
// 返回值 可直接比较的业务说明。
func conclusionDiffReason(item AuditConclusion) string {
	return auditConclusionTextKey(conclusionDataSheetPrefix.ReplaceAllString(item.Reason, ""))
}

// conclusionDiffSheetNumber 用途 从历史逐项格式恢复物理附表序号。
// 参数 item 为已展开或原有独立表六事实。
// 返回值 可读张次，旧版未标张次时为零。
func conclusionDiffSheetNumber(item AuditConclusion) int {
	for _, text := range []string{item.Reason, item.Title} {
		if label, ok := strings.CutPrefix(text, "[表六第"); ok {
			ordinal, _, _ := strings.Cut(label, "张]")
			number, _ := strconv.Atoi(ordinal)
			return number
		}
	}
	return 0
}

// samePrimaryFinding 用途 只用同一原件、同一字段位置和稳定标识接续问题，辅助报告增减另记变化。
// 参数 current 和 previous 为本批与上批仍然存在的问题，证据首项为主证据。
// 返回值 主证据完整重合且其余材料仅有增减时为真，不用于结清消失项。
func samePrimaryFinding(current, previous AuditConclusion) bool {
	if current.ID == "" || current.ID != previous.ID || current.ScopeKey == "" ||
		current.ScopeKey != previous.ScopeKey || current.CheckKey == "" || current.CheckKey != previous.CheckKey ||
		len(current.Evidence) == 0 || len(previous.Evidence) == 0 || current.Quality || previous.Quality {
		return false
	}
	a, b := current.Evidence[0], previous.Evidence[0]
	if a.AttachmentID == "" || a.materialKey() != b.materialKey() || a.AnchorRole == "target" || b.AnchorRole == "target" ||
		!a.HasDirectQuote() || !b.HasDirectQuote() || !sameConclusionEvidencePosition(a, b) {
		return false
	}
	return sameDiffMaterial(current.Evidence, previous.Evidence, true)
}

// auditConclusionMatchScore 用途 优先按检查点和范围对照跨批次事实。
// 参数 current、previous 为本次和上次的可单独核对事实。
// 返回值 可匹配时为优先分，不同张的表六问题不得通过同文案匹配。
func auditConclusionMatchScore(current, previous AuditConclusion) int {
	if current.CheckKey != "" && previous.CheckKey != "" && current.CheckKey != previous.CheckKey {
		if nameDifferenceKey(current.CheckKey) && nameDifferenceKey(previous.CheckKey) &&
			sameBilateralFact(current.Evidence, previous.Evidence) {
			return 6
		}
		return 0
	}
	if len(current.Evidence) > 0 && len(previous.Evidence) > 0 &&
		!sameDiffMaterial(previous.Evidence, current.Evidence, true) && !samePrimaryFinding(current, previous) {
		return 0
	}
	sameScope := current.ScopeKey != "" && current.ScopeKey == previous.ScopeKey
	left, right := conclusionDiffSheetNumber(current), conclusionDiffSheetNumber(previous)
	if left > 0 && right > 0 &&
		(left != right || !sameScope && !sameConclusionSheetMaterial(current.Evidence, previous.Evidence)) {
		return 0
	}
	evidence := auditConclusionEvidenceOverlap(current.Evidence, previous.Evidence)
	text := auditConclusionTextsOverlap(current.Reason, previous.Reason)
	// 质量意见的同一原件位置可能只改写了措辞；先按位置和类型认作同一事项。
	if current.Quality && previous.Quality && auditConclusionSameLocation(current.Evidence, previous.Evidence) {
		if current.Title == previous.Title {
			return 5
		}
		return 4
	}
	if current.CheckKey != "" && current.CheckKey == previous.CheckKey {
		if sameScope {
			return 7
		}
		if evidence {
			return 6
		}
		if text {
			return 5
		}
		return 0
	}
	if evidence {
		if text {
			return 4
		}
		return 3
	}
	if len(current.Evidence) == 0 && len(previous.Evidence) == 0 && text {
		return 2
	}
	return 0
}

// sameConclusionSheetMaterial 用途 确认表六事项来自同一备案材料。
// 参数 current、previous 为同张次候选事项的本次和历史引文。
// 返回值 能对照同一份表六来源时为真，双边引用中的对照报告不参与归属。
func sameConclusionSheetMaterial(current, previous []Evidence) bool {
	return slices.ContainsFunc(current, func(left Evidence) bool {
		return left.AttachmentID != "" && left.AnchorRole != "target" &&
			slices.ContainsFunc(previous, func(right Evidence) bool {
				return right.AnchorRole != "target" && left.materialKey() == right.materialKey()
			})
	})
}

// auditConclusionSameLocation 用途 查找两条结论共用的实际原件位置。
// 参数 left、right 为两组待对账的证据。
// 返回值 至少有一个相同的材料与物理位置时为真。
func auditConclusionSameLocation(left, right []Evidence) bool {
	for _, first := range left {
		for _, second := range right {
			if sameConclusionEvidencePosition(first, second) {
				return true
			}
		}
	}
	return false
}

// sameConclusionEvidencePosition 用途 以完整材料身份和物理坐标核对出处。
// 参数 first、second 为两条证据，兼容只保存段号的历史出处。
// 返回值 同一格位、页框或同一原文段时为真。
func sameConclusionEvidencePosition(first, second Evidence) bool {
	if first.AttachmentID != second.AttachmentID ||
		first.FileName != "" && second.FileName != "" && first.FileName != second.FileName ||
		first.ScopeID != "" && second.ScopeID != "" && first.ScopeID != second.ScopeID {
		return false
	}
	// 旧结论有时只有带材料或段落信息的文字位置，仍可用于内部去重。
	if first.AttachmentID == "" {
		return first.Location != "" && first.Location == second.Location &&
			first.FileName == second.FileName && first.ScopeID == second.ScopeID
	}
	a, b := evidencePosition(first), evidencePosition(second)
	if a.table > 0 && b.table > 0 {
		// 一边只有旧版逻辑坐标时，由原段号接续兼容。
		if (first.WordAnchor.TableIndex > 0) == (second.WordAnchor.TableIndex > 0) {
			return a.table == b.table && a.row == b.row && a.column == b.column
		}
	}
	if a.pdf.Page > 0 && b.pdf.Page > 0 {
		return a.pdf == b.pdf
	}
	sameQuote := first.Quote != "" && first.Quote == second.Quote
	return first.Location != "" && first.Location == second.Location &&
		(sameQuote || hasPhysicalReviewLocation(first) && hasPhysicalReviewLocation(second))
}
