package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// topologyFact 用途 逐条保存带独立范围的图示事实，缺少同口径正文时只保留图示。
// 参数 job 为当前图，dimension、title 为核验维度和标题，label 为图示，reason 为待核原因，refs 为正文依据。
// 返回值 仅由本图和对应正文构成的已核或待核项。
func topologyFact(job targetVisionJob, dimension, title, label, reason string, refs []Evidence) AuditSubcheck {
	check := targetImageReceipt(job, topologyDimensionKey(dimension), title, label,
		"报告正文已说明「"+label+"」。", "", nil, refs)
	check.ScopeKey = fieldSubcheckScope(job.doc, job.image.Location+"\x00"+topologyLabelKey(label))
	if len(refs) == 0 {
		check.Status = "insufficient_evidence"
		check.Message = reason
	}
	return check
}

// topologyObservationSupported 用途 逐项核对图示陈述与原文上下文，部署和边界不依赖字面语序。
// 参数 item 为图中陈述，source 为未截句的正文，quote 为已回查的连续引文。
// 返回值 同一条完整陈述有正向支持时为真，复杂转述另由节点明细核实。
func topologyObservationSupported(item topologyVisionItem, source, quote string) bool {
	observation := strings.TrimPrefix(comparable(item.Observed), "图中")
	prose := comparable(quote)
	if observation == "" || len(topologyCurrentSentences(quote)) == 0 || len(topologyCurrentSentences(source)) == 0 {
		return false
	}
	for _, sentence := range interconnectionSentence.FindAllString(source, -1) {
		if strings.Contains(sentence, quote) && len(topologyCurrentSentences(sentence)) == 0 {
			return false
		}
	}
	switch item.Dimension {
	case "zones":
		observation = strings.TrimPrefix(observation, "系统")
		observation = strings.TrimPrefix(observation, "分为")
		return strings.Contains(prose, observation) && strings.ContainsAny(observation, "区域网")
	case "boundary":
		if strings.Contains(observation, "之间") || topologyBoundaryPair.MatchString(topologyLabelKey(item.Observed)) {
			return topologyBoundaryMatches(item.Observed, quote) && topologyBoundaryMatches(item.Observed, source)
		}
		// 允许“两区由边界防火墙隔离”与“边界防火墙隔离甲区和乙区”这种语序差异。
		if name, ok := strings.CutPrefix(observation, "两区由"); ok && strings.HasSuffix(name, "隔离") {
			return strings.Contains(prose, name) && strings.Count(prose, "区") >= 2
		}
		return containsOne(observation, []string{"边界", "隔离", "访问控制", "之间"}) &&
			strings.Contains(prose, observation)
	case "deployment":
		want := topologyPlacementList(item.Observed, true)
		cited, full := topologyPlacementList(quote, false), topologyPlacementList(source, false)
		for _, fact := range want {
			if !hasPlacement(cited, fact) || !hasPlacement(full, fact) {
				return false
			}
		}
		return len(want) > 0
	}
	return false
}

// topologyZoneEvidence 用途 在当前报告肯定语境下识别分区，保留部署或列举原句。
// 参数 job 为已选中的报告原图，name 为图上独立区域名。
// 返回值 可回查的区域原文及是否找到。
func topologyZoneEvidence(job targetVisionJob, name string) (Evidence, bool) {
	if !specificTargetAssetName(name) {
		return Evidence{}, false
	}
	if ref, ok, seen := qualifiedZoneEvidence(job, name); seen {
		return ref, ok
	}
	for _, source := range job.sources {
		ref := source.Ref
		if !topologyReportSource(job, source) {
			continue
		}
		for _, sentence := range topologyCurrentSentences(source.Prompt.Text) {
			for _, clause := range topologyQuantityClauses(sentence) {
				before, after, found := strings.Cut(topologyLabelKey(clause), topologyLabelKey(name))
				if found && (before == "" || topologyZonePrefix.MatchString(before)) &&
					(after == "" || topologyZoneSuffix.MatchString(after)) {
					ref.Quote = evidenceQuote(sentence)
					return ref, true
				}
			}
		}
	}
	return Evidence{}, false
}

var qualifiedZoneLabel = regexp.MustCompile(`^([^()]{1,30}网(?:络)?)\(([^()]{2,48})\)$`)
var zoneDeployment = regexp.MustCompile(
	`^([^(),]{1,30}?网(?:络)?)(服务器)?(?:已)?(部署在|部署于|位于|采用|使用)([^(),]{2,64})(?:\(云平台名称:.*)?$`)

// networkAreaKey 用途 只在有明确部署限定的分区句中统一网络简称。
// 参数 name 为报告或图上的网络名称。
// 返回值 保留地域和业务修饰词的网络名。
func networkAreaKey(name string) string {
	key := serverAreaKey(name)
	if key == "本地网" {
		return "局域网"
	}
	return key
}

// qualifiedZoneEvidence 用途 对照同一分句的网络名及其平台或架构，禁止忽略限定词或拼接不同句子。
// 参数 job 为图示与同件正文，name 为带括号限定的分区。
// 返回值 可回查的部署引文、是否一致、是否存在该网络的明确部署声明。
func qualifiedZoneEvidence(job targetVisionJob, name string) (Evidence, bool, bool) {
	label := qualifiedZoneLabel.FindStringSubmatch(topologyLabelKey(name))
	if label == nil {
		return Evidence{}, false, false
	}
	area := networkAreaKey(label[1])
	qualifier := strings.ReplaceAll(label[2], "电子政务云", "政务云")
	var matched Evidence
	for _, src := range job.sources {
		if !topologyReportSource(job, src) {
			continue
		}
		for _, sentence := range topologyCurrentSentences(src.Prompt.Text) {
			// 顿号连接的多个部署地点属于同一声明，不能截取第一处作为唯一匹配。
			for _, clause := range strings.Split(topologyLabelKey(sentence), ",") {
				hit := zoneDeployment.FindStringSubmatch(clause)
				if hit == nil || networkAreaKey(hit[1]) != area {
					continue
				}
				value := strings.ReplaceAll(hit[4], "电子政务云", "政务云")
				if hit[3] == "采用" || hit[3] == "使用" {
					value = strings.TrimSuffix(value, "部署")
					if !strings.HasSuffix(value, "架构") {
						continue
					}
				} else if hit[2] != "" {
					continue
				}
				if value != qualifier {
					return Evidence{}, false, true
				}
				if matched.Location == "" {
					matched = src.Ref
					matched.Quote = evidenceQuote(sentence)
				}
			}
		}
	}
	return matched, matched.Location != "", matched.Location != ""
}

// qualifiedPlacementEvidence 用途 在已核实平台或架构的原句内定位同区成员，不跨句推导归属。
// 参数 job 为单图取证范围，parent 为限定区域，member 为保留编号的图示名称。
// 返回值 同一原句存在明确归属关系时返回原件引文。
func qualifiedPlacementEvidence(job targetVisionJob, parent, member string) []Evidence {
	ref, ok, _ := qualifiedZoneEvidence(job, parent)
	if !ok {
		return nil
	}
	label := qualifiedZoneLabel.FindStringSubmatch(topologyLabelKey(parent))
	want := topologyPlacement{networkAreaKey(label[1]), member}
	facts := topologyPlacementList(ref.Quote, false)
	for i, fact := range facts {
		// 只简化正文中的无括号区域，另有地域限定的父区不可继承。
		if !strings.ContainsAny(fact.parent, "(（") {
			facts[i].parent = networkAreaKey(fact.parent)
		}
	}
	if hasPlacement(facts, want) {
		return []Evidence{ref}
	}
	return nil
}

var topologyZonePrefix = regexp.MustCompile(`(?:分为|划为|包括|设有|位于|在|和|与|及|、)$`)
var topologyZoneSuffix = regexp.MustCompile(`^(?:和|与|及|、|两个|[0-9]+个|内|之间|部署|设有|边界|，|。)`)
var topologyApplicationList = regexp.MustCompile(`(?:包括|包含|运行|承载|安装|部署)(?:了|有)?([^；;。，,：:\n]{2,200}?)等(?:应用|软件)`)
var topologyServiceName = regexp.MustCompile(`(?i)(?:cloud平台|云平台|文件存储|镜像仓库|数据库|应用平台)$`)

// topologyLogicalKind 用途 结合正文中的应用列举及图上角色，避免将服务组件按实物设备盘点。
// 参数 job 为单图和 R02 证据，node 为视觉转录，name 为图上名称。
// 返回值 用于展示的逻辑节点类型，空值表示进入已有设备核验。
func topologyLogicalKind(job targetVisionJob, node topologyVisionAsset, name string) string {
	if node.DeviceID != "" || targetAssetHasNumber(Evidence{Quote: node.DiagramQuote}, name) {
		return ""
	}
	if kind := map[string]string{"application": "应用", "service": "服务", "platform": "平台", "database": "数据库",
		"group": "组合框", "user": "用户", "network": "网络", "zone": "区域"}[node.Kind]; kind != "" {
		return kind
	}
	for _, src := range job.sources {
		if src.Ref.materialKey() != job.doc.materialKey() || src.Ref.Kind != "" {
			continue
		}
		for _, m := range topologyApplicationList.FindAllStringSubmatch(src.Prompt.Text, -1) {
			if slices.Contains(strings.FieldsFunc(m[1], func(r rune) bool { return strings.ContainsRune("、和及", r) }), name) {
				return "应用"
			}
		}
	}
	if topologyNonDeviceLabel(name) || topologyServiceName.MatchString(name) {
		return "逻辑节点"
	}
	return ""
}

// topologyGraphNodes 用途 分开处理设备、图内实例和逻辑节点，原图编号不推算实际设备台数。
// 参数 job 为报告与原图，devices、nodes 为设备和其他图示节点，兼容旧包只给设备数组。
// 返回值 逐节点图文对照及独立的设备核验项。
func topologyGraphNodes(job targetVisionJob, devices, nodes []topologyVisionAsset) []AuditSubcheck {
	var hardware []topologyVisionAsset
	var checks []AuditSubcheck
	if len(devices) > 40 || len(nodes) > 100 {
		checks = append(checks, topologyFact(job, "nodes", "拓扑图节点核验范围", "节点清单超出核验范围",
			"当前图的节点清单超出核验范围，请对照原图核实其余节点。", nil))
		devices = devices[:min(len(devices), 40)]
		nodes = nodes[:min(len(nodes), 100)]
	}
	counts := map[string]int{}
	zones := map[string]int{}
	for _, device := range devices {
		key := topologyLabelKey(topologyNodeName(device))
		counts[key]++
		zones[key+"\x00"+serverRegion(device)]++
	}
	all := slices.Concat(devices, nodes)
	for i, node := range all {
		name := topologyNodeName(node)
		if !specificTargetAssetName(name) {
			continue
		}
		kind := topologyLogicalKind(job, node, name)
		if i < len(devices) && kind == "" {
			hardware = append(hardware, node)
			key, region := topologyLabelKey(name), serverRegion(node)
			if counts[key] > 1 && node.DeviceID == "" &&
				(region == "" || zones[key+"\x00"] > 0 || zones[key+"\x00"+region] > 1) {
				checks = append(checks, topologyInstance(job, node, name, i+1))
			}
		} else {
			if kind == "" {
				kind = "图示节点"
			}
			label := kind + " · " + name
			var refs []Evidence
			if ref, ok := targetAliasReport(job, name); ok {
				refs = []Evidence{ref}
			}
			checks = append(checks, topologyFact(job, "nodes", "拓扑图节点名称", label, "请核对图示节点「"+name+"」在正文中的名称。", refs))
		}
		parent := strings.TrimSpace(node.Parent)
		if parent == "" {
			parent = strings.TrimSpace(node.DiagramZone)
		}
		if specificTargetAssetName(parent) && comparable(parent) != comparable(name) {
			checks = append(checks, topologyContainment(job, parent, name))
		}
	}
	checks = append(checks, topologyServerRoles(job, hardware)...)
	return append(targetTopologyAssets(job, hardware), checks...)
}

// topologyNodeName 用途 沿用图示原名优先的名称规则。
// 参数 node 为图示节点。
// 返回值 不采用报告改写的节点名称。
func topologyNodeName(node topologyVisionAsset) string {
	if name := strings.TrimSpace(node.DiagramName); name != "" {
		return name
	}
	return strings.TrimSpace(node.Name)
}

// topologyInstance 用途 单独列示没有实际设备编号的同名图符，保留所在位置供人工判断。
// 参数 job 为原件，node 为同名图符，name 为原名，ordinal 为本图顺序号。
// 返回值 不认定物理设备数量的实例核对项。
func topologyInstance(job targetVisionJob, node topologyVisionAsset, name string, ordinal int) AuditSubcheck {
	label := fmt.Sprintf("%s（图符%d）", name, ordinal)
	if node.Position == "boundary" {
		label += " · 区域边界"
	}
	zone := node.DiagramZone
	if zone == "" {
		zone = node.Parent
	}
	if specificTargetAssetName(zone) {
		label += " · " + zone
	}
	return topologyFact(job, "nodes", "拓扑图同名设备", label, "请核对「"+label+"」与同名图符是否表示独立设备及各自职责。", nil)
}

var topologyContainsVerb = regexp.MustCompile(`^(?:内|中)?(?:[，,])?(?:包含|包括|部署|装有|设置|设有|运行)(?:了|有)?`)

// topologyContainment 用途 用明确归属核对框内成员，仅有互通时附原句并保留待核。
// 参数 job 为当前原图证据，parent 为区域或组合框，name 为成员名称。
// 返回值 有完整父子关系引文的已核项或保留图中两端的待核项。
func topologyContainment(job targetVisionJob, parent, name string) AuditSubcheck {
	label := parent + " 包含 " + name
	key := topologyLabelKey(name)
	refs := topologyPlacementEvidence(job, []topologyPlacement{{topologyLabelKey(parent), key}})
	if len(refs) == 0 {
		refs = qualifiedPlacementEvidence(job, parent, key)
	}
	check := topologyFact(job, "containment", "拓扑图归属关系", label,
		"请核实「"+name+"」是否属于「"+parent+"」。", refs)
	if len(refs) != 0 {
		return check
	}
	for _, source := range job.sources {
		if !topologyReportSource(job, source) {
			continue
		}
		for _, group := range parseTopologyLinks(source.Prompt.Text).peers {
			if (group.actor == key || slices.Contains(group.others, key)) && containsOne(group.quote, []string{"互通", "互联"}) {
				ref := source.Ref
				ref.Quote = evidenceQuote(group.quote)
				check.Evidence = append(check.Evidence, ref)
				check.Message = "正文提及「" + name + "」的互通关系，仍需核实其是否属于「" + parent + "」。"
				return check
			}
		}
	}
	return check
}
