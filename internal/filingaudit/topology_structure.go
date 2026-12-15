package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
)

type diagramLinkReceipt struct {
	From   string     `json:"from"`
	To     string     `json:"to"`
	Via    string     `json:"via"`
	Report aiCitation `json:"report"`
}

// visionLabel 用途 读取单条字符串或旧版名称对象的图上标签。
// 参数 value 为原数组中的一项。
// 返回值 去空白后的原名，无法解码时为空。
func visionLabel(value json.RawMessage) string {
	var name string
	if json.Unmarshal(value, &name) != nil {
		var item struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(value, &item) != nil {
			return ""
		}
		name = item.Name
	}
	return strings.TrimSpace(name)
}

// decodeVisionStrings 用途 兼容新版字符串数组及旧版名称对象的视觉回执。
// 参数 raw 为原始图示名称数组。
// 返回值 去空后的字符串列表，无法解码为空。
func decodeVisionStrings(raw []byte) []string {
	var values []json.RawMessage
	if json.Unmarshal(raw, &values) != nil {
		return nil
	}
	var out []string
	for _, value := range values {
		if name := visionLabel(value); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// appendVisionStringReceipts 用途 核对图上安全域名称或边界设备是否在同份 R02 相应位置有描述。
// 参数 job、names、dimension、title 为视觉任务、图上名称、核验维度和卡片标题。
// 返回值 可以绑定原图及报告文字的核验回执。
func appendVisionStringReceipts(job targetVisionJob, names []string, dimension, title string) []AuditSubcheck {
	var checks []AuditSubcheck
	seen := make(map[string]bool)
	for _, name := range names {
		key := topologyLabelKey(name)
		if seen[key] || !specificTargetAssetName(name) {
			continue
		}
		seen[key] = true
		if dimension == "boundary" {
			if boundary, found := topologyBoundaryEvidence(job, name); found {
				checks = append(checks, topologyFact(job, dimension, title, name, "", []Evidence{boundary}))
				continue
			}
		}
		var ref Evidence
		var ok bool
		if dimension == "zones" {
			ref, ok = topologyZoneEvidence(job, name)
		}
		if !ok && (dimension != "zones" || !qualifiedZoneLabel.MatchString(key)) {
			ref, ok = targetAliasReport(job, name)
		}
		if !ok {
			checks = append(checks, topologyFact(job, dimension, title, name, "请核实图中「"+name+"」的名称及归属。", nil))
			continue
		}
		if dimension == "boundary" {
			ref.Quote = topologyBoundaryClause(job, ref)
			if ref.Quote == "" {
				checks = append(checks, topologyFact(job, dimension, title, name, "请核实「"+name+"」在边界的防护职责。", nil))
				continue
			}
		}
		checks = append(checks, topologyFact(job, dimension, title, name, "", []Evidence{ref}))
	}
	return checks
}

// topologyPeerSources 用途 从已脱敏的同一报告提取当前对象的实际互联短句。
// 参数 doc、sources 为图像原件和本对象已有的送审来源。
// 返回值 仅供连线核验的补充原句，排除历史、规划、异件及无关段落。
func topologyPeerSources(doc Document, sources []preparedSource) []preparedSource {
	claims := reportInterconnectionClaims(doc)
	refs := slices.Concat(claims.present, claims.related)
	var peers []preparedSource
	for _, src := range sources {
		if src.Ref.materialKey() != doc.materialKey() || src.Ref.Kind != "" || src.Prompt.Metadata == nil ||
			src.Prompt.Metadata.SectionCode == "R02" || src.Prompt.ID == "" {
			continue
		}
		for _, ref := range refs {
			if ref.Location != src.Ref.Location || ref.Quote == "" || !strings.Contains(src.Prompt.Text, ref.Quote) {
				continue
			}
			src.Prompt.Text = ref.Quote
			peers = append(peers, src)
			break
		}
		if len(peers) >= topologyAssetPromptTextLimit {
			break
		}
	}
	return peers
}

// compareStructuredTopology 用途 以同报告原文做结构化分区、设备和外部连接的逐项互证。
// 参数 job 为本图与同报告来源，reply 为模型转录，scene 为同图已分类的节点和区域。
// 返回值 有图文依据的检查点，逐条连线另与维度回执一起结算。
func compareStructuredTopology(job targetVisionJob, reply topologyVisionReceipt, scene topologyScene) []AuditSubcheck {
	checks := topologyGraphNodes(job, scene.devices, scene.nodes)
	extra := appendVisionStringReceipts(job, decodeVisionStrings(reply.Boundaries), "boundary", "拓扑图边界设备")
	extra = append(extra, appendVisionStringReceipts(job, scene.zones, "zones", "拓扑图安全域")...)
	checks = append(checks, extra...)
	index := indexPreparedSources(job.sources)
	// 新旧区域标签均已在本图索引内读取并核实，旧版 report 不再触发第二次发布。
	links := decodeVisionItems[diagramLinkReceipt](reply.ExternalLinks)
	if len(links) > 30 {
		return checks
	}
	for _, link := range links {
		if link.From == "" || link.To == "" || comparable(link.From) == comparable(link.To) {
			continue
		}
		observed := link.From + " → " + link.To
		item := topologyVisionItem{Dimension: "links", Status: "match", Observed: observed, Citation: link.Report}
		refs, ok := topologyDimensionSource(job, item, index)
		if !ok {
			continue
		}
		ref := refs[0]
		quote := topologyConnectionClause(ref.Quote, link.From, link.To)
		if quote == "" || link.Via != "" && !strings.Contains(comparable(quote), comparable(link.Via)) {
			continue
		}
		ref.Quote = evidenceQuote(quote)
		checks = append(checks, targetImageReceipt(job, topologyDimensionKey("links"), "拓扑图外部连线",
			observed, "拓扑图与报告正文均载明「"+observed+"」。", "", nil, []Evidence{ref}))
	}
	return checks
}

// topologyBoundaryClause 用途 确认边界设备的正文实填涉及边界或隔离职责。
// 参数 job、ref 为本图任务和已经匹配的设备名称出处。
// 返回值 连续的边界设备职责原句，仅有设备名称时为空。
func topologyBoundaryClause(job targetVisionJob, ref Evidence) string {
	for _, source := range job.sources {
		if !topologyReportSource(job, source) || source.Ref.Location != ref.Location {
			continue
		}
		for _, clause := range topologyQuantityClauses(strings.Join(topologyCurrentSentences(source.Prompt.Text), "。")) {
			if containsTopologyAssetSubject(clause, ref.Quote) && containsOne(clause, []string{"边界", "隔离", "访问控制"}) &&
				!containsOne(clause, []string{"未配置", "未部署", "无边界", "不隔离"}) {
				return strings.TrimSpace(clause)
			}
		}
	}
	return ""
}
