package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var serverRoleList = regexp.MustCompile(
	`(?:^|[，,。；;])\s*([^，,。；;]{2,32}?)(?:内|中)?(?:包含|包括|部署了?|设有|有)\s*` +
		topologyCountValue + `\s*服务器\s*[，,：:]?\s*分别(?:为|是)\s*([^，,。；;]+)`)

// serverRegion 用途 读取明确的归属范围，边界设备不强行分区。
// 参数 node 为当前图中的独立实例。
// 返回值 原图区域比较键，无法确认时为空。
func serverRegion(node topologyVisionAsset) string {
	if node.Position == "boundary" {
		return ""
	}
	region := firstNonEmpty(node.DiagramZone, node.Parent)
	if !specificTargetAssetName(region) || strings.Contains(region, "边界") {
		return ""
	}
	return topologyLabelKey(region)
}

// serverAreaKey 用途 仅为核对具名角色名单统一网络简称和附加说明。
// 参数 region 为图上或报告中的区域原名。
// 返回值 区域简称，遇同名不同区域时由调用方排除。
func serverAreaKey(region string) string {
	if i := strings.IndexAny(region, "（("); i >= 0 {
		region = region[:i]
	}
	key := topologyLabelKey(region)
	if stem, ok := strings.CutSuffix(key, "网络"); ok {
		return stem + "网"
	}
	return key
}

// topologyServerRoles 用途 以同区独立编号的标签对照 R02 明示清单，不由图标数推断设备数。
// 参数 job 为同一原图及正文，devices 为已分类的设备。
// 返回值 有双边文字依据的角色差异待核，区域歧义或名单不全时不下结论。
func topologyServerRoles(job targetVisionJob, devices []topologyVisionAsset) []AuditSubcheck {
	var checks []AuditSubcheck
	for _, source := range job.sources {
		if !topologyReportSource(job, source) {
			continue
		}
		for _, sentence := range topologyCurrentSentences(source.Prompt.Text) {
			for _, match := range serverRoleList.FindAllStringSubmatch(sentence, -1) {
				total, ok := topologyPrintedCount(match[2])
				roles := topologyMemberSeparator.Split(match[4], -1)
				if !ok || match[3] != "台" || total < 2 || len(roles) != total || topologyCountNonExact.MatchString(match[1]) {
					continue
				}
				labels := differentServerRoles(devices, match[1], roles)
				if len(labels) == 0 {
					continue
				}
				ref := source.Ref
				ref.Quote = strings.TrimLeft(match[0], "，,。；; ")
				observed := strings.Join(labels, "、")
				row := topologyFact(job, "nodes", "服务器角色核对", observed,
					"拓扑图标注“"+observed+"”，R02 在"+match[1]+"列出“"+match[4]+"”，请核实服务器用途。", nil)
				row.Evidence = append(row.Evidence, ref)
				checks = append(checks, row)
			}
		}
	}
	return checks
}

// differentServerRoles 用途 比较同一范围内完整且明确的服务器角色多重集合。
// 参数 devices 为图示设备，region 为正文区域，roles 为明确列出的各项角色。
// 返回值 角色不同的原图标签，重复、缺号、多区或角色一致时为空。
func differentServerRoles(devices []topologyVisionAsset, region string, roles []string) []string {
	var labels, actual, expected []string
	var area string
	for _, device := range devices {
		zone := serverRegion(device)
		if zone == "" || serverAreaKey(zone) != serverAreaKey(region) {
			continue
		}
		name := topologyNodeName(device)
		key := targetAssetNameKey(name)
		if !strings.HasSuffix(key, "服务器") {
			continue
		}
		if area != "" && area != zone || topologyServerNumber(name) == "" ||
			slices.Contains(labels, name) || device.ExplicitCount && device.Count != 1 {
			return nil
		}
		area = zone
		labels = append(labels, name)
		actual = append(actual, key)
	}
	if len(labels) != len(roles) {
		return nil
	}
	for _, role := range roles {
		key := targetAssetNameKey(role)
		if key == "服务器" || !strings.HasSuffix(key, "服务器") {
			return nil
		}
		expected = append(expected, key)
	}
	slices.Sort(actual)
	slices.Sort(expected)
	if slices.Equal(actual, expected) {
		return nil
	}
	return labels
}
