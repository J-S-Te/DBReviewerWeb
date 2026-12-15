package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestVerdictThreeInterconnectionQuotes 用途 同一报告的多处对端原文应使业务疑点可复核，不能变成技术缺口。
// 参数 t 为不同证据来源和网间连接的覆盖回归上下文。
// 返回值 无。
func TestVerdictThreeInterconnectionQuotes(t *testing.T) {
	doc := interconnectionTestForm("☑3与本单位其他系统连接（订单平台）", "第 19 段", 1)
	other := interconnectionTestReport("备案业务系统", "通过专网与采购系统数据库互联。")
	refs := []Evidence{doc.evidenceAt("第 19 段", doc.Lines[1].Text),
		other.evidenceAt("第 8 段", "通过专网与采购系统数据库互联"),
		other.evidenceAt("第 41 段", "通过专网访问采购系统数据库")}
	for _, bad := range []bool{false, true} {
		if bad {
			refs[2].AttachmentID = "unrelated"
		}
		item := interconnectionPending(doc, "第 19 段", "已定位备案表的互联对象及报告的数据库连接，请核对两方记载是否为同一对端。", refs)
		coverage := &Coverage{Status: "complete", Subchecks: []AuditSubcheck{item}}
		recordRequiredFieldGaps(coverage)
		if len(coverage.Gaps) != 1 || coverage.classifyReviewGaps() != bad {
			t.Errorf("多条引文分类错误，混入其他报告 %t", bad)
		}
		if bad {
			continue
		}
		if !strings.Contains(item.Message, "订单平台") || !strings.Contains(item.Message, "采购系统数据库") || strings.Contains(item.Message, "请核") {
			t.Error("缺少对端实值", item.Message)
		}
		peer := item
		peer.Status, peer.partial, peer.ScopeKey = "checked", false, "ai"
		peer.Evidence = slices.Clone(refs[:2])
		coverage.Subchecks = append(coverage.Subchecks, peer)
		settleBilateralResults([]Result{{RuleID: item.RuleID, Status: "pass"}}, coverage, nil)
		if len(coverage.Subchecks) != 1 || len(coverage.Subchecks[0].Evidence) != 3 {
			t.Error("同一事实残留通过或丢失引文")
		}
	}
}

// TestVerdictBoundaryPeer 用途 从同报告服务章节补取使用者，保留入口缺证并拒绝跨件借用。
// 参数 t 为真实用户声明、否定句、无关技术文字与截断的回归上下文。
// 返回值 无。
func TestVerdictBoundaryPeer(t *testing.T) {
	pair := reviewRelation{"service_boundary", "系统边界与服务对象", "R02", "R03"}
	const left = "网关以内属于本次定级范围。"
	const right = "通过行业专网与采购平台数据库互联，实时调取订单数据。"
	for _, tc := range []struct {
		staff, id  string
		cut, valid bool
	}{
		{"平台主要服务于各学校、教育机构工作人员，通过专网访问采购平台数据库。", "r", false, true},
		{"平台主要服务于教育机构工作人员。", "other", false, false},
		{"平台主要服务于教育机构工作人员。", "r", true, false},
		{"平台不再服务于教育机构工作人员。", "r", false, false},
		{"拟建方案，平台主要服务于学校工作人员。", "r", false, false},
		{"平台负责人为本单位工作人员。", "r", false, false},
		{"平台部署于行业云。", "r", false, false},
	} {
		w := relationWindow{Pairs: []reviewRelation{pair}, incomplete: map[string]bool{pair.Key: tc.cut}, Sources: []relationSource{
			{"a", "R02", left, Evidence{AttachmentID: "r", Location: "第 4 段"}},
			{"b", "R03", right, Evidence{AttachmentID: "r", Location: "第 9 段"}},
			{"c", "R10", tc.staff, Evidence{AttachmentID: tc.id, Location: "第 44 段"}},
		}}
		raw, err := json.Marshal(map[string]any{"reviews": []relationReceipt{{Key: pair.Key, Result: "scope_difference", Basis: "comparison", Left: aiCitation{"a", left}, Right: aiCitation{"b", right}}}})
		if err != nil {
			t.Fatal(err)
		}
		var out ComprehensiveReview
		w.verify("unit", raw, &out)
		if !tc.valid {
			if len(out.Items) != 0 || len(out.Limitations) == 0 {
				t.Errorf("非法补证未被拦截 %+v", tc)
			}
			continue
		}
		if len(out.Items) != 1 || len(out.Limitations) != 0 {
			t.Errorf("可定位的范围疑点误判为漏审 %v", out.Limitations)
			continue
		}
		row := out.Items[0]
		if row.Status != "pending" || len(row.Evidence) != 3 || !row.reviewable(row.Evidence) || !strings.Contains(row.Message, "入口") || strings.Contains(row.Message, "请核") {
			t.Error("漏发三处同源原文", row.Message)
		}
	}
}

// TestVerdictImpactNames 用途 对比同一句中完整列举的数据名称，修饰词不同要给出实值且不扩大为明确缺陷。
// 参数 t 为同源原文与缺少对应项的测试上下文。
// 返回值 无。
func TestVerdictImpactNames(t *testing.T) {
	const scope = "业务信息包括订单数据、客户登记数据。"
	const effect = "数据被篡改后将导致订单处理停滞"
	for _, tc := range []struct {
		prefix    string
		different bool
	}{
		{"业务信息包括订单数据、客户登记修改数据，一旦泄露将影响隐私；", true},
		{"业务信息包括订单数据、客户登记数据；", false},
		{"示例包括订单数据、客户登记修改数据。", false},
	} {
		w := relationWindow{Pairs: []reviewRelation{businessConsequence}, Sources: []relationSource{
			{"a", "R06", scope, Evidence{AttachmentID: "r", Location: "第 21 段"}},
			{"b", "R07", tc.prefix + effect, Evidence{AttachmentID: "r", Location: "第 23 段"}},
		}}
		raw, err := json.Marshal(map[string]any{"reviews": []relationReceipt{{Key: businessConsequence.Key, Result: "uncertain", Basis: "impact", Left: aiCitation{"a", scope}, Right: aiCitation{"b", effect}}}})
		if err != nil {
			t.Fatal(err)
		}
		var out ComprehensiveReview
		w.verify("o", raw, &out)
		if len(out.Items) != 1 {
			t.Errorf("有效因果引文未接收 %v", out.Limitations)
			continue
		}
		row := out.Items[0]
		headline, _, _ := strings.Cut(row.Message, "。")
		if row.Status != "pending" || strings.Contains(row.Message, "请核对") || !strings.Contains(row.Evidence[1].Quote, effect) {
			t.Error("仍有空泛提问或丢失后果")
		}
		if strings.Contains(headline, "客户登记修改数据") != tc.different || tc.different && (!strings.Contains(headline, "客户登记数据") || !strings.Contains(row.Evidence[1].Quote, "客户登记修改数据")) {
			t.Error("数据名称差异缺少实际引文", headline)
		}
	}
}

// TestVerdictStorageOwner 用途 仅将同一引文的无字段存储缺证摘要并入表六。
// 参数 t 为原文及不同位置、独立人工结论的归并上下文。
// 返回值 无。
func TestVerdictStorageOwner(t *testing.T) {
	ref := Evidence{AttachmentID: "r", Location: "第 8 段", Quote: "所有数据存储在云平台数据库中"}
	summary := AuditConclusion{RuleIDs: []string{carriedDataRuleID}, Sources: []string{"summary"}, Reason: carriedStorageGeneric, Evidence: []Evidence{ref}, Conclusion: "pending"}
	owner := AuditConclusion{ID: "comprehensive:storage", CheckKey: filingReportDataPair, ScopeKey: "object", Conclusion: "pending", storageGapOnly: true, Evidence: []Evidence{{AttachmentID: "f", Location: "第 23 段", Quote: "☑公有云"}, ref}}
	human := summary
	human.Sources = []string{"human"}
	other := summary
	other.Evidence = slices.Clone(summary.Evidence)
	other.Evidence[0].Quote = "数据暂存于外部备份平台"
	got := consolidateStorageReviews([]AuditConclusion{owner, summary, human, other})
	if len(got) != 3 || !slices.Contains(got[1].Sources, "human") || got[2].Evidence[0].Quote != other.Evidence[0].Quote {
		t.Error("同源存储缺口未唯一归并或独立意见丢失", len(got))
	}
}

// TestVerdictPeerHistory 用途 检验同一事实重审不重复追问，避免跨范围、否定和独立意见误并。
// 参数 t 为多引文、旧批次和无效记录的测试上下文。
// 返回值 无。
func TestVerdictPeerHistory(t *testing.T) {
	refs := []Evidence{
		{AttachmentID: "f", Location: "第 20 段", Quote: "☑3与本单位其他系统连接（订单平台）"},
		{AttachmentID: "r", Location: "第 9 段", Quote: "通过专网与采购平台数据库互联"},
		{AttachmentID: "r", Location: "第 32 段", Quote: "通过专网访问采购平台数据库"},
	}
	for _, q := range []string{"拟通过专网访问采购平台数据库", "未通过专网访问采购平台数据库", "离线访问采购平台数据库"} {
		invalid := slices.Clone(refs)
		invalid[2].Quote = q
		if peerVerdict(invalid) != "" {
			t.Error("不得拿历史或假设性对端补证", q)
		}
	}
	owner := AuditConclusion{ID: "subcheck:owner", RuleIDs: []string{"business_description"}, CheckKey: interconnectionConsistencyField, ScopeKey: "a", Evidence: refs, Conclusion: "pending", Reason: peerVerdict(refs)}
	extra := owner
	extra.ID, extra.ScopeKey, extra.Evidence = "issue:duplicate", "b", slices.Clone(refs[:2])
	extra.Evidence[1].Quote = "该系统独立运行，通过专网与采购平台数据库互联，交换订单。"
	extra.Reason = "模型提示（待人工核对）：与本单位其他系统连接（订单平台），报告通过专网与采购平台数据库互联，无法确认是否为同一系统。"
	for _, separate := range []bool{false, true} {
		candidate := extra
		if separate {
			candidate.Reason += "另有一处系统部署矛盾。"
		}
		prior := []AuditConclusion{owner, candidate}
		result := consolidatePeerReviews(slices.Clone(prior))
		if (len(result) == 2) != separate {
			t.Errorf("错误去重 %v", separate)
		}
		if !separate && len(result[0].Evidence) != len(refs) {
			t.Error("重复长引文冲掉主卡位置")
		}
		cov := Coverage{Conclusions: result[:1]}
		cov.ComparePreviousConclusions(prior)
		if (len(cov.ConclusionDiff.Unverified) != 0) != separate || len(cov.FixedConclusions) != 0 {
			t.Errorf("重审误计 %v", separate)
		}
	}
}
