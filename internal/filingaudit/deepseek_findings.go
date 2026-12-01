package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const reportDefectPrefix = "【明确缺陷】"
const reportUnresolvedPrefix = "【待核实】"
const reportAdvicePrefix = "【建议完善】"
const comparedFactPrefix = "【已核对】"
const crossMaterialDefectPrefix = "【跨材料缺陷】"
const carriedReportFindingPrefix = "【沿用单件】"
const newUnresolvedPrefix = "【新增待核实】"
const noSourceContentPrefix = "【本件无对应内容】"

var reportCheckID = regexp.MustCompile(`\bR(?:0[1-9]|1[0-4])\b`)
var reviewMessageBreaks = strings.NewReplacer(
	reportDefectPrefix, "\n"+reportDefectPrefix,
	reportUnresolvedPrefix, "\n"+reportUnresolvedPrefix,
	reportAdvicePrefix, "\n"+reportAdvicePrefix,
	comparedFactPrefix, "\n"+comparedFactPrefix,
	crossMaterialDefectPrefix, "\n"+crossMaterialDefectPrefix,
	carriedReportFindingPrefix, "\n"+carriedReportFindingPrefix,
	newUnresolvedPrefix, "\n"+newUnresolvedPrefix,
	noSourceContentPrefix, "\n"+noSourceContentPrefix,
	"【待比对】", "\n【待比对】",
)

// preserveReportFindings 用途 保留逐份审核已记录的报告缺陷、待核事项和建议。
// 参数 result 是当前审核项的汇总结论，files 是经过原件证据校验的逐份结果。
// 返回值 无。
func preserveReportFindings(result *Result, files []reviewedDocument) {
	var findings, advice []string
	var defectEvidence, unresolvedEvidence, adviceEvidence []Evidence
	status := result.Status
	for _, file := range files {
		if file.doc.Kind != report {
			continue
		}
		for _, check := range file.checks {
			if check.RuleID != result.RuleID || check.Message == invalidEvidenceMessage {
				continue
			}
			required, optional, defect := reportFindingLines(check)
			findings = append(findings, required...)
			advice = append(advice, optional...)
			switch {
			case defect:
				defectEvidence = append(defectEvidence, check.Evidence...)
				status = "fail"
			case len(required) != 0:
				unresolvedEvidence = append(unresolvedEvidence, check.Evidence...)
				if status == "pass" || status == "not_applicable" {
					status = "manual"
				}
			case len(optional) != 0:
				adviceEvidence = append(adviceEvidence, check.Evidence...)
			}
		}
	}
	if len(findings) == 0 && len(advice) == 0 {
		return
	}

	// 汇总状态被报告问题覆盖时，仍保留有引用的局部比对事实。
	singleFindings := findings
	hasSinglePending := slices.ContainsFunc(singleFindings, func(line string) bool {
		return strings.HasPrefix(line, reportUnresolvedPrefix)
	})
	var summaryEvidence []Evidence
	for raw := range strings.SplitSeq(reviewMessageBreaks.Replace(result.Message), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case len(singleFindings) != 0 && strings.HasPrefix(line, carriedReportFindingPrefix):
			continue
		case result.RuleID == "protection_level" && restatesReportLevelDefect(line, singleFindings):
			continue
		case restatesLegacyPending(line, singleFindings):
			summaryEvidence = result.Evidence
			continue
		case strings.HasPrefix(line, newUnresolvedPrefix):
			findings = append(findings, reportUnresolvedPrefix+strings.TrimPrefix(line, newUnresolvedPrefix))
			summaryEvidence = result.Evidence
		case strings.HasPrefix(line, comparedFactPrefix) && len(result.Evidence) != 0:
			advice = append(advice, line)
			summaryEvidence = result.Evidence
		case result.Message != invalidEvidenceMessage &&
			(status == result.Status || result.Status == "manual"):
			if strings.HasPrefix(line, reportAdvicePrefix) {
				advice = append(advice, line)
			} else {
				findings = append(findings, line)
			}
			summaryEvidence = result.Evidence
		}
	}
	result.Status = status
	if hasSinglePending {
		findings = withoutScopeNotes(findings)
	}
	result.Message = mergeFindingMessages(findings, advice)
	result.Evidence = mergeFindingEvidence(defectEvidence, unresolvedEvidence, summaryEvidence, adviceEvidence)
}

// restatesLegacyPending 用途 仅在旧格式中可以确认事项同一时移除待核实的重述。
// 参数 line 是汇总说明，single 是已保留的报告事项。
// 返回值 确认为同一待核实事项时为真。
func restatesLegacyPending(line string, single []string) bool {
	if !strings.HasPrefix(line, reportUnresolvedPrefix) {
		return false
	}
	for _, original := range single {
		if !strings.HasPrefix(original, reportUnresolvedPrefix) {
			continue
		}
		if comparable(original) == comparable(line) ||
			(onlyConclusionNamePending(original) && onlyConclusionNamePending(line)) {
			return true
		}
	}
	return false
}

// onlyConclusionNamePending 用途 识别报告结论表中对象名称缺失的单一问题。
// 参数 line 为一条待核实说明。
// 返回值 范围明确且未混入其他材料或字段时为真。
func onlyConclusionNamePending(line string) bool {
	if !strings.Contains(line, "结论表") ||
		(!strings.Contains(line, "对象名称") && !strings.Contains(line, "系统名称")) {
		return false
	}
	return !slices.ContainsFunc([]string{"备案表", "专家", "信用代码", "单位名称", "日期", "同时", "以及"},
		func(field string) bool { return strings.Contains(line, field) })
}

// withoutScopeNotes 用途 去掉已被待核实事项覆盖的材料范围说明。
// 参数 lines 是逐行的问题记录，独立的新增待核实事项已归入待核实。
// 返回值 保留所有实际问题和核验动作的记录。
func withoutScopeNotes(lines []string) []string {
	var pending []string
	for _, line := range lines {
		if detail, ok := strings.CutPrefix(line, reportUnresolvedPrefix); ok {
			pending = append(pending, comparable(detail))
		}
	}
	return slices.DeleteFunc(lines, func(line string) bool {
		detail, ok := strings.CutPrefix(line, noSourceContentPrefix)
		key := comparable(detail)
		return ok && key != "" && slices.ContainsFunc(pending, func(known string) bool {
			return strings.Contains(known, key)
		})
	})
}

// restatesReportLevelDefect 用途 识别汇总阶段对已有 R09、R14 报告内缺陷的重述。
// 参数 line 是汇总行，singleFindings 是合并前的逐件报告问题。
// 返回值 所提及的报告内等级缺陷均已由逐件审核承接时为真。
func restatesReportLevelDefect(line string, singleFindings []string) bool {
	kind := legacyLevelDefectField(line)
	return kind != "" && slices.ContainsFunc(singleFindings, func(single string) bool {
		return legacyLevelDefectField(single) == kind
	})
}

// legacyLevelDefectField 用途 识别旧版文字中已知的两类专项等级缺陷。
// 参数 line 为一条旧版审核说明。
// 返回值 明确识别的事项字段，其他情况为空。
func legacyLevelDefectField(line string) string {
	if !strings.HasPrefix(line, reportDefectPrefix) && !strings.HasPrefix(line, crossMaterialDefectPrefix) {
		return ""
	}
	switch reportCheckID.FindString(line) {
	case "R09":
		if (strings.Contains(line, "过低") || strings.Contains(line, "偏低")) &&
			(strings.Contains(line, "定级") || strings.Contains(line, "等级")) {
			return dataFloorField
		}
		if (strings.Contains(line, "重要数据") || strings.Contains(line, "核心数据")) &&
			(strings.Contains(line, "下限") || strings.Contains(line, "至少") ||
				strings.Contains(line, "低于") || strings.Contains(line, "业务信息") && strings.Contains(line, "等级")) {
			return dataFloorField
		}
	case "R14":
		if strings.Contains(line, "较高者") ||
			((strings.Contains(line, "最终") || strings.Contains(line, "总体")) &&
				(strings.Contains(line, "等级推导") || (strings.Contains(line, "等级") &&
					(strings.Contains(line, "业务信息") || strings.Contains(line, "系统服务") || strings.Contains(line, "分项"))))) {
			return maximumLevelField
		}
	}
	return ""
}

// reportFindingLines 用途 取得报告自身的问题，保留其他材料可解决的待比对项给汇总判断。
// 参数 check 是一个已通过引用校验的报告规则结论。
// 返回值 必须保留的发现、建议，以及是否存在有证据的明确缺陷。
func reportFindingLines(check Result) (required, advice []string, defect bool) {
	defect = check.Status == "fail" && len(check.Evidence) != 0
	hasDefectLine := false
	for raw := range strings.SplitSeq(reviewMessageBreaks.Replace(check.Message), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case defect && strings.HasPrefix(line, reportDefectPrefix):
			required = append(required, line)
			hasDefectLine = true
		case strings.HasPrefix(line, reportUnresolvedPrefix):
			required = append(required, line)
		case strings.HasPrefix(line, reportAdvicePrefix):
			advice = append(advice, line)
		case !strings.HasPrefix(line, "【") && len(check.Evidence) != 0 &&
			(check.Status == "manual" || defect) && reportCheckID.MatchString(line):
			required = append(required, reportUnresolvedPrefix+" "+line)
		}
	}
	if defect && !hasDefectLine {
		// 兼容没有按行标记的有效结论，避免丢掉已证实的完整说明。
		return strings.Split(check.Message, "\n"), nil, true
	}
	return required, advice, defect
}

// mergeFindingMessages 用途 优先合并必须保留的问题，再补充已核对事实和建议。
// 参数 findings 是明确缺陷和待核事项，optional 是可在剩余篇幅内保留的其他说明。
// 返回值 满足已有长度上限的结论，超限时保留提示供人工复核。
func mergeFindingMessages(findings, optional []string) string {
	var unique []string
	seen := make(map[string]bool)
	for _, raw := range findings {
		line := strings.TrimSpace(raw)
		key := reviewMessageLineKey(line)
		if line != "" && !seen[key] {
			unique = append(unique, line)
			seen[key] = true
		}
	}
	message := strings.Join(unique, "\n")
	remaining := maxReviewMessageRunes - utf8.RuneCountInString(message)
	if remaining < 0 {
		return limitRequiredFindings(unique)
	}
	for _, line := range optional {
		separator := 0
		if len(unique) != 0 {
			separator = 1
		}
		size := utf8.RuneCountInString(line) + separator
		key := reviewMessageLineKey(line)
		if line != "" && size <= remaining && !seen[key] {
			unique = append(unique, line)
			seen[key] = true
			remaining -= size
		}
	}
	return strings.Join(unique, "\n")
}

// reviewMessageLineKey 用途 归一化建议中等义的无流转填写用语。
// 参数 line 是带事项类型和位置的完整审核说明。
// 返回值 保留流转范围、条件和动作的比较内容。
func reviewMessageLineKey(line string) string {
	if strings.HasPrefix(line, reportAdvicePrefix) {
		return strings.ReplaceAll(line, "明确无流转时写明", "无流转时写明")
	}
	return line
}

// limitRequiredFindings 用途 在必要问题超过旧接口容量时保留可显示的问题及复核提示。
// 参数 lines 按报告原始问题和汇总补充排列。
// 返回值 带超限提示且符合已有长度上限的结论。
func limitRequiredFindings(lines []string) string {
	const notice = "【待核实】说明长度受限，仍有事项未展开，请定位原件复核。"
	remaining := maxReviewMessageRunes - utf8.RuneCountInString(notice)
	var kept []string
	for _, line := range lines {
		size := utf8.RuneCountInString(line) + 1
		if size <= remaining {
			kept = append(kept, line)
			remaining -= size
		} else if len(kept) == 0 {
			kept = append(kept, string([]rune(line)[:remaining-1]))
			break
		}
	}
	return strings.Join(append(kept, notice), "\n")
}

// mergeFindingEvidence 用途 按结论优先级合并原件依据。
// 参数 groups 按业务优先级提供各组已核验出处。
// 返回值 去重后且符合现有数量上限的出处。
func mergeFindingEvidence(groups ...[]Evidence) []Evidence {
	var merged []Evidence
	for _, group := range groups {
		for _, evidence := range group {
			if !slices.Contains(merged, evidence) {
				merged = append(merged, evidence)
			}
			if len(merged) == maxReviewEvidence {
				return merged
			}
		}
	}
	return merged
}
