package filingaudit

import "strings"

// MergeChecks 用途 汇集本地规则和模型核验结果，保留两边已确证的问题。
// 参数 local 为规则目录顺序的本地结论，reviewed 为可选的模型核验结论。
// 返回值 新的逐项结论，原始结果不受影响。
func MergeChecks(local, reviewed []Result) []Result {
	return mergeChecks(local, reviewed, false)
}

// mergeChecks 用途 按规则归并两个结果集合并保护独立范围的疑点。
// 参数 local、reviewed 为待合并结果，distinctScopes 表示两边来自不同分块。
// 返回值 规则目录顺序的合并结论。
func mergeChecks(local, reviewed []Result, distinctScopes bool) []Result {
	byRule := make(map[string]Result, len(reviewed))
	for _, check := range reviewed {
		byRule[check.RuleID] = check
	}
	result := make([]Result, 0, len(local))
	for _, check := range local {
		model, ok := byRule[check.RuleID]
		if ok {
			check = mergeVerifiedCheck(check, model, distinctScopes)
		} else if len(reviewed) != 0 && check.Status != "fail" {
			// 只增补有依据的缺陷。缺失的模型规则继续由建议层识别为未完成。
			continue
		}
		result = append(result, check)
	}
	return result
}

// mergeVerifiedCheck 用途 为同一规则保留独立缺陷、待核实事项及可信证据。
// 参数 local、model 为两份已核验结论，distinctScopes 表示来自不同原件范围。
// 返回值 供办件查看的合并结论。
func mergeVerifiedCheck(local, model Result, distinctScopes bool) Result {
	if model.Message == "" && model.Status == local.Status {
		return local
	}
	if local.Status == "fail" && model.Status == "" {
		return local
	}
	if local.Status == "pass" || local.Status == "not_applicable" {
		return model
	}
	if model.Status == "pass" || model.Status == "not_applicable" {
		if local.Status == "fail" || distinctScopes && local.Status == "manual" {
			return local
		}
		return model
	}
	result := model
	result.findings = mergeReviewFindings(append([]reviewFinding(nil), mergeableFindings(local)...), mergeableFindings(model))
	result.locators = distinctFindingEvidence(local.locators, model.locators)
	result.Evidence = mergeFindingEvidence(local.Evidence, model.Evidence)
	if local.Status == "fail" {
		result.Status = "fail"
	}
	if local.Status == "manual" && (model.Status == "" ||
		model.Status == "manual" && len(model.Evidence) == 0 && len(model.findings) == 0) {
		return result
	}
	result.Message = mergeFindingMessages(append(strings.Split(local.Message, "\n"),
		strings.Split(model.Message, "\n")...), nil)
	return result
}

// mergeableFindings 用途 在合并时保留旧式失败结论及其实际证据。
// 参数 check 为当前已经核验的审核项。
// 返回值 可与逐条发现一起保留的缺陷或疑点。
func mergeableFindings(check Result) []reviewFinding {
	if len(check.findings) == 0 && check.Status == "fail" && len(check.Evidence) != 0 {
		return []reviewFinding{{Kind: findingDefect, Text: check.Message, Evidence: check.Evidence}}
	}
	return check.findings
}
