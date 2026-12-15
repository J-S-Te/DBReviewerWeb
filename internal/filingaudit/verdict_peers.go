package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var accessedDatabase = regexp.MustCompile(`(?:访问|读取|调取)([\p{Han}a-zA-Z0-9·_-]{1,40}数据库)`)

// peerStatements 用途 将表二的具名连接与同一报告逐处记载的连接对端配对。
// 参数 refs 为表二原文在先、报告引文在后的本地取证结果。
// 返回值 原件中的表端名称和报告对端名称，缺少定位、跨报告或存在非对端证据时返回空。
func peerStatements(refs []Evidence) (string, []string) {
	if len(refs) < 2 || !separateMaterialSources(refs[0], refs[1]) {
		return "", nil
	}
	formText := strings.TrimSpace(refs[0].Quote)
	if !selectedInterconnectionOption.MatchString(formText) ||
		!selectedInterconnectionLink(selectedInterconnectionOption.ReplaceAllString(formText, "")) {
		return "", nil
	}
	label := filingInterconnectionPeer.FindStringSubmatch(formText)
	if len(label) != 2 || !filled(label[1]) {
		return "", nil
	}
	var names []string
	for i, ref := range refs {
		if ref.Kind != "" || ref.AttachmentID == "" || !ref.HasDirectQuote() || !hasPhysicalReviewLocation(ref) {
			return "", nil
		}
		if i == 0 {
			continue
		}
		if ref.materialKey() != refs[1].materialKey() {
			return "", nil
		}
		clauses := interconnectionClauses(ref.Quote, "")
		if len(clauses) != 1 {
			return "", nil
		}
		present, _ := classifyInterconnectionClause(clauses[0], "")
		if !present && !directsToSystemDatabase(clauses[0], "") {
			return "", nil
		}
		peer := issueReportEndpoint.FindStringSubmatch(ref.Quote)
		if len(peer) != 2 {
			peer = accessedDatabase.FindStringSubmatch(ref.Quote)
		}
		if len(peer) != 2 || !filled(peer[1]) {
			return "", nil
		}
		names = appendUniqueStrings(names, peer[1])
	}
	return label[1], names
}

// peerVerdict 用途 用已读到的两端实值说明无法确认的关系，保留其他报告证据。
// 参数 refs 为表二与报告中逐处定位的互联引用。
// 返回值 具名对端的差异说明，不能证明名称差异时为空。
func peerVerdict(refs []Evidence) string {
	name, targets := peerStatements(refs)
	if name == "" || slices.ContainsFunc(targets, func(target string) bool { return comparable(target) == comparable(name) }) {
		return ""
	}
	listed := "“" + strings.Join(targets[:min(2, len(targets))], "”、“") + "”"
	if len(targets) > 2 {
		listed += "等对端"
	}
	return "表二 07 填写“" + name + "”，报告记载" + listed + "，现有材料无法确认是否为同一对端。"
}

// samePeerQuestion 用途 仅合并同一表格选项及同一报告原句所写的具名互联疑点。
// 参数 local 为原子检查卡，other 为待比较的机器意见。
// 返回值 确认无独立发现且两端实际值与原件相符时为真。
func samePeerQuestion(local, other AuditConclusion) bool {
	if len(local.Evidence) < 2 || other.Conflict != "" || other.CarriedOver || other.owner == ambiguousObjectOwner ||
		(local.owner != "" && other.owner != "" && local.owner != other.owner) ||
		other.CheckKey != interconnectionConsistencyField || other.Conclusion != "pending" || other.Quality ||
		!slices.Equal(other.RuleIDs, []string{"business_description"}) || slices.Contains(other.Sources, "human") ||
		len(other.Evidence) != 2 || !bilateralTextPair(other.Evidence) || !issueTextCites(other.Evidence, local.Evidence[0]) ||
		containsOne(other.Reason, []string{"另有", "同时", "数量", "边界", "部署", "位置", "时点", "；", "\n"}) {
		return false
	}
	if !containsOne(other.Reason, []string{"同一系统", "同一对端", "同一互联对象"}) {
		return false
	}
	issue := Issue{Message: strings.TrimPrefix(other.Reason, "模型提示（待人工核对）：")}
	if strings.ContainsAny(strings.TrimRight(issue.Message, "。!！"), "。！？") {
		return false
	}
	return slices.ContainsFunc(local.Evidence[1:], func(ref Evidence) bool {
		return issueCitesReportEndpoint(other.Evidence, ref) && issueMentionsInterconnectionPair(issue, local.Evidence[0], ref)
	})
}

// peerReviewOwner 用途 仅允许有正式表二字段实证的本批本地待核卡承接同源模型疑点。
// 参数 c 为候选互联结论。
// 返回值 是否有完整的表端名称与报告实际互联证据。
func peerReviewOwner(c AuditConclusion) bool {
	return c.CheckKey == interconnectionConsistencyField && c.Conclusion == "pending" && !c.Quality &&
		c.ScopeKey != "" && c.Conflict == "" && !c.CarriedOver && c.owner != ambiguousObjectOwner &&
		strings.HasPrefix(c.ID, "subcheck:") && !slices.Contains(c.Sources, "human") &&
		peerVerdict(c.Evidence) != ""
}

// consolidatePeerReviews 用途 汇总同一对端的模型意见和本地待核，保留原文定位与人工意见。
// 参数 cards 为已判定的本批卡片。
// 返回值 每个唯一同源互联问题一张卡，多个候选或其他对端分别保留。
func consolidatePeerReviews(cards []AuditConclusion) []AuditConclusion {
	var owners []int
	for i, c := range cards {
		if peerReviewOwner(c) {
			owners = append(owners, i)
		}
	}
	if len(owners) == 0 {
		return cards
	}
	remove := make(map[int]bool)
	for i, c := range cards {
		if slices.Contains(owners, i) {
			continue
		}
		target := -1
		for _, j := range owners {
			if !samePeerQuestion(cards[j], c) {
				continue
			}
			if target >= 0 {
				target = -1
				break
			}
			target = j
		}
		if target >= 0 {
			dst := &cards[target]
			dst.Sources = appendUniqueStrings(dst.Sources, c.Sources...)
			// 双方原句和物理位置均已包含在主卡；保留字段短引，长上下文可从原回执追溯。
			dst.ReviewLocations = mergeIssueReviewLocations(dst.ReviewLocations, c.ReviewLocations)
			remove[i] = true
		}
	}
	out := cards[:0]
	for i, c := range cards {
		if !remove[i] {
			out = append(out, c)
		}
	}
	return out
}
