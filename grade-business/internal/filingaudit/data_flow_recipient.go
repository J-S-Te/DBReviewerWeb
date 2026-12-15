package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

// 仅识别同一分句中明确给出数据项、方向及实际接收方的表达，避免拼接两个独立事实。
var (
	recipientSender     = regexp.MustCompile("^(?:本|该)(?:系统|平台|定级对象|单位)")
	recipientAfterData  = regexp.MustCompile(`^(?:本系统|该系统|本平台|该平台|本单位|系统)?(?:已将|将|把)?([^，,；;。]{2,60}?)(?:将会|已|会|均)?(?:对外)?(?:提供|共享|发送|推送|传输)给(.+)$`)
	recipientBeforeData = regexp.MustCompile(`^(?:本系统|该系统|本平台|该平台|本单位|系统)?(?:已)?向(.+?)(?:提供|共享|发送|推送|传输)([^，,；;。]{2,60})$`)
	recipientExchange   = regexp.MustCompile(`^与(.+?)(?:进行|存在|发生|开展|有)(?:数据流转|数据共享|数据交换|数据交互)(?:情况)?$`)
)

// dataFlowRecipient 用途 从已定位的表六流出栏取得接收主体，不将来源单位误作流出方。
// 参数 ref 为原件中一个数据流转槽位。
// 返回值 已填写的接收方名称，未填写或声明内部归属时为空。
func dataFlowRecipient(ref Evidence) string {
	slot := dataFlowSlot.FindString(ref.Quote)
	if !strings.HasPrefix(slot, "数据流出单位") {
		return ""
	}
	party, _, _ := strings.Cut(strings.TrimPrefix(ref.Quote, slot), "可根据实际情况添加")
	party = strings.Trim(party, " _＿:：　（(")
	if !branchActualValue(party) || hasExplicitInternalFlowParty(party) {
		return ""
	}
	return party
}

// reportedRecipient 用途 识别已提供给指定主体的实填原句，区分具名系统与明确的独立数据处理者。
// 参数 sentence、party 为报告分句和表六流出单位，names 为同表的数据名称，single 标识唯一表六。
// 返回值 和该单位有流转关系的依据、可证明同一数据向其他处理者提供时的数据名。
func reportedRecipient(sentence, party string, names []string, single bool) (bool, string) {
	var matched bool
	for _, clause := range strings.FieldsFunc(sentence, func(r rune) bool { return r == '，' || r == ',' }) {
		clause = strings.TrimSpace(clause)
		var recipient, data string
		if m := recipientAfterData.FindStringSubmatch(clause); m != nil {
			data, recipient = m[1], m[2]
		} else if m := recipientBeforeData.FindStringSubmatch(clause); m != nil {
			recipient, data = m[1], m[2]
		} else if m := recipientExchange.FindStringSubmatch(clause); m != nil {
			recipient = m[1]
		} else {
			continue
		}
		sameData := slices.Contains(names, comparable(data))
		// 未限定数据项的整系统流转只可在唯一表六提示，禁止借此升级为明确缺陷。
		if !sameData && (!single || !slices.Contains([]string{"", "数据", "业务数据", "的业务数据", "所有数据", "全部数据"}, comparable(data))) {
			continue
		}
		for _, role := range []string{"其他数据处理者", "独立数据处理者", "外部数据处理者", "第三方数据处理者", ""} {
			target, ok := strings.CutPrefix(recipient, role)
			if !ok {
				continue
			}
			target = strings.TrimSpace(strings.TrimLeft(target, "：:"))
			if target != party && !(strings.HasPrefix(target, party+"的") && (strings.HasSuffix(target, "系统") || strings.HasSuffix(target, "平台"))) {
				continue
			}
			matched = true
			// 不从逗号前的第三方主体继承“本系统”身份。无明确主语时仅供核对。
			if role != "" && sameData && recipientSender.MatchString(clause) && !containsOne(sentence, []string{"将会", "拟", "可能", "如需", "例如", "假设", "若", "如果", "示例", "样例", "正在考虑", "可以", "尚未", "曾经", "原先"}) {
				return true, data
			}
			break
		}
	}
	return matched, ""
}

// namedDataFlowChecks 用途 对唯一匹配的报告和各张表六复用已解析的流出槽位及交互选项。
// 参数 object、clauses 为按申报对象归属的表格与报告实际分句。
// 返回值 与真实数据接收方相关的跨表回执；缺少同表唯一否定选项时不产生。
func namedDataFlowChecks(object filingBatchObject, clauses []batchReportClause) []AuditSubcheck {
	var result []AuditSubcheck
	for _, sheet := range object.sheets[6] {
		facts, unknown := filingDetailFactsFromRows(*sheet.doc, sheet.group.rows)
		external := facts[filingExternalInteractionField]
		if len(external) != 1 || len(unknown) == 0 {
			continue
		}
		choice, tail, ok := filingExternalInteractionParty(external[0].text)
		if !ok || choice != "无交互" || tail != "" {
			continue
		}
		denied, ok := carriedValueAnchor(*sheet.doc, external[0].source)
		if !ok {
			continue
		}
		input := carriedDataNameInput(*sheet.doc, sheet.group)
		for _, out := range unknown {
			party := dataFlowRecipient(out)
			original, ok := carriedValueAnchor(*sheet.doc, out)
			if party == "" || !ok {
				continue
			}
			if item, ok := recipientReceipt(object, sheet, clauses, party, input, original, denied); ok {
				result = append(result, item)
			}
		}
	}
	return result
}

// recipientReceipt 用途 保留同一接收方的报告及表六证据，严格限制可直接定性的流向。
// 参数 object、sheet、clauses 为归属对象、物理表及其报告原句，party 是流出方，input、out、denied 是数据名称、流出和无交互原文。
// 返回值 证据充分的矛盾或带具体接收方的待核，以及是否有可定位的双方原话。
func recipientReceipt(object filingBatchObject, sheet filingTableSheet, clauses []batchReportClause, party string, input filingBranchInput, out, denied Evidence) (AuditSubcheck, bool) {
	refs := []Evidence{out, denied}
	names := carriedDataNames(input.text)
	message := "表六 10 已填流出单位“" + party + "”，报告也记载与该单位的数据流转，但表六 11 勾选无交互。请核实该单位是否为其他数据处理者，并核对交互方式。"
	status := "insufficient_evidence"
	for _, clause := range clauses {
		if clause.section != "R03" && clause.section != "R04" || !strings.Contains(clause.ref.Quote, party) {
			continue
		}
		matched, data := reportedRecipient(clause.ref.Quote, party, names, len(object.sheets[6]) == 1)
		if !matched {
			continue
		}
		ref, ok := semanticOriginalAnchor(object.reports[0], clause.ref)
		if !ok || !separateMaterialSources(ref, out) {
			continue
		}
		refs = appendUniqueEvidence(refs, ref)
		if data == "" || !input.known || len(input.evidence) != 1 {
			continue
		}
		name, ok := carriedValueAnchor(*sheet.doc, input.evidence[0])
		if !ok || !strings.Contains(name.Quote, data) {
			continue
		}
		refs = []Evidence{out, denied, ref, name}
		status = "issue_found"
		message = "报告明确向其他数据处理者“" + party + "”提供“" + data + "”，表六 10 已填该流出单位，但 11 勾选无交互，与报告不一致。"
		break
	}
	if len(refs) == 2 {
		return AuditSubcheck{}, false
	}
	check := batchCrossReceipt(object, carriedDataRuleID, crossDataFlowKey, "表六流出单位与报告数据交互", message, status, refs)
	check.ScopeKey = fieldSubcheckScope(*sheet.doc, sheet.group.first)
	check.target = out
	return check, true
}

// consolidateDataFlowCards 用途 将同一物理流出槽位的归属待核归入有双边证据的流转卡。
// 参数 cards 是已按检查点去重的发布候选。
// 返回值 保留跨材料结论级别、对应出处及其他方向独立待核的卡片。
func consolidateDataFlowCards(cards []AuditConclusion) []AuditConclusion {
	var absorbed map[int]bool
	for i := range cards {
		cross := &cards[i]
		if cross.CheckKey != crossDataFlowKey || cross.CarriedOver || (cross.Conclusion != "pending" && cross.Conclusion != "defect") {
			continue
		}
		for j := range cards {
			field := &cards[j]
			if field.CheckKey != filingInternalFlowField || field.Conclusion != "pending" || field.CarriedOver || field.ScopeKey == "" || field.ScopeKey != cross.ScopeKey || field.owner != cross.owner || field.owner == ambiguousObjectOwner {
				continue
			}
			matched, other := false, false
			for _, ref := range field.Evidence {
				slot := dataFlowSlot.FindString(ref.Quote)
				if slot == "" || !branchActualValue(strings.Trim(strings.TrimPrefix(ref.Quote, slot), " _＿:：　")) {
					continue
				}
				if dataFlowRecipient(ref) != "" && slices.ContainsFunc(cross.Evidence, func(e Evidence) bool {
					return typedIssueAnchor(e) == typedIssueAnchor(ref) && strings.Join(strings.Fields(e.Quote), " ") == strings.Join(strings.Fields(ref.Quote), " ")
				}) {
					matched = true
				} else {
					other = true
				}
			}
			if matched && !other {
				cross.preferredEvidence = slices.Clone(cross.Evidence)
				mergeConclusionSources(cross, *field)
				cross.Sources = appendUniqueStrings(cross.Sources, field.Sources...)
				if absorbed == nil {
					absorbed = make(map[int]bool)
				}
				absorbed[j] = true
			}
		}
	}
	if len(absorbed) == 0 {
		return cards
	}
	result := cards[:0]
	for i, card := range cards {
		if !absorbed[i] {
			result = append(result, card)
		}
	}
	return result
}
