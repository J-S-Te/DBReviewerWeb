package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var topologyRelationSubject = regexp.MustCompile(
	`^(?:图中|图上|机房内|[（(][0-9一二三四五六七八九十]+[）)]|当前|目前|现已)+`)
var topologyMemberSeparator = regexp.MustCompile(`以及|[、与和及]`)
var topologyUncertainFact = regexp.MustCompile(
	`(?:拟|将)(?:在|建|设|通过|采用|使用|部署|安装|配置)|尚未|并非|已撤|已停|已取消|` +
		`(?:不|未)(?:含|包括|包含|属于|设|通过|在|实现|进行|位于|存在|使用|采用|实际|落实)`)

// topologyCurrentSentences 用途 按完整语境排除转述、计划、疑问和否定，保留句内的原始停顿。
// 参数 text 为送审段落或待回查引文。
// 返回值 当前对象可以独立定位的肯定原句，不跨分号或句号拼接。
func topologyCurrentSentences(text string) []string {
	text = fieldText(text)
	key := normalizeInterconnectionText(text)
	if interconnectionQualification.MatchString(key) || refersToAnotherInterconnectionObject(key, "") ||
		strings.ContainsAny(key, "□☐") {
		return nil
	}
	var out []string
	for _, sentence := range interconnectionSentence.FindAllString(text, -1) {
		key := normalizeInterconnectionText(sentence)
		if strings.ContainsAny(key, "?？") || topologyLinkUnconfirmed.MatchString(key) ||
			topologyUncertainFact.MatchString(key) || containsOne(key, negativeDeployment) ||
			refersToAnotherInterconnectionObject(key, "") {
			continue
		}
		out = append(out, strings.TrimSpace(strings.TrimRight(sentence, "!！")))
	}
	return out
}

// topologyReportSource 用途 限制分区、部署和边界取证在当前图片对应的报告正文内。
// 参数 job 为当前图片任务，source 为送审正文来源。
// 返回值 来源可定位且未指向其他材料、图像或其他章节时为真。
func topologyReportSource(job targetVisionJob, source preparedSource) bool {
	meta := source.Prompt.Metadata
	return source.Ref.materialKey() == job.doc.materialKey() && source.Ref.Location != "" &&
		source.Ref.Kind == "" && (meta == nil || meta.SectionCode == "" || meta.SectionCode == "R02")
}

type topologyPlacement struct {
	parent, member string
}

var topologyPlacementBefore = regexp.MustCompile(
	`^(?:在|于)?([^,]{2,48}?)(?:内|中)?(?:已)?` +
		`(?:部署|安装|配置|放置|布置|设有|设置|装有|运行|承载|包含|包括)(?:了|有)?(.+)$`)

const topologyLocationVerb = `(?:均)?(?:部署在|部署于|安装在|放置在|位于|属于)`

var topologyLocationPause = regexp.MustCompile(`^` + topologyLocationVerb)
var topologyPlacementAfter = regexp.MustCompile(
	`^(.+?)` + topologyLocationVerb + `([^,]{2,48}?)(?:内|中)?$`)
var topologyMemberSuffix = regexp.MustCompile(`等(?:应用|软件|设备|服务|组件|节点|系统)$`)
var topologyMemberCount = regexp.MustCompile(`^(?:` + topologyCountValue + `)|(?:` + topologyCountValue + `)$`)

// topologyPlacementList 用途 把明确部署和归属拆成父子对，逗号后的“包括”仅承接唯一成员。
// 参数 text 为图示陈述或正文，strict 指示图示中的每一分句都必须被识别。
// 返回值 逐对归属，图示存在无法解释的成分时整体返回空。
func topologyPlacementList(text string, strict bool) []topologyPlacement {
	sentences := topologyCurrentSentences(text)
	if strict && len(sentences) != len(interconnectionSentence.FindAllString(text, -1)) {
		return nil
	}
	var out []topologyPlacement
	for _, sentence := range sentences {
		parts := strings.Split(topologyLabelKey(sentence), ",")
		var previous string
		for i := 0; i < len(parts); i++ {
			part := topologyRelationSubject.ReplaceAllString(parts[i], "")
			if i+1 < len(parts) {
				next := parts[i+1]
				if topologyLocationPause.MatchString(next) || topologyContainsVerb.MatchString(next) &&
					!strings.HasPrefix(next, "包括") && !strings.HasPrefix(next, "包含") {
					i++
					part += next
				}
			}
			if strings.HasPrefix(part, "包括") || strings.HasPrefix(part, "包含") {
				part = previous + part
			}
			facts := topologyPlacementClause(part)
			if strict && len(facts) == 0 {
				return nil
			}
			previous = ""
			if len(facts) == 1 {
				previous = facts[0].member
			}
			out = append(out, facts...)
		}
	}
	if !strict {
		for _, fact := range out {
			if name := topologyMemberCount.ReplaceAllString(fact.member, ""); name != fact.member {
				out = append(out, topologyPlacement{fact.parent, name})
			}
		}
	}
	return out
}

// topologyPlacementClause 用途 统一区域在前、成员在前两种语序，保留名称中的真实编号。
// 参数 part 为已去除版式停顿的分句。
// 返回值 只在同一谓语范围内绑定的父子关系。
func topologyPlacementClause(part string) []topologyPlacement {
	var parent, list string
	if match := topologyPlacementAfter.FindStringSubmatch(part); match != nil {
		parent, list = match[2], match[1]
	} else if match := topologyPlacementBefore.FindStringSubmatch(part); match != nil {
		parent, list = match[1], match[2]
	} else {
		return nil
	}
	if !specificTargetAssetName(parent) || topologyMemberSeparator.MatchString(parent) {
		return nil
	}
	var facts []topologyPlacement
	for _, member := range topologyMemberSeparator.Split(topologyMemberSuffix.ReplaceAllString(list, ""), -1) {
		if amount := topologyMemberCount.FindStringSubmatch(member); amount != nil {
			count, ok := topologyPrintedCount(amount[1] + amount[3])
			if !ok || count == 0 {
				return nil
			}
		}
		if !specificTargetAssetName(member) {
			return nil
		}
		facts = append(facts, topologyPlacement{parent, member})
	}
	return facts
}

// hasPlacement 用途 在明确归属句中核对网络简称和同义设备名，保留区域限定词和实例编号。
// 参数 facts 为同一原句解析出的父子对，want 为图示归属。
// 返回值 父区域和设备均能对应时为真。
func hasPlacement(facts []topologyPlacement, want topologyPlacement) bool {
	return slices.ContainsFunc(facts, func(fact topologyPlacement) bool {
		if fact.parent != want.parent && (strings.ContainsAny(fact.parent+want.parent, "（(") ||
			serverAreaKey(fact.parent) != serverAreaKey(want.parent)) {
			return false
		}
		if fact.member == want.member {
			return true
		}
		// 通用防护能力不能单独证明特定设备在该区域部署。
		if strings.Contains(fact.member+want.member, "漏洞防护") {
			return false
		}
		return targetAssetNamesMatch(fact.member, want.member)
	})
}

// topologyDeploymentMentioned 用途 确认原始引文至少说明一对图示部署，防止凭无关引文启动补证。
// 参数 observed 为图示部署，source 为原始段落，quote 为已定位引文。
// 返回值 图示、连续引文及完整原句均确认同一部署时为真。
func topologyDeploymentMentioned(observed, source, quote string) bool {
	got := topologyPlacementList(quote, false)
	full := topologyPlacementList(source, false)
	for _, want := range topologyPlacementList(observed, true) {
		if hasPlacement(got, want) && hasPlacement(full, want) {
			return true
		}
	}
	return false
}

// topologyDeploymentEvidence 用途 逐项回查报告正文，禁止仅凭部分部署说明结清整体。
// 参数 job 为同图原件和送审来源，observed 为全部图示部署。
// 返回值 每一项均有匹配的真实引文时返回去重依据，缺任一项时为空。
func topologyDeploymentEvidence(job targetVisionJob, observed string) []Evidence {
	return topologyPlacementEvidence(job, topologyPlacementList(observed, true))
}

// topologyPlacementEvidence 用途 给每对父子关系查找同报告中的独立连续原句。
// 参数 job 为单图任务，missing 为待确认的父子对列表，由本次查找独占。
// 返回值 全部有据时返回去重的正文出处，未全部命中时为空。
func topologyPlacementEvidence(job targetVisionJob, missing []topologyPlacement) []Evidence {
	var refs []Evidence
	for _, source := range job.sources {
		if len(missing) == 0 || !topologyReportSource(job, source) {
			continue
		}
		for _, sentence := range topologyCurrentSentences(source.Prompt.Text) {
			if utf8.RuneCountInString(sentence) > 240 {
				continue
			}
			actual := topologyPlacementList(sentence, false)
			before := len(missing)
			missing = slices.DeleteFunc(missing, func(want topologyPlacement) bool {
				return hasPlacement(actual, want)
			})
			if len(missing) < before {
				ref := source.Ref
				ref.Quote = evidenceQuote(sentence)
				refs = appendUniqueTopologyEvidence(refs, ref)
			}
			if len(missing) == 0 {
				return refs
			}
		}
	}
	return nil
}

const topologyBoundaryZone = `([^,、与和及]{1,46}?(?:区|域|网|网段))`

var topologyBoundaryPair = regexp.MustCompile(
	`^(?:在)?` + topologyBoundaryZone + `(?:和|与|及|、)(?:在)?` + topologyBoundaryZone +
		`(?:之间|边界),?(?:的|设有|设置了?|部署了?|配置了?|通过|经由|经|由|使用)([^,]{2,48}?)` +
		`((?:进行|实现)?(?:云间|跨域|跨区|网络)?(?:数据)?(?:交换|传输|交互)?(?:互通|互联|隔离|访问控制)?)$`)

// topologyBoundaryMatches 用途 核对区域对及边界设备，不从经由交换推断隔离或访问控制。
// 参数 observed 为图示边界，text 为可回查正文。
// 返回值 同一原句覆盖两端区域、设备和图示明确标注的职责时为真。
func topologyBoundaryMatches(observed, text string) bool {
	want := topologyBoundaryPair.FindStringSubmatch(topologyRelationSubject.ReplaceAllString(topologyLabelKey(observed), ""))
	if want == nil || want[1] == want[2] {
		return false
	}
	for _, sentence := range topologyCurrentSentences(text) {
		body := topologyRelationSubject.ReplaceAllString(topologyLabelKey(sentence), "")
		got := topologyBoundaryPair.FindStringSubmatch(body)
		if got == nil || got[3] != want[3] || want[4] != "" && got[4] != want[4] {
			continue
		}
		if got[1] == want[1] && got[2] == want[2] || got[1] == want[2] && got[2] == want[1] {
			return true
		}
	}
	return false
}

// topologyBoundaryEvidence 用途 为图中有两个明确区域的边界声明补充同报告职责原句。
// 参数 job 为原图及原件正文，observed 为边界标签。
// 返回值 同一条实际边界声明的原件证据和匹配状态。
func topologyBoundaryEvidence(job targetVisionJob, observed string) (Evidence, bool) {
	for _, source := range job.sources {
		if !topologyReportSource(job, source) {
			continue
		}
		for _, sentence := range topologyCurrentSentences(source.Prompt.Text) {
			if topologyBoundaryMatches(observed, sentence) {
				ref := source.Ref
				ref.Quote = evidenceQuote(sentence)
				return ref, true
			}
		}
	}
	return Evidence{}, false
}

var observedBoundaryLabel = regexp.MustCompile(
	`^(?:图中|图上)?(?:边界防护|边界设备|边界)?(?:为|是|标为|标注为)?([^，,。；;]{2,36})[，,](?:未标为|未标注为|未写为)([^，,。；;]{2,36})[。]?$`)

// boundaryAliasQuestion 用途 区分边界设备的同类称谓与同一实例，不把名称不同判为缺陷。
// 参数 observed 为图上实际标签及未标称谓，quote 为已核实的报告原句。
// 返回值 报告明确使用该同类称谓时提示核对设备，其他情况沿用原核验说明。
func boundaryAliasQuestion(observed, quote string) string {
	labels := observedBoundaryLabel.FindStringSubmatch(observed)
	if labels == nil || labels[1] == labels[2] || !targetAssetNamesMatch(labels[1], labels[2]) ||
		len(topologyNameSynonyms(topologyLabelKey(labels[1]))) == 0 || len(topologyCurrentSentences(quote)) == 0 {
		return ""
	}
	if _, ok := topologyExactLabelQuote(quote, labels[2]); !ok {
		return ""
	}
	return "图中标注“" + labels[1] + "”，报告 R02 写“" + labels[2] + "”，请核实是否为同一台边界设备。"
}

var topologyMissingBoundary = regexp.MustCompile(
	`^(?:图中|图上)?` + topologyBoundaryZone + `(?:和|与|及)` + topologyBoundaryZone +
		`(?:之间)?(?:直连|直接相连),?(?:未标注|未设置|没有)([^,]{2,48})$`)

// topologyExplicitConflict 用途 验证图文冲突有同一对象的明确反向陈述。
// 参数 item 为图示声明，source 为完整原段，quote 为已定位的原句。
// 返回值 仅当原文否定相同归属或图声明两区直连而正文有对应防护时为真。
func topologyExplicitConflict(item topologyVisionItem, source, quote string) bool {
	if topologyObservationSupported(item, source, quote) {
		return false
	}
	switch item.Dimension {
	case "boundary":
		pair := topologyMissingBoundary.FindStringSubmatch(topologyLabelKey(item.Observed))
		if pair == nil {
			return false
		}
		claim := pair[1] + "与" + pair[2] + "之间的" + pair[3]
		return topologyBoundaryMatches(claim, quote) && topologyBoundaryMatches(claim, source)
	case "deployment":
		for _, fact := range topologyPlacementList(item.Observed, true) {
			denial := fact.parent + "未部署" + fact.member
			if topologyLabelKey(quote) != denial {
				continue
			}
			for _, sentence := range interconnectionSentence.FindAllString(source, -1) {
				if topologyLabelKey(sentence) == denial {
					return true
				}
			}
		}
	}
	return false
}
