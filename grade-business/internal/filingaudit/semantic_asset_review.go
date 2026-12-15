package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

// semanticTechnologyLocations 用途 复用表四分支核验选出的采用栏、实填项和冲突证据。
// 参数 job 为已按定级对象和待审检查点切分的文字包。
// 返回值 按原件索引的有效位置，无法唯一定位表四时不按位置过滤。
func semanticTechnologyLocations(job semanticJob) map[materialKey]map[string]bool {
	if job.bundle != bundleB || !slices.ContainsFunc(job.checks, func(spec checkpointRegistration) bool {
		return spec.CheckpointID == "form_report_technology_usage"
	}) {
		return nil
	}
	locations := make(map[materialKey]map[string]bool)
	for _, doc := range job.docs {
		if doc.Kind != form {
			continue
		}
		tables := filingSubcheckTables(doc, 4)
		if len(tables) != 1 {
			continue
		}
		selected := make(map[string]bool)
		for _, check := range planFilingTechnologyBranches(doc, tables[0]) {
			for _, ref := range check.Evidence {
				if ref.Location != "" && ref.materialKey() == doc.materialKey() {
					selected[ref.Location] = true
				}
			}
		}
		locations[doc.materialKey()] = selected
	}
	return locations
}

var networkDutyClause = regexp.MustCompile(
	`[^，,。；;\n]*(?:网络安全工作|网络管理|网络运维|运行维护|安全主管部门|安全管理部门|运维职责|运维单位|` +
		`(?:为|是|担任)(?:[本该](?:系统|定级对象)的?)?定级责任单位|定级责任单位(?:为|是|由|[：:])|` +
		`网络安全(?:(?:和|与|及|、)数据安全)?(?:保护|管理)?责任)[^，,。；;\n]*`)

// networkDutyExcerpt 用途 摘取同段连续的运行维护和网络管理职责，不拼接不相邻原句。
// 参数 text 为同对象报告 R01 或 R05 的脱敏原文。
// 返回值 供 R02 辅助核实的原文片段，无相关职责时为空。
func networkDutyExcerpt(text string) string {
	spans := networkDutyClause.FindAllStringIndex(text, -1)
	if len(spans) == 0 {
		return ""
	}
	// 同一段有不相邻的运维与网络管理分工时，优先后者。多处明确分工须一起核对。
	first, last := -1, 0
	for i, span := range spans {
		if strings.Contains(text[span[0]:span[1]], "网络管理") {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	first = max(first, 0)
	const separator = " ，,；;。\n"
	for first > 0 && strings.Trim(text[spans[first-1][1]:spans[first][0]], separator) == "" {
		first--
	}
	for last+1 < len(spans) && strings.Trim(text[spans[last][1]:spans[last+1][0]], separator) == "" {
		last++
	}
	return strings.TrimSpace(text[spans[first][0]:spans[last][1]])
}

// reportAssetTextCheck 用途 限定物理环境至设备部署五个独立正文检查点。
// 参数 spec 为当前待审检查点。
// 返回值 该项必须以报告正文为依据时为真。
func reportAssetTextCheck(spec checkpointRegistration) bool {
	switch spec.ReportCheck {
	case "R02-02", "R02-03", "R02-04", "R02-05", "R02-06":
		return true
	default:
		return false
	}
}

// reportAssetBody 用途 区分正文实填与图题、章节标题及辅助证据。
// 参数 spec 为核对项，src 为引文所在段落，sources 为同一对象的本包材料。
// 参数 quote 为模型明确引用的连续原句，旧版通过码只在对应的实际正文行内回查。
// 返回值 引文与当前职责相关时为真，云角色与图题不能证明部署或边界。
func reportAssetBody(spec checkpointRegistration, src preparedSource, sources []preparedSource, quote string) bool {
	text := src.Prompt.Text
	if src.Ref.Kind != "" || !semanticTargetSource(spec, src, sources) ||
		semanticReportHeading(text) != "" || wordTopologyCaption(text) {
		return false
	}
	if !filled(quote) || wordTopologyCaption(quote) ||
		(strings.HasSuffix(comparable(text), "拓扑图") && !topologyAssetNarrative(text)) {
		return false
	}
	switch spec.ReportCheck {
	case "R02-02":
		return reportDeploymentQuoted(text, quote)
	case "R02-03":
		return topologyAssetNarrative(quote) || validTopologyDimensionEvidence("links", quote) ||
			validTopologyDimensionEvidence("zones", quote)
	case "R02-04":
		return containsOne(quote, []string{"边界", "内外网", "外部网络", "隔离", "网络出口", "访问控制", "之间"})
	case "R02-05":
		return validTopologyDimensionEvidence("boundary", quote) ||
			containsOne(quote, []string{"防护", "堡垒机", "审计", "监测", "检测", "认证", "加密", "防病毒", "安全策略"})
	case "R02-06":
		return topologyAssetNarrative(quote) &&
			(validTopologyDimensionEvidence("deployment", quote) || containsOne(quote, []string{"安装", "设有", "设置"}))
	}
	return false
}

// reportDeploymentQuoted 用途 回到引文所在的原始分句，排除被截去否定或计划限定词的部署地点。
// 参数 text 为同一对象的 R02 原文段落，quote 为已逐字回查的连续引文。
// 返回值 引文包含实际部署描述时为真，其他分句的网络管理职责不能代替地点。
func reportDeploymentQuoted(text, quote string) bool {
	clauses := auditFactClauses(normalizedEvidenceText(text))
	for _, part := range auditFactClauses(normalizedEvidenceText(quote)) {
		if !containsOne(part, []string{"机房", "物理", "数据中心", "部署地点", "托管地点", "部署在", "部署于", "位于"}) {
			continue
		}
		for _, clause := range clauses {
			if strings.Contains(clause, part) && len(topologyCurrentSentences(clause)) > 0 {
				return true
			}
		}
	}
	return false
}

var reportServiceZone = regexp.MustCompile(`[\p{Han}A-Za-z0-9_-]{2,12}公[众共]服务区`)
var reportZonePrefix = regexp.MustCompile(`^.*(?:设有|划分为|部署于|位于|在|和|与)`)

// checkReportZoneNames 用途 在同份报告正文发现同前缀的公众、公共服务区异写时保留人工核对。
// 参数 job 为同对象的文字来源，result 为待核验的边界通过结论。
// 返回值 无。异写仅提示核对，不推断两处实际属于同一区域或认定缺陷。
func checkReportZoneNames(job semanticJob, result *Result) {
	type zoneKey struct {
		doc  materialKey
		name string
	}
	seen := make(map[zoneKey]Evidence)
	for _, src := range job.sources {
		meta := src.Prompt.Metadata
		if meta == nil || meta.ObjectID != job.owner || meta.DocType != report ||
			meta.SectionCode != "R02" || src.Ref.Kind != "" || !hasPhysicalReviewLocation(src.Ref) {
			continue
		}
		for _, label := range reportServiceZone.FindAllString(src.Prompt.Text, -1) {
			name := reportZonePrefix.ReplaceAllString(label, "")
			key := zoneKey{src.Ref.materialKey(), strings.Replace(name, "公共服务区", "公众服务区", 1)}
			ref := src.Ref
			ref.Quote = name
			if other, ok := seen[key]; ok && other.Quote != name {
				result.Status = "manual"
				result.Message = "报告正文同时使用「" + other.Quote + "」和「" + name +
					"」，请核对两处区域名称及指代是否一致。"
				result.Evidence = []Evidence{other, ref}
				return
			}
			seen[key] = ref
		}
	}
}
