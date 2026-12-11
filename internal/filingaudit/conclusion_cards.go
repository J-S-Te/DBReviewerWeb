package filingaudit

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type conclusionCardOwners struct {
	objects objectEvidenceIndex
	scopes  map[string]string
	sole    string
}

type conclusionTableFact struct {
	kind, actual, expected string
}

// AuditConclusionDataSheet 保存同类表六卡片归并前的物理张次及复核身份。
type AuditConclusionDataSheet struct {
	Number          int                   `json:"number"`
	ID              string                `json:"id"`
	ScopeKey        string                `json:"scopeKey,omitempty"`
	Evidence        []Evidence            `json:"evidence,omitempty"`
	ReviewLocations []IssueReviewLocation `json:"reviewLocations,omitempty"`
}

type physicalDataSheet struct {
	material materialKey
	number   int
}

var conclusionDataSheetPrefix = regexp.MustCompile(`^(?:\[表六[^\]]*\]|【表六[^】]*】)\s*`)

// newConclusionCardOwners 用途 登记可确定的原件及物理检查范围归属。
// 参数 docs 为审核原件，checks 为现有的物理检查回执。
// 返回值 卡片归属索引，无法唯一确定的范围标为有歧义。
func newConclusionCardOwners(docs []Document, checks []AuditSubcheck) conclusionCardOwners {
	objects := materialObjectKeys(docs)
	owners := conclusionCardOwners{objects: objects, scopes: make(map[string]string)}
	for _, doc := range docs {
		if hasAmbiguousObjectNumbers([]Document{doc}) {
			objects.add(doc.materialKey(), ambiguousObjectOwner)
		}
	}
	for _, doc := range docs {
		owners.scopes[fieldSubcheckScope(doc, "")] =
			coveragePointOwner(objects, []Evidence{doc.evidenceAt("", "")})
	}
	owners.sole = singleCoverageOwner(objects, docs)
	for _, check := range checks {
		if check.ScopeKey == "" {
			continue
		}
		refs := check.Evidence
		if check.target.AttachmentID != "" {
			refs = append(slices.Clone(refs), check.target)
		}
		owner := coveragePointOwner(objects, refs)
		if prior := owners.scopes[check.ScopeKey]; prior != "" && owner != "" && prior != owner {
			owner = ambiguousObjectOwner
		}
		owners.scopes[check.ScopeKey] = firstNonEmpty(owner, owners.scopes[check.ScopeKey])
	}
	return owners
}

// owner 用途 从来源、检查范围或明确的单对象批次解析卡片归属。
// 参数 refs 为原件引用，scope 为登记范围，subject 为结构化对象名称。
// 返回值 唯一归属、歧义标记或空值。
func (owners conclusionCardOwners) owner(refs []Evidence, scope, subject string) string {
	refs = slices.DeleteFunc(slices.Clone(refs), func(ref Evidence) bool { return ref.AttachmentID == "" })
	owner := coveragePointOwner(owners.objects, refs)
	scopeOwner := owners.scopes[scope]
	if scopeOwner == ambiguousObjectOwner || owner != "" && scopeOwner != "" && owner != scopeOwner {
		return ambiguousObjectOwner
	}
	owner = firstNonEmpty(owner, scopeOwner)
	exact := owners.objects.byName[comparable(subject)]
	if owner != "" && exact != "" && owner != exact {
		return ambiguousObjectOwner
	}
	if owner != "" || exact != "" {
		return firstNonEmpty(owner, exact)
	}
	if len(refs) == 0 && scope == "" {
		return owners.sole
	}
	return ""
}

// absorbUnlocatedConclusionCards 用途 由同对象确证缺陷接管缺少坐标的模型待核及摘要。
// 参数 items 为已做同检查点结清的卡片，docs 为用于核对证据的原件。
// 返回值 保留确证缺陷和所有仍需独立核对的卡片。
func absorbUnlocatedConclusionCards(items []AuditConclusion, docs []Document) []AuditConclusion {
	if !slices.ContainsFunc(items, func(item AuditConclusion) bool { return item.unlocated && item.owner != "" }) {
		return items
	}
	locator := newEvidenceLocator(docs)
	defects := make(map[string][]AuditConclusion)
	for _, item := range items {
		if item.owner == "" || item.owner == ambiguousObjectOwner || item.Conclusion != "defect" && item.Conclusion != "conflict" {
			continue
		}
		if slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
			return preciselyAnchoredConclusionEvidence(ref, locator)
		}) {
			defects[item.owner] = append(defects[item.owner], item)
		}
	}
	return slices.DeleteFunc(items, func(item AuditConclusion) bool {
		if item.Conclusion != "pending" || !item.unlocated {
			return false
		}
		return slices.ContainsFunc(defects[item.owner], func(defect AuditConclusion) bool {
			rule, check := auditConclusionRule(item), canonicalConclusionCheckKey(item)
			sameCheck := check != "" && check == canonicalConclusionCheckKey(defect)
			return (rule != "" && rule == auditConclusionRule(defect) || sameCheck && item.Domain == defect.Domain) &&
				(!sameCheck || !conclusionScopesConflict(item, defect)) &&
				unlocatedCardRepeatsDefect(item, defect)
		})
	})
}

// unlocatedCardRepeatsDefect 用途 判断无坐标卡片是否为可被具体缺陷接管的复述。
// 参数 item、defect 为同对象及规则范围内的待核卡片和确证缺陷。
// 返回值 属技术模板、通用占位或明确复述同一事实时为真。
func unlocatedCardRepeatsDefect(item, defect AuditConclusion) bool {
	if unlocatedConclusionReason(item.Reason) {
		return true
	}
	check := item.CheckKey
	if check == "*" || check == auditConclusionRule(item) {
		check = ""
	}
	reason := summaryIssueContent(item.Reason)
	if isGenericSummaryIssue(Issue{Status: "pending", Source: "summary", CheckKey: check, Message: reason}) {
		return true
	}
	left, right := auditIssueTextKey(reason), auditIssueTextKey(defect.Reason)
	return left != "" && left == right
}

// preciselyAnchoredConclusionEvidence 用途 校验确证卡片的剪裁区域或定位引文。
// 参数 ref 为原件引用，locator 为通过同批原件建立的引文核验索引。
// 返回值 存在已定位原图区域或实际命中原文的引文时为真。
func preciselyAnchoredConclusionEvidence(ref Evidence, locator *evidenceLocator) bool {
	if !hasPlaceholderSourceLocation(ref) {
		return false
	}
	if ref.VisualRegionID != "" {
		return true
	}
	if !ref.HasDirectQuote() || ref.VerificationStatus == evidenceUnverifiable {
		return false
	}
	if ref.VerificationStatus == evidenceVerified {
		return true
	}
	if ref.Kind != "" && ref.Kind != "text" && ref.Kind != "math" {
		return false
	}
	ref.Kind = ""
	return locator.verificationStatus(ref) == evidenceVerified
}

// unlocatedConclusionReason 用途 识别已由终审代码明确标记为模型缺陷引文未定位的说明。
// 参数 reason 为待核卡的原说明。
// 返回值 说明具备明确的模型缺陷定位标记时为真。
func unlocatedConclusionReason(reason string) bool {
	return reason == unlocatedDefectGapReason || strings.Contains(reason, unlocatedDefectMessage) ||
		strings.HasPrefix(reason, "模型明确给出缺陷，但引文未在对应原件范围内定位")
}

// unlocatedConclusionIssue 用途 识别能由已定位缺陷接管的技术性待核来源。
// 参数 issue 为原问题，item 为绑定原件后的卡片。
// 返回值 仅无可定位出处的模型缺陷占位或摘要待核为真。
func unlocatedConclusionIssue(issue Issue, item AuditConclusion) bool {
	if issue.Source == "human" || item.Conclusion != "pending" || issue.FindingType == contradictoryEvidenceFinding ||
		issue.Message == contradictoryEvidenceMessage || strings.Contains(issue.Message, crossObjectReviewNote) ||
		slices.ContainsFunc(item.ReviewLocations, func(ref IssueReviewLocation) bool {
			return hasPlaceholderSourceLocation(ref.Evidence)
		}) {
		return false
	}
	explicit := unlocatedConclusionReason(issue.Message)
	if slices.ContainsFunc(item.Evidence, func(ref Evidence) bool {
		return hasPlaceholderSourceLocation(ref) && (!explicit || ref.VerificationStatus != evidenceUnverifiable)
	}) {
		return false
	}
	if explicit {
		return true
	}
	blocker := auditConclusionBlocker(item.Reason)
	return issue.Source == "summary" && issue.Kind == "pending" && !issue.TerminalFinding &&
		blocker != "execution" && blocker != "object" && blocker != "material" && !HasDirectQuote(item.Evidence)
}

// differentConclusionCardFacts 用途 防止共用原件位置或缺坐标的独立事项在通用去重中被覆盖。
// 参数 first、second 为待比对的卡片。
// 返回值 已知对象、待核语义或表六问题类型及实填值相异时为真。
func differentConclusionCardFacts(first, second AuditConclusion) bool {
	if first.owner != "" && second.owner != "" && first.owner != second.owner {
		return true
	}
	if first.Conclusion == "pending" && second.Conclusion == "pending" && first.unlocated != second.unlocated {
		return true
	}
	a, b := first.tableFact, second.tableFact
	return first.dataSheet.number > 0 && second.dataSheet.number > 0 &&
		(a.kind != "" && b.kind != "" && a.kind != b.kind || a.actual != b.actual || a.expected != b.expected)
}

// consolidateDataSheetCards 用途 按同一原件的物理表六合并字段、状态、类型和事实相同的卡片。
// 参数 items 为现有去重后的卡片，index 为实际原件位置索引。
// 返回值 合并多张表六的同类问题，保留第一张表的稳定复核标识和各张证据。
func consolidateDataSheetCards(items []AuditConclusion, index conclusionSourceIndex) []AuditConclusion {
	type groupKey struct {
		material                   materialKey
		owner, rule, check, status string
		blocker, reason, conflict  string
		fact                       conclusionTableFact
	}
	groups := make(map[groupKey][]int)
	for i, item := range items {
		sheet := index.physicalDataSheet(item.Evidence, item.ReviewLocations)
		rule, check := auditConclusionRule(item), canonicalConclusionCheckKey(item)
		if sheet.number == 0 || item.owner == ambiguousObjectOwner || rule == "" || check == "" {
			continue
		}
		key := groupKey{sheet.material, item.owner, rule, check, item.Conclusion, item.Blocker,
			auditIssueTextKey(conclusionDataSheetPrefix.ReplaceAllString(item.Reason, "")),
			item.Conflict, item.tableFact}
		groups[key] = append(groups[key], i)
		items[i].dataSheet = sheet
	}
	hidden := make(map[int]bool)
	for group := range maps.Values(groups) {
		mergeDataSheetCardGroup(items, group, hidden)
	}
	kept := make([]AuditConclusion, 0, len(items)-len(hidden))
	for i, item := range items {
		if !hidden[i] {
			kept = append(kept, item)
		}
	}
	return kept
}

// mergeDataSheetCardGroup 用途 为同类问题选取按物理顺序稳定的主卡并保留各张来源。
// 参数 items 为候选卡片，group 为同类卡片索引，hidden 记录已并入的卡片。
// 返回值 无。
func mergeDataSheetCardGroup(items []AuditConclusion, group []int, hidden map[int]bool) {
	if len(group) < 2 {
		return
	}
	slices.SortFunc(group, func(a, b int) int {
		return items[a].dataSheet.number - items[b].dataSheet.number
	})
	numbers := make([]string, 0, len(group))
	for i, position := range group {
		number := items[position].dataSheet.number
		if i > 0 && number == items[group[i-1]].dataSheet.number {
			return // 同张有多个候选，无法为其他张唯一匹配。
		}
		numbers = append(numbers, strconv.Itoa(number))
	}
	first := group[0]
	card := items[first]
	card.Title = "【表六第" + strings.Join(numbers, "、") + "张】" +
		conclusionDataSheetPrefix.ReplaceAllString(card.Title, "")
	card.Reason = conclusionDataSheetPrefix.ReplaceAllString(card.Reason, "")
	card.DataSheets = make([]AuditConclusionDataSheet, 0, len(group))
	for _, position := range group {
		sheet := items[position]
		card.DataSheets = append(card.DataSheets, AuditConclusionDataSheet{
			Number: sheet.dataSheet.number, ID: sheet.ID, ScopeKey: sheet.ScopeKey,
			Evidence: slices.Clone(sheet.Evidence), ReviewLocations: slices.Clone(sheet.ReviewLocations),
		})
	}
	for _, position := range group[1:] {
		other := items[position]
		mergeConclusionSources(&card, other)
		for _, source := range other.Sources {
			if !slices.Contains(card.Sources, source) {
				card.Sources = append(card.Sources, source)
			}
		}
		card.Quality = card.Quality || other.Quality
		card.CarriedOver = card.CarriedOver || other.CarriedOver
	}
	items[first] = card
	for _, position := range group[1:] {
		hidden[position] = true
	}
}
