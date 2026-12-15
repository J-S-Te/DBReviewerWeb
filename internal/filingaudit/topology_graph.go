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

// topologyObservationSupported 用途 要求整条图示陈述在原文中有对应依据，不能只命中维度关键词。
// 参数 item 为图中陈述，source 为未截句的正文，quote 为已回查的连续引文。
// 返回值 同一条完整陈述有正向支持时为真，复杂转述另由节点明细核实。
func topologyObservationSupported(item topologyVisionItem, source, quote string) bool {
	observation := strings.TrimPrefix(comparable(item.Observed), "图中")
	prose := comparable(quote)
	if observation == "" || containsOne(quote, negativeDeployment) || topologyLinkUnconfirmed.MatchString(quote) {
		return false
	}
	for _, sentence := range strings.FieldsFunc(source, func(r rune) bool { return strings.ContainsRune("。；;\n", r) }) {
		if strings.Contains(sentence, quote) && (containsOne(sentence, negativeDeployment) || topologyLinkUnconfirmed.MatchString(sentence)) {
			return false
		}
	}
	switch item.Dimension {
	case "zones":
		observation = strings.TrimPrefix(observation, "系统")
		observation = strings.TrimPrefix(observation, "分为")
		return strings.Contains(prose, observation) && strings.ContainsAny(observation, "区域网")
	case "boundary":
		// 允许“两区由边界防火墙隔离”与“边界防火墙隔离甲区和乙区”这种语序差异。
		if name, ok := strings.CutPrefix(observation, "两区由"); ok && strings.HasSuffix(name, "隔离") {
			return strings.Contains(prose, name) && strings.Count(prose, "区") >= 2
		}
		return containsOne(observation, []string{"边界", "隔离", "访问控制", "之间"}) &&
			strings.Contains(prose, observation)
	case "deployment":
		return validTopologyDimensionEvidence("deployment", observation) && strings.Contains(prose, observation)
	}
	return false
}

// topologyZoneEvidence 用途 补充自然语言列举的分区，避免仅因区域前后是分区动词而漏配。
// 参数 job 为已选中的报告原图，name 为图上独立区域名。
// 返回值 可回查的区域原文及是否找到。
func topologyZoneEvidence(job targetVisionJob, name string) (Evidence, bool) {
	if !specificTargetAssetName(name) {
		return Evidence{}, false
	}
	for _, source := range job.sources {
		ref := source.Ref
		if ref.materialKey() != job.doc.materialKey() || ref.Location == "" || ref.Kind != "" {
			continue
		}
		for _, clause := range topologyQuantityClauses(source.Prompt.Text) {
			before, after, found := strings.Cut(clause, name)
			if !found || containsOne(clause, negativeDeployment) || topologyLinkUnconfirmed.MatchString(clause) {
				continue
			}
			if (before == "" || topologyZonePrefix.MatchString(before)) && (after == "" || topologyZoneSuffix.MatchString(after)) {
				ref.Quote = evidenceQuote(clause)
				return ref, true
			}
		}
	}
	return Evidence{}, false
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
	for _, device := range devices {
		counts[topologyLabelKey(topologyNodeName(device))]++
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
			if counts[topologyLabelKey(name)] > 1 && node.DeviceID == "" {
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
	id := node.Instance
	if id == "" || len([]rune(id)) > 32 {
		id = fmt.Sprintf("图符%d", ordinal)
	}
	label := name + " · " + id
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

// topologyContainment 用途 通过明确的归属句核对框内成员，互通和同段共现不能证明包含。
// 参数 job 为当前原图证据，parent 为区域或组合框，name 为成员名称。
// 返回值 有完整父子关系引文的已核项或保留图中两端的待核项。
func topologyContainment(job targetVisionJob, parent, name string) AuditSubcheck {
	label := parent + " 包含 " + name
	var refs []Evidence
	for _, source := range job.sources {
		ref := source.Ref
		if ref.materialKey() != job.doc.materialKey() || ref.Location == "" || ref.Kind != "" {
			continue
		}
		for _, clause := range strings.FieldsFunc(source.Prompt.Text, func(r rune) bool { return strings.ContainsRune("；;。\n", r) }) {
			if containsOne(clause, negativeDeployment) || topologyLinkUnconfirmed.MatchString(clause) {
				continue
			}
			_, rest, ok := strings.Cut(clause, parent)
			if !ok {
				continue
			}
			verb := topologyContainsVerb.FindString(rest)
			if verb == "" {
				continue
			}
			list, _, _ := strings.Cut(strings.TrimPrefix(rest, verb), "，")
			if _, ok := topologyExactLabelQuote(list, name); ok {
				ref.Quote = evidenceQuote(clause)
				refs = appendUniqueTopologyEvidence(refs, ref)
			}
		}
	}
	return topologyFact(job, "containment", "拓扑图归属关系", label, "请核实「"+name+"」是否属于「"+parent+"」。", refs)
}
