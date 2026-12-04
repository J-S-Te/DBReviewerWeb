package filingaudit

import (
	"slices"
	"strings"
)

const businessServiceScopeField = "business_service_scope_comparison"

// isFilingServicePresenceField 用途 判断字段是否属于表二 05 的两个实填框。
// 参数 field 为模型结构化字段标识。
// 返回值 对地理服务范围框或服务对象框为真。
func isFilingServicePresenceField(field string) bool {
	return field == filingServiceScopeField || field == filingServiceAudienceField
}

// referencesFilingServiceBoxes 用途 区分表二 05 的表内填写框和表二 04 业务描述正文。
// 参数 text 为已经归一化的模型说明。
// 返回值 明确提及表二 05 或可归属备案表独立服务字段时为真。
func referencesFilingServiceBoxes(text string) bool {
	if containsOne(text, []string{"表二05", "网络服务情况"}) {
		return true
	}
	return strings.Contains(text, "备案表") &&
		!containsOne(text, []string{"表二04", "备案表业务描述", "备案表的业务描述"})
}

// outdatedFilingServiceClaim 用途 识别模型沿用旧口径审查表二 05 内容或跨材料一致性的意见。
// 参数 field、text、cross 分别为模型字段、说明和结构化跨材料标记。
// 返回值 属于已取消的内容、数量、组合或跨材料判断时为真。
func outdatedFilingServiceClaim(field, text string, cross bool) bool {
	if field == businessServiceScopeField || isFilingServiceQuantityField(field) {
		return false
	}
	if field == "service_audience_consistency" || cross && isFilingServicePresenceField(field) {
		return true
	}
	text = comparable(text)
	if !containsOne(text, []string{"服务对象", "服务范围", "网络服务情况", "表二05", "两者均包括"}) {
		return false
	}
	if containsOne(text, []string{"跨省", "跨地市"}) &&
		containsOne(text, []string{"数量", "省份数", "省数", "地市数", "个省", "个地市"}) {
		return true
	}
	if !isFilingServicePresenceField(field) && !referencesFilingServiceBoxes(text) {
		return false
	}
	return cross || containsOne(text, []string{"不一致", "不相符", "不匹配", "不适用", "不合理", "冲突", "排除", "不符",
		"跨材料核对", "与报告对照", "与报告比对", "多选", "重复勾选", "选项组合", "错选", "应勾选", "应选择"})
}

// outdatedAuditReviewClaim 用途 识别已经停止核对的单条业务或承载数据意见。
// 参数 rule、field、text、cross 为规则、结构化字段、说明及跨材料标记。
// 返回值 明确属于已调整口径的审核事项时为真。
func outdatedAuditReviewClaim(rule, field, text string, cross bool) bool {
	if owner := auditFactOwner(field, text); owner != "" && owner != rule &&
		slices.Contains([]string{"assets", "filing_certificate", "business_description", carriedDataRuleID}, rule) {
		return true
	}
	if rule != "business_description" && rule != "carried_data" {
		return false
	}
	if rule == "business_description" {
		return outdatedFilingServiceClaim(field, text, cross)
	}
	plain := comparable(text)
	appliesToTable10 := field == filingInternalFlowField ||
		containsOne(plain, []string{"表六10", "表六第10项", "第10项单位间数据流转"})
	expectsOutsideParty := containsOne(plain, []string{"外部单位", "本单位以外", "本单位之外", "外部主体"}) &&
		containsOne(plain, []string{"缺失", "缺少", "未填", "应填写", "要求填写", "必须填", "请填写", "请补填"}) &&
		!containsOne(plain, []string{"本单位内部", "单位内部流转", "内部数据流转", "第11项", "表六11"})
	return appliesToTable10 && expectsOutsideParty
}

// guardAuditReviewScope 用途 移除已停止核对的模型说明和逐项发现。
// 参数 result 为合并的模型审核结果。
// 返回值 保留仍适用的报告正文和表内核对，唯一缺陷被移除时标记待核。
func guardAuditReviewScope(result Result) Result {
	if !slices.Contains([]string{"assets", "filing_certificate", "business_description", carriedDataRuleID}, result.RuleID) {
		return result
	}
	findings := slices.DeleteFunc(slices.Clone(result.findings), func(finding reviewFinding) bool {
		return finding.ForRule == "" && outdatedAuditReviewClaim(result.RuleID, finding.Field, finding.Code+" "+finding.Text,
			finding.Kind == "cross_defect" || finding.Kind == "compare")
	})
	removed, hasFailure := len(findings) != len(result.findings), false
	var kept []string
	for _, line := range strings.FieldsFunc(result.Message, func(r rune) bool { return strings.ContainsRune("。；;\n", r) }) {
		line = strings.TrimSpace(line)
		if outdatedAuditReviewClaim(result.RuleID, "", line, false) &&
			!slices.ContainsFunc(findings, func(finding reviewFinding) bool {
				return (finding.Field == businessServiceScopeField || isFilingServiceQuantityField(finding.Field)) &&
					auditIssueTextKey(finding.Text) == auditIssueTextKey(line)
			}) {
			removed = true
			continue
		}
		if line == "" {
			continue
		}
		kept = append(kept, line+"。")
		hasFailure = hasFailure || !protectionPendingLine(line) && !skipIssueLine(line) && containsOne(line,
			[]string{"不一致", "不符合", "不提供", "不支持", "不相符", "缺陷", "缺失", "缺少", "漏填", "未填", "未发现", "空白", "冲突"})
	}
	if !removed {
		return result
	}
	result.findings = findings
	result.Message = strings.Join(kept, "\n")
	hasFailure = hasFailure || slices.ContainsFunc(findings, func(finding reviewFinding) bool {
		return finding.ForRule == "" && (finding.Kind == "defect" || finding.Kind == "cross_defect")
	})
	if result.Status == "fail" && !hasFailure || result.Message == "" {
		result.Status, result.CrossMaterial = "manual", false
	}
	if result.Message == "" {
		result.Message = invalidEvidenceMessage
	}
	return result
}

// verifyBusinessServiceScope 用途 为服务语义差异核验双方原件和实际定级对象。
// 参数 finding、index 为模型的语义发现和本轮实际发送的来源。
// 返回值 双方独立原文可对照时保留判断，缺少同对象证据时转为待核。
func verifyBusinessServiceScope(finding reviewFinding, index map[string]preparedSource) reviewFinding {
	formDoc, reportDoc := uniqueFilingReportPair(citedFilingDocuments(index, finding.Evidence))
	if formDoc == nil || reportDoc == nil || !sameDateComparisonObject(*formDoc, *reportDoc) ||
		!hasServiceFormEvidence(*formDoc, finding.Evidence) ||
		!hasServiceReportEvidence(*reportDoc, finding.Evidence, index) {
		finding.Kind, finding.Evidence = "pending", nil
		finding.Text = "表二 05 与报告的实际服务对象或覆盖范围需要同一定级对象的双方原文，待核。"
	}
	return finding
}

// isFilingServiceQuantityField 用途 识别表二 05 跨省数量和跨地市数量的独立回执。
// 参数 field 为模型或本地结果统一使用的字段键。
// 返回值 跨区数量子项为真。
func isFilingServiceQuantityField(field string) bool {
	return field == filingFormBranchPrefix+"cross_province_quantity" ||
		field == filingFormBranchPrefix+"cross_city_quantity"
}

// hasServiceFormEvidence 用途 确认跨材料意见确实引用表二 05 的实际填写。
// 参数 doc、refs 为已配对的备案表及本次逐字核验过的引文。
// 返回值 至少一项服务选项或文本引文可定位到对应值格时为真。
func hasServiceFormEvidence(doc Document, refs []Evidence) bool {
	for _, field := range []string{filingServiceScopeField, filingServiceAudienceField} {
		out := filingServicePresenceOutcome(doc, nil, field)
		if len(out.Notes) != 0 && supportsFilingFact(field, out.Evidence, refs) {
			return true
		}
	}
	return slices.ContainsFunc(refs, func(ref Evidence) bool {
		if ref.materialKey() != doc.materialKey() || ref.Kind != "" {
			return false
		}
		text := strings.TrimSpace(strings.TrimPrefix(ref.Quote, "表二"))
		match := legacyServiceHeading.FindStringIndex(text)
		return match != nil && filingServiceCellStatus(strings.TrimSpace(text[match[1]:])) == "checked"
	})
}

// hasServiceReportEvidence 用途 排除与报告实际服务对象和地理范围无关的引文。
// 参数 doc、refs、index 为同对象的报告、引文与已送审的出处表。
// 返回值 报告有 R03 或 R10 的服务原文支撑时为真。
func hasServiceReportEvidence(doc Document, refs []Evidence, index map[string]preparedSource) bool {
	for _, ref := range refs {
		if ref.materialKey() != doc.materialKey() || ref.Kind != "" {
			continue
		}
		text := comparable(ref.Quote)
		if !containsOne(text, []string{"服务对象", "服务范围", "覆盖", "面向", "公众", "内部人员", "内部员工", "访问", "用户", "仅供"}) ||
			slices.Contains([]string{"服务范围", "服务对象", "系统服务范围", "系统服务对象"}, text) {
			continue
		}
		if strings.HasPrefix(text, "r03") || strings.HasPrefix(text, "r10") {
			return true
		}
		for _, source := range index {
			if source.Ref.materialKey() == ref.materialKey() && source.Ref.Location == ref.Location &&
				strings.Contains(source.Prompt.Text, ref.Quote) &&
				(source.Prompt.BusinessSection == systemService || source.Prompt.BusinessSection == carriedBusiness) {
				return true
			}
		}
	}
	return false
}
