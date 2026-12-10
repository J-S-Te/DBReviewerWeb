package filingaudit

import (
	"encoding/json"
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
	var values []string
	if json.Unmarshal(raw, &values) == nil {
		out := make([]string, 0, len(values))
		for _, value := range values {
			if strings.TrimSpace(value) != "" {
				out = append(out, strings.TrimSpace(value))
			}
		}
		return out
	}
	var objects []struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &objects) != nil {
		return nil
	}
	out := make([]string, 0, len(objects))
	for _, item := range objects {
		if strings.TrimSpace(item.Name) != "" {
			out = append(out, strings.TrimSpace(item.Name))
		}
	}
	return out
}

func appendVisionStringReceipts(job targetVisionJob, names []string, dimension, title string) []AuditSubcheck {
	var checks []AuditSubcheck
	for _, name := range names {
		ref, ok := targetAliasReport(job, name)
		if !ok {
			continue
		}
		if check, ok := topologyStringReceipt(job, dimension, title, name, []Evidence{ref}); ok {
			checks = append(checks, check)
		}
	}
	return checks
}

func topologyStringReceipt(job targetVisionJob, dimension, title, observed string, refs []Evidence) (AuditSubcheck, bool) {
	if len(refs) == 0 || strings.TrimSpace(observed) == "" {
		return AuditSubcheck{}, false
	}
	return targetImageReceipt(job, topologyDimensionKey(dimension), title, observed,
		"拓扑图与 R02 均明确记载「"+observed+"」。", "", nil, refs), true
}

// compareStructuredTopology 用途 以同报告 R02 做结构化分区、设备和外部连接的逐项互证。
// 参数 job、reply 为同一本报告、其图像和模型转录。
// 返回值 原件引文及图像双边均得到确认的检查点。设备差异仍走既有预警收口。
func compareStructuredTopology(job targetVisionJob, reply topologyVisionReceipt) []AuditSubcheck {
	devices := decodeVisionItems[topologyVisionAsset](reply.Devices)
	if len(devices) == 0 {
		devices = decodeVisionItems[topologyVisionAsset](reply.Assets)
	}
	checks := targetTopologyAssets(job, devices)
	extra := appendVisionStringReceipts(job, decodeVisionStrings(reply.Boundaries), "boundary", "拓扑图边界设备")
	extra = append(extra, appendVisionStringReceipts(job, decodeVisionStrings(reply.Zones), "zones", "拓扑图安全域")...)
	for _, connection := range decodeVisionStrings(reply.Connections) {
		from, to, ok := strings.Cut(connection, "->")
		if !ok || strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" {
			continue
		}
		ref, found := targetAliasReport(job, from)
		if !found {
			continue
		}
		toRef, toFound := targetAliasReport(job, to)
		if !toFound || toRef.materialKey() != ref.materialKey() {
			continue
		}
		if check, ok := topologyStringReceipt(job, "links", "拓扑图连接关系", connection, []Evidence{ref, toRef}); ok {
			extra = append(extra, check)
		}
	}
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
		if !ok || !containsTopologyAssetSubject(ref.Quote, link.From) || !containsTopologyAssetSubject(ref.Quote, link.To) ||
			containsOne(ref.Quote, []string{"不连接", "不互联", "未连接", "不连通", "未接入", "无互联"}) ||
			link.Via != "" && !strings.Contains(comparable(ref.Quote), comparable(link.Via)) {
			continue
		}
		checks = append(checks, targetImageReceipt(job, topologyDimensionKey("links"), "拓扑图外部连线",
			observed, "拓扑图与 R02 均载明「"+observed+"」。", "", nil, []Evidence{ref}))
	}
	return checks
}
