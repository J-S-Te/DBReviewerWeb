package filingaudit

import (
	"slices"
	"strings"
)

// MergeLocalChecks 用途 保留模型结果和本地有原件依据的明确缺陷。
// 参数 reviewed、local 分别为模型核验后的结果和同一材料快照中的本地规则结果。
// 返回值 规则目录内的合并结果，模型本轮缺项时保留本地结论供人工核验。
func MergeLocalChecks(reviewed, local []Result) []Result {
	if len(reviewed) == 0 {
		return local
	}
	byRule := make(map[string]Result, len(reviewed))
	for _, check := range reviewed {
		byRule[check.RuleID] = check
	}
	checks := slices.Clone(local)
	for i, rule := range local {
		model, exists := byRule[rule.RuleID]
		if !exists {
			continue
		}
		checks[i] = model
		if rule.Status != "fail" || len(rule.Evidence) == 0 {
			continue
		}
		if model.Status == "fail" {
			checks[i] = mergeProvenIssues(model, rule)
		} else {
			checks[i] = rule
			if model.Status == "manual" && model.Message != invalidEvidenceMessage {
				model.Message = "【待核实】" + model.Message
				checks[i] = mergeProvenIssues(rule, model)
			}
		}
		checks[i].TopologyStatus = model.TopologyStatus
		if model.RuleID == "assets" {
			preserveMergedTopology(&checks[i], model)
		}
	}
	return checks
}

// preserveMergedTopology 用途为保留资产缺陷以外已取得的图文核对及具体待核事项。
// 参数 merged、model 为最终检查结果和已经过证据门禁的资产结论。
// 返回值 无。原图和同份报告的关联原文单独保留在最终规则的证据中。
func preserveMergedTopology(merged *Result, model Result) {
	merged.Evidence = slices.Clone(merged.Evidence)
	for _, ref := range model.Evidence {
		if ref.Kind == "image" || ref.Kind == "image_location" {
			merged.Evidence = appendUniqueTopologyEvidence(merged.Evidence, ref)
		}
	}
	lines := strings.Split(merged.Message, "\n")
	for _, finding := range model.findings {
		var label string
		switch {
		case topologyCheckedFinding(finding):
			label = "【已核对】"
			merged.Evidence = appendUniqueTopologyEvidence(merged.Evidence, topologyComparisonEvidence(finding.Evidence)...)
		case strings.HasPrefix(finding.Field, "topology_asset_") && finding.Kind == "defect":
			refs := pairedTopologyAssetEvidence(finding.Evidence, finding.Subject)
			if len(refs) == 0 {
				continue
			}
			label = "【明确缺陷】"
			merged.Status = "fail"
			merged.Evidence = appendUniqueTopologyEvidence(merged.Evidence, refs...)
		case (finding.Kind == "pending" || finding.Kind == "compare") &&
			specificTopologyReview(finding.Field, finding.Text):
			label = "【待核实】"
			merged.Evidence = appendUniqueTopologyEvidence(merged.Evidence, finding.Evidence...)
		default:
			continue
		}
		line := finding.Text
		if !strings.HasPrefix(line, label) {
			line = label + line
		}
		if !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
		merged.findings = mergeReviewFindings(merged.findings, []reviewFinding{finding})
	}
	var compared []Evidence
	for _, line := range protectionMessageLines(model.Message) {
		if strings.HasPrefix(line, "【已核对】") && strings.Contains(line, "拓扑") {
			if compared == nil {
				compared = topologyComparisonEvidence(model.Evidence)
			}
			if len(compared) == 0 {
				continue
			}
			merged.Evidence = appendUniqueTopologyEvidence(merged.Evidence, compared...)
		} else {
			if !specificTopologyReview("", line) {
				continue
			}
			if !protectionPendingLine(line) {
				line = "【待核实】" + line
			}
		}
		if !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	merged.Message = strings.TrimSpace(strings.Join(lines, "\n"))
}

// topologyCheckedFinding 用途为识别确有同份报告图像及正文支持的结构化拓扑核对。
// 参数 finding 为逐条核验的审核事项。
// 返回值 已核对具体拓扑关系且有双边原件引文时为真。
func topologyCheckedFinding(finding reviewFinding) bool {
	return finding.Kind == "checked" && (strings.HasPrefix(finding.Field, "topology_") ||
		strings.Contains(finding.Text, "拓扑")) && len(topologyComparisonEvidence(finding.Evidence)) != 0
}

// topologyComparisonEvidence 用途为按实际材料归属配对有用的完整图像观察与正文。
// 参数 refs 为单条已核对结果或旧版规则结果的引文。
// 返回值 来自具备图文双边依据的同份报告的引用，按原顺序保留。
func topologyComparisonEvidence(refs []Evidence) []Evidence {
	images, texts := make(map[materialKey]bool), make(map[materialKey]bool)
	for _, ref := range refs {
		if ref.AttachmentID == "" || strings.TrimSpace(ref.Quote) == "" {
			continue
		}
		switch ref.Kind {
		case "image":
			images[ref.materialKey()] = true
		case "":
			texts[ref.materialKey()] = true
		}
	}
	var paired []Evidence
	for _, ref := range refs {
		if images[ref.materialKey()] && texts[ref.materialKey()] && strings.TrimSpace(ref.Quote) != "" &&
			(ref.Kind == "" || ref.Kind == "image") {
			paired = append(paired, ref)
		}
	}
	return paired
}

// specificTopologyReview 用途为识别图像可用性之外的具体拓扑待核情况。
// 参数 field、line 为结构化审核字段及原审核说明。
// 返回值 需要核对具体数量、边界、连线等原有事项时为真。
func specificTopologyReview(field, line string) bool {
	if topologyStatusLine(line) || staleTopologyNotice(line) || skipIssueLine(line) {
		return false
	}
	if strings.HasPrefix(field, "topology_") && field != "topology_availability" {
		return true
	}
	return strings.Contains(line, "拓扑") &&
		containsOne(line, []string{"待核", "需核", "人工复核", "标注不清", "无法确认", "无法辨认"}) &&
		containsOne(line, []string{"数量", "台数", "边界", "连线", "节点", "分区", "资产位置", "定级范围"})
}

// appendUniqueTopologyEvidence 用途为合并图文核对出处并保留原先的显示顺序。
// 参数 existing、incoming 分别为已保留的引用与追加的引文。
// 返回值 保留原引文，只有未出现过的精确引用会追加。
func appendUniqueTopologyEvidence(existing []Evidence, incoming ...Evidence) []Evidence {
	for _, ref := range incoming {
		if !slices.Contains(existing, ref) {
			existing = append(existing, ref)
		}
	}
	return existing
}
