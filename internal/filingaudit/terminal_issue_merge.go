package filingaudit

import (
	"regexp"
	"strings"
)

// 终审问题在发布前按事实归并，避免同一事实被逐窗口、摘要和补正建议重复发布。

var (
	// gradeFactPattern 匹配等级核对事实，用于把错挂到其他规则的等级问题归位。
	gradeFactPattern = regexp.MustCompile("(最终(?:安全保护)?等级|业务信息(?:安全保护)?等级|系统服务(?:安全保护)?等级|表三 ?0?3|等级矩阵|定级矩阵)")
	// personFactPattern 匹配主管人员姓名比对事实。
	personFactPattern = regexp.MustCompile("(R05|直接负责的主管人员).*(姓名|比对|一致)|姓名.*(R05|主管人员)")
	// materialListPattern 匹配表五材料清单事实。
	materialListPattern = regexp.MustCompile("(建设或整改设计方案|专用产品清单|安全服务清单|指导定级文件|材料清单|附件名称|□有|√有)")
	// factTopicKeywords 是需要按事实归并的稳定主题词。
	factTopicKeywords = []string{"建设年月", "投入运行", "定级对象名称", "系统名称", "存储位置"}
)

// genericSummaryIssues 是没有具体核对内容的摘要复述。
var genericSummaryIssues = []string{"原件内有独立事项需继续核实。", "原件内有独立事项需继续核实"}

// refineTerminalIssues 用途 归并同一事实的重复发布并丢弃无内容的摘要复述。
// 参数 issues 为已归属并合并相似项的终审问题。
// 返回值 每类事实至多一条、并保留补正建议的问题列表。
func refineTerminalIssues(issues []Issue) []Issue {
	kept := make([]Issue, 0, len(issues))
	index := make(map[string]int, len(issues))
	for _, issue := range issues {
		if isGenericSummaryIssue(issue) {
			continue
		}
		key := issueFactTopic(issue)
		if key == "" {
			kept = append(kept, issue)
			continue
		}
		slot, exists := index[key]
		if !exists {
			index[key] = len(kept)
			kept = append(kept, issue)
			continue
		}
		kept[slot] = mergeIssueFacts(kept[slot], issue)
	}
	return kept
}

// issueFactTopic 用途 提取可归并的事实主题，没有稳定主题时返回空。
// 参数 issue 为终审问题。
// 返回值 规则、事实主题及可识别定级对象组成的归并键。
func issueFactTopic(issue Issue) string {
	message := issue.Message
	for _, topic := range factTopicKeywords {
		if strings.Contains(message, topic) {
			key := issue.RuleID + "|" + topic
			// 多对象材料中，同一规则同一事实主题仍属于不同定级对象，不能合并成一条。
			if subject := comparable(strings.TrimSpace(issue.Subject)); subject != "" {
				key += "|" + subject
			}
			// 同对象的独立字段缺陷分别保留，不能因共用事实主题被互相掩盖。
			if field := normalizeIssuePosition(issue.Field); field != "" {
				key += "|" + field
			}
			return key
		}
	}
	return ""
}

// mergeIssueFacts 用途 合并同一事实的重复问题，保留更确定的结论并补足出处。
// 参数 current 为已保留的问题，incoming 为重复发布。
// 返回值 合并后的问题，补正建议追加在说明末尾。
func mergeIssueFacts(current, incoming Issue) Issue {
	if incoming.Status == "confirmed" && current.Status != "confirmed" {
		current.Status = "confirmed"
		current.Kind = "defect"
		current.Message = incoming.Message
	} else if incoming.Status == current.Status && len(incoming.Message) < len(current.Message) {
		current.Message = incoming.Message
	}
	for _, ref := range incoming.Evidence {
		if !containsEvidenceRef(current.Evidence, ref) {
			current.Evidence = append(current.Evidence, ref)
		}
	}
	if advice := issueAdvice(incoming.Message); advice != "" && !strings.Contains(current.Message, advice) {
		current.Message = strings.TrimRight(current.Message, "。") + "；" + advice
	}
	return current
}

// issueAdvice 用途 从摘要复述中提取补正建议。
// 参数 message 为问题原文。
// 返回值 含补正措辞的建议文本，没有时为空。
func issueAdvice(message string) string {
	if !strings.Contains(message, "补充") && !strings.Contains(message, "建议") {
		return ""
	}
	if index := strings.Index(message, "怎么处理："); index >= 0 {
		return strings.TrimSpace(message[index+len("怎么处理："):])
	}
	if index := strings.Index(message, "建议"); index >= 0 {
		return strings.TrimSpace(message[index:])
	}
	return ""
}

// isGenericSummaryIssue 用途 判断是否为没有具体核对内容的摘要复述。
// 参数 issue 为终审问题。
// 返回值 无来源依据且只有通用措辞时为真。
func isGenericSummaryIssue(issue Issue) bool {
	if issue.Source != "summary" || len(issue.Evidence) != 0 {
		return false
	}
	message := strings.TrimSpace(issue.Message)
	return slicesContainsString(genericSummaryIssues, message)
}

// containsEvidenceRef 用途 判断证据是否已经存在。
func containsEvidenceRef(refs []Evidence, target Evidence) bool {
	for _, ref := range refs {
		if ref.AttachmentID == target.AttachmentID && ref.Location == target.Location && ref.Quote == target.Quote {
			return true
		}
	}
	return false
}

// slicesContainsString 用途 判断字符串是否在列表中。
func slicesContainsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
