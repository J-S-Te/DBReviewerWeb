package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/width"
)

var topologyAssetNameSynonyms = [][]string{
	{"防火墙", "下一代防火墙", "边界防火墙"},
	{"堡垒机", "运维堡垒机"},
	{"日志审计", "日志审计系统"},
	{"Web应用防护", "WAF", "漏洞防护", "Web应用防火墙", "Web防火墙"},
	{"态势感知", "态势感知平台"},
	{"坐席", "坐席设备", "座席", "座席设备"},
}

var topologyServerOrdinal = regexp.MustCompile(`(服务器|server)(?:[-_#－—]?([0-9]{1,8})号?|\(([0-9]{1,8})\))$`)

var topologyDeviceNameBefore = regexp.MustCompile(`(?:部署(?:了|有)?|配置(?:了|有)?|设置(?:了|有)?|` +
	`安装(?:了|有)?|设有|标注(?:了|为)?|采用|使用|通过|(?:^|人员|用户|管理员|终端|客户端)经(?:由)?|包含|包括|属于|连接到?|接入|访问|为|有|` +
	`图中|图上|图示|` +
	`和|与|及|网段|机房|区|` + topologyCountValue + `)\s*$`)
var topologyDeviceNameAfter = regexp.MustCompile(`^\s*(?:和|与|及|通过|连接|接入|位于|对[^，。；、,;]{1,24}进行|` +
	`(?:并且?|同时)(?:收集|采集|记录|负责|进行|提供|实现|接入|连接|部署|配置|用于|监控|管理|承担)|` +
	`部署[于在]|进行|提供|用于|作为|互通|互联|负责|等(?:设备|组件|节点|应用|系统)?(?:$|[\p{P}\s])|` +
	topologyCountValue + `)`)
var topologyDeviceNameOrdinal = regexp.MustCompile(`^\s*(?:第?[0-9]+|\(\s*[0-9]+\s*\))`)
var topologyZoneNameBefore = regexp.MustCompile(`(?:在|于)\s*$`)
var topologyZoneNameAfter = regexp.MustCompile(`^\s*(?:[内外]?(?:部署|设置|配置|安装|划分|设有)|之间)`)

// targetAssetNameKey 用途 统一同义名和设备通用后缀，仅在类别比较时忽略服务器序号。
// 参数 name 为图像或报告中实际记载的完整设备名。
// 返回值 局部比对键，保留未登记的设备类型、型号及普通编号。
func targetAssetNameKey(name string) string {
	key := topologyLabelKey(width.Narrow.String(name))
	if base, ok := strings.CutSuffix(key, "设备"); ok && specificTargetAssetName(base) {
		key = base
	}
	if aliases := topologyNameSynonyms(key); len(aliases) != 0 {
		return topologyLabelKey(aliases[0])
	}
	return topologyServerOrdinal.ReplaceAllString(key, "$1")
}

// targetAssetNamesMatch 用途 核对设备名称同义关系并核实服务器编号是否对应。
// 参数 first、second 为图中和正文已经定位到的设备名称。
// 返回值 同字面、同义名或双方编号一致时为真。
func targetAssetNamesMatch(first, second string) bool {
	if targetAssetNameKey(first) != targetAssetNameKey(second) {
		return false
	}
	return topologyServerNumber(strings.TrimSuffix(first, "设备")) == topologyServerNumber(strings.TrimSuffix(second, "设备"))
}

// topologyServerNumber 用途 从带编号的完整服务器名称读取实例标记。
// 参数 name 为图中或报告中已经定位的设备名。
// 返回值 忽略版式和前导零后的编号；没有编号时为空。
func topologyServerNumber(name string) string {
	match := topologyServerOrdinal.FindStringSubmatch(topologyLabelKey(width.Narrow.String(name)))
	if match == nil {
		return ""
	}
	number := strings.TrimLeft(match[2]+match[3], "0")
	if number == "" {
		return "0"
	}
	return number
}

// topologyNameSynonyms 用途 获取一个名称在本业务口径中的完整同义词组。
// 参数 key 为已归一排版和大小写的完整设备名。
// 返回值 同义词原写法，未登记时返回空。
func topologyNameSynonyms(key string) []string {
	for _, aliases := range topologyAssetNameSynonyms {
		if slices.ContainsFunc(aliases, func(alias string) bool { return topologyLabelKey(alias) == key }) {
			return aliases
		}
	}
	return nil
}

// topologyLabelQuote 用途 从正文或视觉引文定位完整设备标签，字面优先于已登记的别名。
// 参数 text 为候选原文，label 为等待核对的图上标签。
// 返回值 未经改写的连续原文引文及定位状态。
func topologyLabelQuote(text, label string) (string, bool) {
	label = strings.TrimSpace(label)
	if quote, ok := topologyExactLabelQuote(text, label); ok {
		return quote, true
	}
	key := topologyLabelKey(label)
	candidates := slices.Clone(topologyNameSynonyms(key))
	// 正文可在图中简称后补充通用名词，仍须核实整个设备名称及后续编号边界。
	if specificTargetAssetName(label) && !strings.HasSuffix(label, "设备") {
		candidates = append(candidates, label+"设备")
	}
	slices.SortStableFunc(candidates, func(first, second string) int { return len(second) - len(first) })
	for _, candidate := range candidates {
		if topologyLabelKey(candidate) != key {
			if quote, ok := topologyExactLabelQuote(text, candidate); ok {
				return quote, true
			}
		}
	}
	return "", false
}

// topologyExactLabelQuote 用途 查找原文中字面一致且边界完整的设备名。
// 参数 text 为候选原文，label 为设备标签或已登记同义名的字面。
// 返回值 设备名的原文片段及定位状态。
func topologyExactLabelQuote(text, label string) (string, bool) {
	zone := topologyObservedZoneName.MatchString(label)
	for offset := 0; offset < len(text); {
		quote, ok := semanticQuoteSpanWith(text[offset:], label, topologyLabelKey)
		if !ok {
			return "", false
		}
		start := offset + strings.Index(text[offset:], quote)
		end := start + len(quote)
		before, after := width.Narrow.String(text[:start]), width.Narrow.String(text[end:])
		left, _ := utf8.DecodeLastRuneInString(before)
		right, _ := utf8.DecodeRuneInString(after)
		leftBoundary := before == "" || topologyDeviceNameSeparator(left) ||
			topologyDeviceNameBefore.MatchString(before) || zone && topologyZoneNameBefore.MatchString(before)
		rightBoundary := after == "" || topologyDeviceNameAfter.MatchString(after) ||
			strings.HasSuffix(quote, "设备") && strings.HasPrefix(after, "供") && !strings.HasPrefix(after, "供应") && !strings.HasPrefix(after, "供电") ||
			topologyCountMarked.MatchString(after) || zone && topologyZoneNameAfter.MatchString(after) ||
			topologyDeviceNameSeparator(right) && !topologyDeviceNameOrdinal.MatchString(after)
		if leftBoundary && rightBoundary {
			return quote, true
		}
		offset = end
	}
	return "", false
}

// topologyDeviceNameSeparator 用途 区分正文设备名称边界和可能组成设备编号的标点。
// 参数 char 为贴在名称左侧或右侧的原件字符。
// 返回值 该字符可以作为设备名称边界时为真。
func topologyDeviceNameSeparator(char rune) bool {
	return unicode.IsSpace(char) || unicode.IsPunct(char) && !strings.ContainsRune("-_.#—", char)
}

// topologyAssetFindingEvidence 用途 保留资产数量原口径，并为设备同义名补足图文两侧原文。
// 参数 finding 为引用已校验的名称或数量对照事项。
// 返回值 同份报告同一原图和正文的证据，缺少可信配对时为空。
func topologyAssetFindingEvidence(finding reviewFinding) []Evidence {
	refs := pairedTopologyAssetEvidence(finding.Evidence, finding.Subject)
	imageName, textName := finding.DiagramAssetName, finding.DescriptionAssetName
	if finding.Field != topologyAssetIdentityField || imageName == "" || textName == "" ||
		!targetAssetNamesMatch(imageName, textName) {
		return refs
	}
	var names []Evidence
	for _, ref := range finding.Evidence {
		if (ref.Kind == "" && ref.Location != "" && containsTopologyAssetSubject(ref.Quote, textName)) ||
			(topologyImageObservation(ref) && containsTopologyAssetSubject(ref.Quote, imageName)) {
			names = append(names, ref)
		}
	}
	paired := topologyComparisonEvidence(names)
	if oneTopologyDiagram(paired) {
		return paired
	}
	return refs
}
