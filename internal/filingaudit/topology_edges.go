package filingaudit

import (
	"slices"
	"strings"
)

// topologyEdge 保留原图线型和端点层级，不把包含、同框或经由展开为直连。
type topologyEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Via   string `json:"via"`
	Kind  string `json:"kind"`
	Basis string `json:"basis"`
}

// diagramRelation 用途 校验图示依据，保留方向及外框，拒绝把推断和共现记为图中连线。
// 参数 无。
// 返回值 图示关系的核对标签，不可作为图中事实时为空。
func (edge topologyEdge) diagramRelation() string {
	if _, _, ok := topologyLinkPair(edge.From + "→" + edge.To); !ok || edge.Via != "" && edge.Kind != "via" {
		return ""
	}
	line := edge.Basis == "line" || edge.Basis == "dashed"
	arrow := edge.Basis == "arrow"
	switch edge.Kind {
	case "directed", "access":
		if arrow {
			return edge.From + "→" + edge.To
		}
	case "undirected":
		if line {
			return edge.From + "—" + edge.To
		}
	case "mutual":
		if arrow {
			return edge.From + "↔" + edge.To
		}
	case "via":
		if (line || arrow) && specificTargetAssetName(edge.Via) && comparable(edge.Via) != comparable(edge.From) && comparable(edge.Via) != comparable(edge.To) {
			return edge.From + " 经 " + edge.Via + " 访问 " + edge.To
		}
	case "group", "region":
		if edge.Basis == "frame" || line || arrow {
			return edge.From + "—" + edge.To + "（框）"
		}
	}
	return ""
}

// topologyEdges 用途 按每条图示关系查验正文，保留同图其他待核端点。
// 参数 job 为图及正文来源，edges 为模型结构化转录，nodes 为图中成员及归属。
// 参数 dimensions 为已验收的图文摘要，legacy 为同次回执中旧格式的端点。
// 返回值 支持逐项定位的关系明细，不纳入同框推断。
func topologyEdges(job targetVisionJob, edges []topologyEdge, nodes []topologyVisionAsset,
	dimensions []AuditSubcheck, legacy []string,
) []AuditSubcheck {
	var checks []AuditSubcheck
	seen := map[string]bool{}
	for _, dimension := range dimensions {
		if dimension.Key == topologyDimensionKey("links") && dimension.Status == "issue_found" {
			seen[dimension.Evidence[0].Quote] = true
			checks = append(checks, dimension)
		}
	}
	// 同一端点对的结构化线型优先，不允许旧字符串复活已经排除的同框推断。
	typed := make(map[[2]string]bool)
	for _, edge := range edges {
		typed[[2]string{topologyLabelKey(edge.From), topologyLabelKey(edge.To)}] = true
	}
	legacy = slices.DeleteFunc(legacy, func(pair string) bool {
		from, to, ok := topologyLinkPair(pair)
		return !ok || typed[[2]string{topologyLabelKey(from), topologyLabelKey(to)}]
	})
	parsed := map[string]topologyLinkText{}
	sources := slices.Concat(job.sources, job.linkSources)
	for _, edge := range edges {
		label := edge.diagramRelation()
		if label == "" || seen[label] {
			continue
		}
		seen[label] = true
		var refs []Evidence
		var related []Evidence
		reason := "请核实图示关系「" + label + "」对应的正文说明，不能由同框或名称共现认定直连。"
		for _, src := range sources {
			ref := src.Ref
			if ref.materialKey() != job.doc.materialKey() || ref.Kind != "" || ref.Location == "" {
				continue
			}
			text := src.Prompt.Text
			links, ok := parsed[text]
			if !ok {
				links = parseTopologyLinks(text)
				parsed[text] = links
			}
			if quote := edge.reportQuote(links); quote != "" {
				ref.Quote = evidenceQuote(quote)
				refs = []Evidence{ref}
				break
			}
			if hint, quote := edge.endpointHint(links, nodes, text); hint != "" && len(related) == 0 {
				reason = hint
				ref.Quote = evidenceQuote(quote)
				related = []Evidence{ref}
			}
		}
		check := topologyFact(job, "links", topologyLinkTitle, label, reason, refs)
		if len(refs) == 0 {
			check.Evidence = append(check.Evidence, related...)
		}
		checks = append(checks, check)
	}
	return append(checks, topologyLinkReceipts(job, legacy, nil, nil)...)
}

// reportQuote 用途 要求经由同一中继、方向明确或正文确有互通，区域与组不向成员下推。
// 参数 links 为一段正文内的正向连接和访问路径。
// 返回值 与图示端点及关系相符的原句，无证据则为空。
func (edge topologyEdge) reportQuote(links topologyLinkText) string {
	from, to := topologyLabelKey(edge.From), topologyLabelKey(edge.To)
	for _, path := range links.paths {
		if edge.Kind == "via" && path.actor == from && path.relay == topologyLabelKey(edge.Via) && path.target == to {
			return path.quote
		}
		if edge.Kind == "access" && (path.actor == from && path.relay == to || path.relay == from && path.target == to) {
			return path.quote
		}
	}
	if edge.Kind == "via" {
		return ""
	}
	for _, clause := range links.clauses {
		body := topologyLabelKey(clause.quote)
		if edge.Kind == "access" && (body == from+"访问"+to || body == from+"登录"+to) {
			return clause.quote
		}
		if !topologyNamesConnected(clause, edge.From, edge.To) {
			continue
		}
		switch edge.Kind {
		case "mutual":
			if !containsOne(body, []string{"互通", "互联", "双向", "↔"}) {
				continue
			}
		case "access", "directed":
			if strings.Index(body, from) > strings.Index(body, to) || containsOne(body, []string{"互通", "互联", "相连", "↔"}) {
				continue
			}
		}
		return clause.quote
	}
	return ""
}

// endpointHint 用途 提示同一主体在正文中使用了不同的访问入口，不据此认定别名。
// 参数 links 为段落访问路径，nodes 为当前图成员，text 为保留逗号的原文。
// 返回值 指代或范围疑点及对应原句，不能作为直连证据。
func (edge topologyEdge) endpointHint(links topologyLinkText, nodes []topologyVisionAsset, text string) (string, string) {
	for _, path := range links.paths {
		if path.actor == topologyLabelKey(edge.From) && path.relay != topologyLabelKey(edge.To) {
			return "图中「" + edge.From + "」连接「" + edge.To + "」，正文为「" + path.quote + "」，请核对入口名称和指代。", path.quote
		}
	}
	if edge.Kind == "group" || edge.Kind == "region" {
		for _, node := range nodes {
			if node.Parent != edge.To || !specificTargetAssetName(node.Name) {
				continue
			}
			for _, sentence := range interconnectionSentence.FindAllString(text, -1) {
				// “服务器，与存储和数据库互通”保留原句。只作关联线索，不换算成区域的直连。
				rest, ok := strings.CutPrefix(topologyLabelKey(sentence), topologyLabelKey(edge.From))
				peers := topologyJoinedPeers.FindStringSubmatch(strings.TrimLeft(rest, "，,"))
				if !ok || len(links.clauses) == 0 || peers == nil || topologyLinkUnconfirmed.MatchString(sentence) {
					continue
				}
				names := strings.FieldsFunc(peers[1], func(r rune) bool { return strings.ContainsRune("、和及", r) })
				if slices.Contains(names, topologyLabelKey(node.Name)) {
					return "正文说明与「" + node.Name + "」互通，请核实其所属的「" + node.Parent + "」及连接范围。", sentence
				}
			}
		}
	}
	return "", ""
}

// corroborateLinkSummary 用途 将摘要的端点索引绑定到唯一图示关系，保留原图线型和方向。
// 参数 items 为四维声明，edges 为结构化连线，摘要不能添加清单中不存在的边。
// 返回值 待回查引文的维度声明，重复或无法唯一绑定的关系不参与整图验收。
func corroborateLinkSummary(items []topologyVisionItem, edges []topologyEdge) []topologyVisionItem {
	for i, item := range items {
		if item.Dimension != "links" || item.Status == "unreadable" {
			continue
		}
		from, to, ok := topologyLinkPair(item.Observed)
		items[i].Observed = ""
		if !ok || item.Status != "match" && item.Status != "conflict" {
			continue
		}
		for _, edge := range edges {
			label := edge.diagramRelation()
			if label == "" || edge.From != from || edge.To != to {
				continue
			}
			if items[i].edge != nil && label != items[i].Observed {
				items[i].Observed = ""
				break
			}
			items[i].edge = &edge
			items[i].Observed = label
		}
	}
	return items
}
