package filingaudit

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	personalDenial      = regexp.MustCompile(`^(?:均)?(?:不涉及|不含有?|不包含|不处理|无)(?:任何)?(敏感个人信息|个人敏感信息|未成年人的?个人信息|个人信息)$`)
	personalDescription = regexp.MustCompile(`^(?:中|所|的字段|数据项)?(?:主要|均|实际)?(?:含|包含|包括|涉及|采集|收集|处理|记录|保存|存储|为|有|[：:（(])`)
	personalScopePrefix = regexp.MustCompile(`^(?:本系统|该系统|本平台|该平台|本定级对象|定级对象)?(?:实际|主要)?(?:承载|采集|收集|存储|处理|保存)?(?:的数据包括|的)?`)
)

// personalReportClauses 用途 仅从实际业务、数据清单及业务信息段提取可定位的原句。
// 参数 doc 为当前对象的报告，sections 为对应的章节索引。
// 返回值 带物理位置的数据原句，不将填写示例或矩阵标题交给字段判断。
func personalReportClauses(doc Document, sections []string) []personalFact {
	var facts []personalFact
	for i, section := range sections {
		if section != "R03" && section != "R04" && section != "R06" {
			continue
		}
		line := doc.Lines[i]
		if line.Matrix != nil || semanticReportHeading(line.Text) != "" {
			continue
		}
		for _, sentence := range splitDataList(maskPersonalData(line.Text), "。；;\n") {
			if privacyExample.MatchString(sentence) {
				continue
			}
			for _, clause := range splitDataList(sentence, "，,") {
				quote := strings.TrimSpace(clause)
				fact := personalInformation(quote)
				if !strings.Contains(quote, "个人信息") && fact.class == 0 {
					continue
				}
				if ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, quote)); ok {
					fact.source = ref
					facts = append(facts, fact)
				}
			}
		}
	}
	return facts
}

type personalOwner struct {
	table     filingSubcheckTable
	ref       Evidence
	ambiguous bool
}

// personalDataOwners 用途 建立一份备案表内的名称索引，重名或无坐标时禁止借用。
// 参数 doc 是备案表，tables 为同一对象全部表六。
// 返回值 数据名称对应的实填原句、所属物理表及归属是否有歧义。
func personalDataOwners(doc Document, tables []filingSubcheckRows) map[string]personalOwner {
	owners := make(map[string]personalOwner)
	for _, table := range tables {
		input := carriedDataNameInput(doc, table)
		if !input.known {
			continue
		}
		for _, candidate := range input.evidence {
			ref, ok := carriedValueAnchor(doc, candidate)
			for _, item := range splitDataList(candidate.Quote, "、，,；;\n") {
				title, _, _ := strings.Cut(strings.ReplaceAll(item, "(", "（"), "（")
				key := strings.Trim(fieldText(title), " “”")
				if utf8.RuneCountInString(key) < 3 || !filled(key) {
					continue
				}
				prior, seen := owners[key]
				owners[key] = personalOwner{ref: ref, table: table.table, ambiguous: !ok || prior.ambiguous || seen && prior.table != table.table}
			}
		}
	}
	return owners
}

// personalDenialFact 用途 区分否定全部个人信息与仅否定某个子类。
// 参数 statement 为已限定主体的实际陈述，ref 为对应报告原句。
// 返回值 明确否定的类别，未明示时返回空事实。
func personalDenialFact(statement string, ref Evidence) personalFact {
	if statement == "仅涉及一般个人信息" || statement == "只涉及一般个人信息" {
		return personalFact{denied: personalSensitive, field: statement, source: ref}
	}
	m := personalDenial.FindStringSubmatch(statement)
	if m == nil {
		return personalFact{}
	}
	f := personalFact{field: m[0], source: ref}
	switch m[1] {
	case "个人信息":
		f.denied = personalGeneral | personalSensitive | personalMinor
	case "敏感个人信息", "个人敏感信息":
		f.denied = personalSensitive
	default:
		f.denied = personalMinor
	}
	return f
}

// personalReportFacts 用途 将明确的全系统否定或同名数据项事实绑定到各自的表六。
// 参数 filing、doc 为唯一配对的备案表和报告，tables 为本份备案表内的表六。
// 返回值 按物理表分组的报告证据，不按附件顺序猜测归属。
func personalReportFacts(filing, doc Document, tables []filingSubcheckRows) map[filingSubcheckTable][]personalFact {
	if doc.Kind != report || len(tables) == 0 {
		return nil
	}
	result := make(map[filingSubcheckTable][]personalFact)
	owners := personalDataOwners(filing, tables)
	for _, fact := range personalReportClauses(doc, semanticSectionCodes(doc)) {
		ref := fact.source
		text := fieldText(ref.Quote)
		prefix := personalScopePrefix.FindString(text)
		body := strings.TrimPrefix(text, prefix)
		if containsOne(prefix, []string{"本系统", "该系统", "本平台", "该平台", "定级对象"}) {
			if f := personalDenialFact(body, ref); f.denied != 0 {
				for _, t := range tables {
					result[t.table] = append(result[t.table], f)
				}
				continue
			}
		}
		var matched personalOwner
		var statement string
		for name, owner := range owners {
			tail, ok := strings.CutPrefix(body, name)
			if !ok || !(personalDescription.MatchString(tail) || personalDenialFact(tail, ref).denied != 0) {
				continue
			}
			if owner.ambiguous || statement != "" {
				matched.ambiguous = true
				break
			}
			matched, statement = owner, tail
		}
		if statement == "" || matched.ambiguous {
			continue
		}
		if denial := personalDenialFact(statement, ref); denial.denied != 0 {
			fact = denial
		} else if fact.class == 0 {
			continue
		}
		fact.name = matched.ref
		result[matched.table] = append(result[matched.table], fact)
	}
	return result
}
