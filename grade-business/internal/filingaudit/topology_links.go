package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

const topologyLinkTitle = "拓扑图设备连线"

// topologyLinkPair 用途 统一新旧图示中的箭头，只接受两个可区分的具体端点。
// 参数 observed 为视觉回执逐条转录的图中连线。
// 返回值 两端原样标签和是否可用于独立比对。
func topologyLinkPair(observed string) (string, string, bool) {
	from, to, ok := strings.Cut(strings.ReplaceAll(observed, "->", "→"), "→")
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if !ok || strings.ContainsAny(from+to, "→<>。；;，,、\n") ||
		!specificTargetAssetName(from) || !specificTargetAssetName(to) ||
		comparable(from) == "" || comparable(to) == "" || comparable(from) == comparable(to) {
		return "", "", false
	}
	return from, to, true
}

// topologyLinkReceipts 用途 逐条核对图上的连线，保留没有同报告正向依据的具体端点。
// 参数 job 为原图和正文，connections 为图示连线，items 为维度声明，dimensions 为有图文证据的回执。
// 返回值 同图各连线的独立核验结果，格式无效的端点不作为图示事实。
func topologyLinkReceipts(job targetVisionJob, connections []string, items []topologyVisionItem,
	dimensions []AuditSubcheck,
) []AuditSubcheck {
	seen := make(map[string]bool)
	var checks []AuditSubcheck
	for _, check := range dimensions {
		if check.Key == topologyDimensionKey("links") {
			seen[topologyLabelKey(strings.ReplaceAll(check.Evidence[0].Quote, "->", "→"))] = true
			checks = append(checks, check)
		}
	}
	// 只有图示转录可独立查找正文。仅维度回执中的错引不改用其他段落判为已核。
	transcribed := len(connections)
	for _, item := range items {
		if item.Dimension == "links" && (item.Status == "match" || item.Status == "conflict") {
			connections = append(connections, item.Observed)
		}
	}
	sources := slices.Concat(job.sources, job.linkSources)
	parsed := make(map[string]topologyLinkText)
	for i, connection := range connections {
		from, to, ok := topologyLinkPair(connection)
		label := from + "→" + to
		key := topologyLabelKey(label)
		if !ok || seen[key] {
			continue
		}
		seen[key] = true
		var refs []Evidence
		if i < transcribed {
			refs = topologyLinkSources(job.doc, sources, parsed, from, to)
		}
		checks = append(checks, topologyLinkReceipt(job, label, refs))
	}
	return checks
}

// topologyLinkSources 用途 从送核段落中查找能证实当前连线的可定位原句。
// 参数 doc 为原图所属报告，sources 为允许的正文来源，parsed 仅在本图复用分句，from 和 to 为端点。
// 返回值 第一处可回查的同报告文字依据，无依据时为空。
func topologyLinkSources(doc Document, sources []preparedSource, parsed map[string]topologyLinkText,
	from, to string,
) []Evidence {
	for _, source := range sources {
		if source.Ref.materialKey() != doc.materialKey() || source.Ref.Kind != "" || source.Ref.Location == "" {
			continue
		}
		body := source.Prompt.Text
		links, ok := parsed[body]
		if !ok {
			links = parseTopologyLinks(body)
			parsed[body] = links
		}
		if quote := links.quote(from, to); quote != "" {
			ref := source.Ref
			ref.Quote = evidenceQuote(quote)
			return []Evidence{ref}
		}
	}
	return nil
}

// topologyLinkReceipt 用途 绑定同图具体端点，区分逐条核实与正文缺证。
// 参数 job 为原图归属，label 为端点对，refs 为明确证明这条连接的正文原句。
// 返回值 独立的连线检查，缺少正文时只保留原图证据。
func topologyLinkReceipt(job targetVisionJob, label string, refs []Evidence) AuditSubcheck {
	check := targetImageReceipt(job, topologyDimensionKey("links"), topologyLinkTitle,
		label, "报告正文明确记载了图示连线「"+label+"」。", "", nil, refs)
	check.ScopeKey = fieldSubcheckScope(job.doc, job.image.Location+"\x00"+topologyLabelKey(label))
	if len(refs) == 0 {
		check.Status = "insufficient_evidence"
		check.Message = unverifiedLinkMessage(label)
	}
	return check
}

// unverifiedLinkMessage 用途 生成逐边核对的标准说明，供同图汇总识别已列出的待核。
// 参数 label 为视觉回执中可辨认的两个端点。
// 返回值 未能从对应报告证实连接时的核对说明。
func unverifiedLinkMessage(label string) string {
	return "图中可见「" + label + "」，送核正文未能证实这两个端点相连，请核对报告中的连接说明。"
}

var topologyConnectionVerb = regexp.MustCompile(
	`^` + interconnectionActual + `(?:直接)?(?:连接(?:到|至)?|接入|接到|直连|连通|相连|互联(?:互通)?|联通|互通|` +
		interconnectionArrow + `)$`)

const topologyMutualVerb = `(?:之间)?` + interconnectionActual +
	`(?:直接)?(?:相连|互联(?:互通)?|互通|连通|联通|直连|连接)`

var topologyLocalVia = regexp.MustCompile(
	`^(?:本|该)(?:系统|平台|应用)` + interconnectionActual + `(?:通过|经由|经)`)

var topologyJoinedPeers = regexp.MustCompile(
	`^([^,、与和]{2,48}?),?(?:还|也|同时)?` + interconnectionJoin +
		`(?:分别)?([^,]+?),?(?:均|分别)?` + topologyMutualVerb + `$`)

// 区分额外的经由关系和目的地名称本身含有“接入”等字样。
var topologyIndirectPeers = regexp.MustCompile(`通过|经由|[^、]经[^、]{2,}|(?:分别|均|再)(?:连接|接入|访问)`)

var topologyLinkUnconfirmed = regexp.MustCompile(
	`拟将|规划|待确认|未确认|未明确|待核|禁止|断开|不允许|不得|未能|不能|` +
		`(?:不|未|无|待|拟|无法|没有|尚未)(?:直接|实现|建立)?(?:连接|接入|互联|联通|连通|互通|直连|相连|通过|经由|访问|登录)`)

// topologyLinkText 保留同一来源内的有效分句及由完整路径证实的相邻边。
type topologyLinkText struct {
	clauses []interconnectionClause
	paths   []topologyAccessPath
	peers   []topologyPeerGroup
}

type topologyAccessPath struct{ actor, relay, target, quote string }

type topologyPeerGroup struct {
	actor, quote string
	others       []string
}

// peerQuote 用途 限定每一条并列关系都包含原句主语，不把两个宾语互相连线。
// 参数 first、second 为两个归一后的端点，mutual 指示是否必须明确双向互通。
// 返回值 支持本对端点的完整原句，没有对应关系时为空。
func (links topologyLinkText) peerQuote(first, second string, mutual bool) string {
	for _, group := range links.peers {
		if mutual && !containsOne(group.quote, []string{"互通", "互联", "双向", "↔"}) {
			continue
		}
		if group.actor == first && slices.Contains(group.others, second) ||
			group.actor == second && slices.Contains(group.others, first) {
			return group.quote
		}
	}
	return ""
}

// 中文原文常在“通过设备”和“访问目标”前后停顿，允许逗号，但不跨越另一个主语或句号。
var topologyAccessRoute = regexp.MustCompile(
	`(?:^|[，,])([^，,]{2,48}?)[，,]?\s*(?:通过|经由|经)([^，,]{2,48}?)[，,]?\s*` +
		`(?:访问|登录|接入|连接到?)([^，,]{2,48})(?:[，,]|$)`)

// parseTopologyLinks 用途 在完整上下文过滤历史、计划和否定后，分别提取互通对象与访问路径。
// 参数 text 为同一报告的可引用原段。
// 返回值 可复用的声明及访问路径，不含跨段拼接或推断连线。
func parseTopologyLinks(text string) topologyLinkText {
	var links topologyLinkText
	if interconnectionOffline.MatchString(normalizeInterconnectionText(text)) {
		return links
	}
	for _, sentence := range topologyCurrentSentences(text) {
		for _, clause := range interconnectionClauses(sentence, "") {
			links.clauses = append(links.clauses, clause)
			links.addPeers(clause.quote)
		}
		if strings.ContainsAny(sentence, "，,") {
			links.addPeers(sentence)
		}
		for _, route := range topologyAccessRoute.FindAllStringSubmatch(sentence, -1) {
			links.paths = append(links.paths, topologyAccessPath{
				topologyLabelKey(route[1]), topologyLabelKey(route[2]), topologyLabelKey(route[3]),
				strings.Trim(route[0], "，, "),
			})
		}
	}
	return links
}

// addPeers 用途 保留并列宾语的共同主语、互通关系与原有停顿。
// 参数 quote 为未经改写的连续句子或独立分句。
// 返回值 无，含额外中继或另一连接谓语的句子不写入。
func (links *topologyLinkText) addPeers(quote string) {
	body := topologyRelationSubject.ReplaceAllString(topologyLabelKey(quote), "")
	group := topologyJoinedPeers.FindStringSubmatch(body)
	if group == nil || topologyIndirectPeers.MatchString(group[2]) {
		return
	}
	links.peers = append(links.peers, topologyPeerGroup{
		actor: topologyLocalVia.ReplaceAllString(group[1], ""), quote: quote, others: topologyMemberSeparator.Split(group[2], -1),
	})
}

// topologyConnectionClause 用途 核实原句明确描述了图示两端当前的连接，排除历史、意向和转述。
// 参数 text 为同一报告来源，from 和 to 为图中两端节点。
// 返回值 可定位的正向连接原句，证据不足时为空。
func topologyConnectionClause(text, from, to string) string {
	return parseTopologyLinks(text).quote(from, to)
}

// quote 用途 为旧式连线查找明确连接、共同主语互通或完整路径中的相邻两端。
// 参数 from 和 to 为从图中读取的起点和终点。
// 返回值 保留原始标点的可定位引文，无充分依据时为空。
func (links topologyLinkText) quote(from, to string) string {
	if !specificTargetAssetName(from) || !specificTargetAssetName(to) || comparable(from) == comparable(to) {
		return ""
	}
	if quote := links.peerQuote(topologyLabelKey(from), topologyLabelKey(to), false); quote != "" {
		return quote
	}
	for _, clause := range links.clauses {
		if topologyNamesConnected(clause, from, to) {
			return clause.quote
		}
	}
	if len(links.paths) > 0 {
		from, to = topologyLabelKey(from), topologyLabelKey(to)
		for _, path := range links.paths {
			if path.actor == from && path.relay == to || path.relay == from && path.target == to {
				return path.quote
			}
		}
	}
	return ""
}

// topologyNamesConnected 用途 核对单个谓语两侧的完整名称，不截取较长的设备名。
// 参数 clause 为排除非当前事实的原句，from 和 to 为已核验的图示端点。
// 返回值 关系只绑定这两个节点时为真，共同接入第三方或设备清单为假。
func topologyNamesConnected(clause interconnectionClause, from, to string) bool {
	if !containsTopologyAssetSubject(clause.quote, from) || !containsTopologyAssetSubject(clause.quote, to) {
		return false
	}
	text := topologyRelationSubject.ReplaceAllString(topologyLabelKey(clause.quote), "")
	first, second := topologyLabelKey(from), topologyLabelKey(to)
	if strings.Index(text, first) > strings.Index(text, second) {
		first, second = second, first
	}
	rest, start := strings.CutPrefix(text, first)
	middle, end := strings.CutSuffix(rest, second)
	if !start || !end {
		return false
	}
	if slices.Contains([]string{"访问", "读取", "调取"}, middle) && strings.HasSuffix(second, "数据库") {
		return directsToSystemDatabase(clause, "")
	}
	return topologyConnectionVerb.MatchString(middle) || topologyViaConnection.MatchString(middle)
}

var topologyViaConnection = regexp.MustCompile(
	`^` + interconnectionActual + interconnectionVia + `(?:连接(?:到|至)?|接入|连通)$`)

// 兼容旧版同段回执中的完整图示句，新回执统一要求单条端点对。
var topologyLegacyConnection = regexp.MustCompile(
	`^([\p{Han}a-z0-9._-]{2,48}?)(?:连接(?:到|至)?|接入|直连)([\p{Han}a-z0-9._-]{2,48})$`)

// topologyLinkQuote 用途 复核维度回执指定的端点和引文，防止截掉规划、否定等上下文。
// 参数 item 为连线声明，source 为同报告已定位段落，quote 为已核实的连续引文。
// 返回值 能证明本条连接的具体原句，无对应关系时为空。
func topologyLinkQuote(item topologyVisionItem, source, quote string) string {
	if edge := item.edge; edge != nil {
		if item.Status == "conflict" {
			if edge.Kind == "directed" || edge.Kind == "undirected" {
				return topologyDeniedLink(source, quote, edge.From, edge.To)
			}
			return ""
		}
		cited := edge.reportQuote(parseTopologyLinks(quote))
		full := edge.reportQuote(parseTopologyLinks(source))
		if cited != "" && strings.Contains(full, cited) {
			return full
		}
		return ""
	}
	from, to, ok := topologyLinkPair(item.Observed)
	if !ok {
		legacy := topologyLegacyConnection.FindStringSubmatch(topologyLabelKey(item.Observed))
		if len(legacy) != 3 || !strings.Contains(topologyLabelKey(quote), legacy[0]) {
			return ""
		}
		// 完整保留旧图示中的经由路径，避免只用首尾节点认可不同中间设备。
		from, to = legacy[1], legacy[2]
	}
	if item.Status == "conflict" {
		return topologyDeniedLink(source, quote, from, to)
	}
	clause := topologyConnectionClause(quote, from, to)
	if clause == "" {
		return ""
	}
	full := topologyConnectionClause(source, from, to)
	if !strings.Contains(full, clause) {
		return ""
	}
	return full
}

// topologyDeniedLink 用途 只有正文明确否认图示两端连接时才允许发布冲突。
// 参数 source 为完整段落，quote 为真实引文，from 和 to 为图示两端。
// 返回值 明确的否定原句，其他情形留待人工核对。
func topologyDeniedLink(source, quote, from, to string) string {
	for _, clause := range interconnectionClauses(source, "") {
		if !clause.online || !strings.Contains(quote, clause.quote) {
			continue
		}
		pair := from + "与" + to
		if slices.Contains([]string{
			from + "未连接" + to, from + "不连接" + to, from + "未接入" + to, from + "不接入" + to,
			pair + "不互联", pair + "未互联", pair + "不相连",
		}, clause.quote) {
			return clause.quote
		}
	}
	return ""
}
