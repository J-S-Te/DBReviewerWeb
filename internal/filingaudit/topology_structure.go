package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
)

type diagramZoneReceipt struct {
	Name   string     `json:"name"`
	Report aiCitation `json:"report"`
}

type diagramLinkReceipt struct {
	From   string     `json:"from"`
	To     string     `json:"to"`
	Via    string     `json:"via"`
	Report aiCitation `json:"report"`
}

// decodeVisionStrings 用途 兼容新版字符串数组及旧版 {name} 对象的视觉回执。
// 参数 raw 为 zones/boundaries/connections 的 JSON 数组。
// 返回值 去空后的字符串列表，无法解码为空。
func decodeVisionStrings(raw []byte) []string {
	var values []json.RawMessage
	if json.Unmarshal(raw, &values) != nil {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		var name string
		if json.Unmarshal(value, &name) != nil {
			var item struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(value, &item) != nil {
				continue
			}
			name = item.Name
		}
		if name = strings.TrimSpace(name); name != "" {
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
	for _, name := range names {
		ref, ok := targetAliasReport(job, name)
		if !ok && dimension == "zones" {
			ref, ok = topologyZoneEvidence(job, name)
		}
		if !ok {
			if specificTargetAssetName(name) {
				checks = append(checks, topologyFact(job, dimension, title, name, "请核实图中「"+name+"」的名称及归属。", nil))
			}
			continue
		}
		if dimension == "boundary" {
			ref.Quote = topologyBoundaryClause(job, ref)
			if ref.Quote == "" {
				checks = append(checks, topologyFact(job, dimension, title, name, "请核实「"+name+"」在边界的防护职责。", nil))
				continue
			}
		}
		if check, ok := topologyStringReceipt(job, dimension, title, name, []Evidence{ref}); ok {
			checks = append(checks, check)
		}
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

// topologyStringReceipt 用途 生成图中结构标签和同报告原文的比对回执。
// 参数 job、dimension、title、observed、refs 为图像任务、维度、标题、图示与报告依据。
// 返回值 已核结构项及是否有可发布证据。
func topologyStringReceipt(job targetVisionJob, dimension, title, observed string, refs []Evidence) (AuditSubcheck, bool) {
	if len(refs) == 0 || strings.TrimSpace(observed) == "" {
		return AuditSubcheck{}, false
	}
	return targetImageReceipt(job, topologyDimensionKey(dimension), title, observed,
		"拓扑图与报告正文均明确记载「"+observed+"」。", "", nil, refs), true
}

// compareStructuredTopology 用途 以同报告原文做结构化分区、设备和外部连接的逐项互证。
// 参数 job 为本图与同报告来源，reply 为模型转录。
// 返回值 有图文依据的检查点，逐条连线另与维度回执一起结算。
func compareStructuredTopology(job targetVisionJob, reply topologyVisionReceipt) []AuditSubcheck {
	devices := decodeVisionItems[topologyVisionAsset](reply.Devices)
	if len(devices) == 0 {
		devices = decodeVisionItems[topologyVisionAsset](reply.Assets)
	}
	checks := topologyGraphNodes(job, devices, decodeVisionItems[topologyVisionAsset](reply.Nodes))
	extra := appendVisionStringReceipts(job, decodeVisionStrings(reply.Boundaries), "boundary", "拓扑图边界设备")
	extra = append(extra, appendVisionStringReceipts(job, decodeVisionStrings(reply.Zones), "zones", "拓扑图安全域")...)
	checks = append(checks, extra...)
	index := indexPreparedSources(job.sources)
	zones := decodeVisionItems[diagramZoneReceipt](reply.Zones)
	if len(zones) <= 30 {
		for _, zone := range zones {
			if zone.Name == "" || len([]rune(zone.Name)) > 64 {
				continue
			}
			item := topologyVisionItem{Dimension: "zones", Status: "match", Observed: zone.Name, Citation: zone.Report}
			ref, ok := topologyDimensionSource(job, item, index)
			if ok && containsTopologyAssetSubject(ref.Quote, zone.Name) {
				checks = append(checks, targetImageReceipt(job, topologyDimensionKey("zones"), "拓扑图安全域分区",
					zone.Name, "拓扑图与 R02 均标有「"+zone.Name+"」。", "", nil, []Evidence{ref}))
			}
		}
	}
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
		ref, ok := topologyDimensionSource(job, item, index)
		quote := topologyConnectionClause(ref.Quote, link.From, link.To)
		if !ok || quote == "" || link.Via != "" && !strings.Contains(comparable(quote), comparable(link.Via)) {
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
		if source.Ref.materialKey() != ref.materialKey() || source.Ref.Location != ref.Location {
			continue
		}
		for _, clause := range topologyQuantityClauses(source.Prompt.Text) {
			if containsTopologyAssetSubject(clause, ref.Quote) && containsOne(clause, []string{"边界", "隔离", "访问控制"}) &&
				!containsOne(clause, []string{"未配置", "未部署", "无边界", "不隔离"}) {
				return strings.TrimSpace(clause)
			}
		}
	}
	return ""
}
