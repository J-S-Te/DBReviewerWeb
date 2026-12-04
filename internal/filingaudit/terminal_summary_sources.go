package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var terminalDataParagraph = regexp.MustCompile(
	`第\s*([1-9][0-9]*(?:\s*[、和及]\s*[1-9][0-9]*)*)\s*段`)
var terminalParagraphNumber = regexp.MustCompile(`[1-9][0-9]*`)
var terminalDataCapacity = regexp.MustCompile(`(?i)[0-9]+(?:\.[0-9]+)?\s*(?:GB|TB|MB)`)
var terminalDataResponsibility = regexp.MustCompile(
	`^数据责任仅见第\s*([1-9][0-9]*)\s*段(?:运维部门|运维单位)[“「"]([^“”「」"]{2,60})[”」"]`)
var terminalDataSectionHeading = regexp.MustCompile(`^\s*[，,、]?\s*(?:第\s*[1-9]|$)`)

// attachTerminalReportSummaryLocations 用途 定位已点名且与原件内容相符的数据描述和现有责任描述。
// 参数 issue、doc 为摘要待核及唯一原报告。
// 返回值 无。对引用范围的验证只提供导航，数据处理的结论仍由对应规则决定。
func attachTerminalReportSummaryLocations(issue *Issue, doc Document) {
	if doc.AttachmentID == "" || !terminalSummaryNotice(*issue) {
		return
	}
	if role := terminalDataResponsibility.FindStringSubmatch(issue.Message); len(role) != 0 {
		for _, line := range actualProtectionLines(unitResponsibilityLines(doc.Lines)) {
			if line.Location == "第 "+role[1]+" 段" && strings.Contains(line.Text, role[2]) &&
				containsOne(line.Text, []string{"负责运行维护", "负责运维", "运维部门", "运维单位"}) {
				appendTerminalReviewLocation(issue, doc.evidenceAt(line.Location, ""), "查看报告责任主体原文")
			}
		}
		return
	}
	for _, paragraph := range terminalDataSummaryParagraphs(issue.Message, doc) {
		appendTerminalReviewLocation(issue, paragraph, "查看报告承载数据原文")
	}
}

// terminalDataSummaryParagraphs 用途 把带有实际数据特征的明示段号对应到报告数据节。
// 参数 message、doc 为审核案语及实际报告。
// 返回值 数据规模或类别实填与案语吻合的原文坐标。
func terminalDataSummaryParagraphs(message string, doc Document) []Evidence {
	if !strings.HasPrefix(strings.TrimSpace(message), "第") ||
		containsOne(message, []string{"备案表", "另一报告", "附件", "示例"}) {
		return nil
	}
	locations := terminalDataParagraph.FindAllStringSubmatchIndex(message, 6)
	var refs []Evidence
	excerpts := reportDataExcerpts(doc)
	for i, index := range locations {
		end := len(message)
		if i+1 < len(locations) {
			end = locations[i+1][0]
		}
		body := message[index[1]:end]
		if terminalDataSectionHeading.MatchString(body) {
			continue
		}
		for _, number := range terminalParagraphNumber.FindAllString(message[index[2]:index[3]], 5) {
			where := "第 " + number + " 段"
			for _, excerpt := range excerpts {
				if excerpt.ref.Location == where && terminalCitedDataMatches(body, excerpt) {
					refs = append(refs, excerpt.ref)
				}
			}
		}
	}
	return refs
}

// terminalCitedDataMatches 用途 验证报告实际段落有案语写明的规模或数据类别。
// 参数 body、excerpt 为引用该段的摘要片段及原文。
// 返回值 实填数据规模与全部显式规模一致，或数据类别确实在原文时为真。
func terminalCitedDataMatches(body string, excerpt reportDataExcerpt) bool {
	if excerpt.section != reportCarriedData && excerpt.section != reportBusinessInfo {
		return false
	}
	required := terminalDataCapacity.FindAllString(body, 5)
	if len(required) != 0 {
		actual := terminalDataCapacity.FindAllString(excerpt.ref.Quote, -1)
		return !slices.ContainsFunc(required, func(value string) bool {
			return !slices.ContainsFunc(actual, func(cited string) bool {
				return strings.EqualFold(strings.Join(strings.Fields(cited), ""), strings.Join(strings.Fields(value), ""))
			})
		})
	}
	for _, term := range []string{"个人健康信息", "居民健康档案", "家庭档案", "疾病信息"} {
		if strings.Contains(body, term) && strings.Contains(excerpt.ref.Quote, term) {
			return true
		}
	}
	return false
}

var terminalCertificateReadability = regexp.MustCompile(
	`^图中备案编号平台名称和等级(?:无法读取|无法辨认|不清晰)无法核对其与.+(?:是否对应|是否一致)$`)

// foldTerminalCertificateContent 用途 把同一已附证明图的读图复核要求并回原图卡。
// 参数 issues、notice、doc、removed 为事项、待归并案语、唯一备案表和归并记录。
// 返回值 无。只收拢已定位原图且案语中的平台实填可从表四确认的复核。
func foldTerminalCertificateContent(issues []Issue, notice Issue, doc Document, removed map[string]bool) {
	if !terminalSummaryNotice(notice) || doc.AttachmentID == "" ||
		!terminalCertificateReadability.MatchString(auditIssueTextKey(notice.Message)) {
		return
	}
	refs := certificateImageEvidence(doc, "")
	if len(refs) != 1 || !terminalCertificatePlatformMentioned(doc, notice.Message) {
		return
	}
	photo := refs[0]
	tech := strings.TrimPrefix(photo.Kind, certificateImageKind)
	parent := terminalParentIssue(issues, func(issue Issue) bool {
		return issue.RuleID == notice.RuleID && issue.Status == "pending" && issue.Source != "human" &&
			issue.Field == tech+"_certificate_content" && terminalIssueCitesLocation(issue, photo)
	})
	if parent >= 0 {
		addTerminalIssueAdvice(&issues[parent], "查看原图中的平台名称、备案编号和安全等级，并与表四实填核对。")
		removed[notice.ID] = true
		return
	}
	for i := range issues {
		if issues[i].ID == notice.ID {
			appendTerminalReviewLocation(&issues[i], photo, "查看表四备案证明原图")
			return
		}
	}
}

// terminalCertificatePlatformMentioned 用途 确认说明引用了当前备案表唯一的实填平台名称。
// 参数 doc、message 为实际备案表及图像核验说明。
// 返回值 只有表四当前唯一平台名称出现在核验说明中时为真。
func terminalCertificatePlatformMentioned(doc Document, message string) bool {
	var names []string
	for index, section := range proofSourceSections(doc) {
		if section != "form4" {
			continue
		}
		name, found := strings.CutPrefix(fieldText(doc.Lines[index].Text), "平台名称")
		name, _, _ = strings.Cut(name, "平台备案编号")
		name = comparable(strings.Trim(name, "_＿：: \t"))
		if found && name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return len(names) == 1 && strings.Contains(comparable(message), names[0])
}

// foldTerminalReportCallRecaps 用途 将同一报告同一对调用和流转位置的通用复述合回具体待核事项。
// 参数 issues、doc、removed 为终审事项、唯一报告及应移除的复述记录。
// 返回值 无。不同调用对象或无法证明两侧位置归属时保留原事项。
func foldTerminalReportCallRecaps(issues []Issue, doc Document, removed map[string]bool) {
	if doc.AttachmentID == "" {
		return
	}
	excerpts := reportDataExcerpts(doc)
	for _, issue := range issues {
		if !terminalReportCallIssue(issue) || auditIssueTextKey(issue.Message) != auditIssueTextKey(callFlowComparisonPending) {
			continue
		}
		pair := terminalReportCallPair(issue, doc, excerpts)
		if len(pair) != 2 {
			continue
		}
		parent := terminalParentIssue(issues, func(candidate Issue) bool {
			return terminalReportCallIssue(candidate) &&
				auditIssueTextKey(candidate.Message) != auditIssueTextKey(callFlowComparisonPending) &&
				slices.Equal(terminalReportCallPair(candidate, doc, excerpts), pair)
		})
		if parent >= 0 {
			for _, ref := range issue.Evidence {
				if ref.materialKey() == doc.materialKey() && !terminalIssueCitesLocation(issues[parent], ref) {
					appendTerminalReviewLocation(&issues[parent], ref, "查看同一调用的补充报告原文")
				}
			}
			removed[issue.ID] = true
		}
	}
}

// terminalReportCallIssue 用途 限定可对账的机器生成报告调用流转待核。
// 参数 issue 为候选事项。
// 返回值 属于承载数据正式调用流转字段且待核时为真。
func terminalReportCallIssue(issue Issue) bool {
	return issue.RuleID == carriedDataRuleID && issue.Field == dataCallFlowField &&
		issue.Status == "pending" && (issue.Source == "deepseek" || issue.Source == "local_rules")
}

// terminalReportCallPair 用途 找出本事项真实引用的一处报告调用和一处报告流转。
// 参数 issue、doc、excerpts 为事项、唯一报告和该报告的实际章节。
// 返回值 调用与流转的唯一坐标，其他材料或多个流转位置不能确认时为空。
func terminalReportCallPair(issue Issue, doc Document, excerpts []reportDataExcerpt) []string {
	if slices.ContainsFunc(issue.Evidence, func(ref Evidence) bool { return ref.materialKey() != doc.materialKey() }) {
		return nil
	}
	var call, flow string
	for _, excerpt := range excerpts {
		if !issueTextCites(issue.Evidence, excerpt.ref) {
			continue
		}
		switch {
		case excerpt.section == reportDataCall && containsOne(excerpt.ref.Quote, []string{"调用", "调取", "互联"}):
			if call != "" {
				return nil
			}
			call = excerpt.ref.Location
		case excerpt.section == reportCarriedData && containsOne(excerpt.ref.Quote, []string{"调取", "调用", "流入", "流出"}):
			if flow != "" {
				return nil
			}
			flow = excerpt.ref.Location
		}
	}
	if call == "" || flow == "" {
		return nil
	}
	return []string{call, flow}
}
