package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// verificationOrder 用途 先验收前因后果，再按原计划处理依赖它的客体与程度，避免受回包顺序影响。
// 参数 无。
// 返回值 当前窗口的取证顺序，不改变模型输入和检查项数量。
func (w relationWindow) verificationOrder() []reviewRelation {
	pairs := make([]reviewRelation, 0, len(w.Pairs))
	for _, pair := range w.Pairs {
		if pair == pair.consequence() {
			pairs = append(pairs, pair)
		}
	}
	for _, pair := range w.Pairs {
		if pair != pair.consequence() {
			pairs = append(pairs, pair)
		}
	}
	return pairs
}

// scopeMatchesEffect 用途 限制错引后果段时复用已验收的前因，不替代客体或损害程度判断。
// 参数 accepted 为同窗同分项已通过的前因与后果，effect 为本次实引后果，misplaced 为错置的原句。
// 返回值 后果相同，或同段另一后果的全部具名数据都在已确认清单内时为真。
func scopeMatchesEffect(accepted []relationSource, effect relationSource, misplaced aiCitation) bool {
	text := strings.TrimSpace(misplaced.Quote)
	if len(accepted) != 2 || accepted[1].SourceID != effect.SourceID || misplaced.SourceID != effect.SourceID ||
		utf8.RuneCountInString(text) < 4 || qualityPrivacyPlaceholder.MatchString(text) ||
		!strings.Contains(effect.Text, text) ||
		accepted[1].ref.materialKey() != effect.ref.materialKey() {
		return false
	}
	if accepted[1].ref.Quote == effect.ref.Quote {
		return true
	}
	if accepted[0].Section != "R06" {
		return false
	}
	list := relationBusinessList.FindStringSubmatch(accepted[0].ref.Quote)
	lead := relationAffectedData.FindStringSubmatch(effect.ref.Quote)
	if list == nil || lead == nil {
		return false
	}
	names := carriedDataNames(list[1])
	subjects := splitDataList(lead[1], "、")
	for _, subject := range subjects {
		if !filingInventoryName(subject) || !slices.Contains(names, comparable(subject)) {
			return false
		}
	}
	return len(subjects) > 0
}

var relationBusinessList = regexp.MustCompile(
	`(?:业务信息|业务数据|承载的数据)(?:主要)?(?:包括|包含|为)[：:]?([^，,；;。\n]+)`)
var relationAffectedData = regexp.MustCompile(
	`^([^，,；;。\n]+)[，,](?:如果|若|一旦|当|如|遭到|被|发生)`)

var relationExclusiveAccess = regexp.MustCompile(
	`(?:仅供|只供|仅限|只限|仅面向|不得|禁止|仅允许|只允许|排除|不含|除去|` +
		`[不未](?:允许|面向|向|提供|支持|开放|包括|包含|接入|可|能))` +
		`[^；;。]{0,24}(?:访问|登录|使用|接入|开放|服务|员工|用户|公众|人员|群众|市民|居民)|` +
		`(?:员工|用户|公众|人员|群众|市民|居民)(?:除外|例外|不在此列|不在范围)`)

// sharedAudience 用途 在同报告两章均明确服务人群且表二实勾印证时，区分用户入口与服务对象。
// 参数 audience 为 R03 服务对象声明。
// 返回值 可印证的 R10 原文和表二勾选。存在访问限制或证据不完整时不作自动核销。
func (w relationWindow) sharedAudience(audience relationSource) []relationSource {
	if !dualAudience(audience.ref.Quote) || w.incomplete[serviceConsequence.Key] {
		return nil
	}
	var declaration, selection relationSource
	for _, src := range w.Sources {
		if src.Section == "F02" {
			mark := singleAudienceSelection(src.Text, "两者均包括")
			if mark == "" || selection.SourceID != "" ||
				!separateMaterialSources(src.ref, audience.ref) || !hasPhysicalReviewLocation(src.ref) {
				return nil
			}
			src.ref.Quote, src.ref.HighlightSnippet = mark, mark
			selection = src
			continue
		}
		if src.ref.materialKey() != audience.ref.materialKey() ||
			!slices.Contains([]string{"R02", "R03", "R10"}, src.Section) {
			continue
		}
		if relationExclusiveAccess.MatchString(src.Text) {
			return nil
		}
		if src.Section != "R10" {
			continue
		}
		text := relationAudience.FindString(src.Text)
		if text == "" {
			continue
		}
		if !dualAudience(text) || !hasPhysicalReviewLocation(src.ref) {
			return nil
		}
		var reason string
		declaration, reason = w.quote(serviceConsequence, serviceConsequence.Left, aiCitation{src.SourceID, text})
		if reason != "" {
			return nil
		}
	}
	if declaration.SourceID == "" || selection.SourceID == "" {
		return nil
	}
	return []relationSource{declaration, selection}
}

// dualAudience 用途 判断描述是否同时明确提供内部和公众服务。
// 参数 text 为报告服务对象的实际引文。
// 返回值 同一服务对象声明中存在两种直接服务人群时为真。
func dualAudience(text string) bool {
	statement := relationAudience.FindString(text)
	return containsOne(statement, []string{"内部人员", "工作人员", "职工", "员工"}) &&
		containsOne(statement, []string{"公众", "群众", "市民", "居民"})
}
