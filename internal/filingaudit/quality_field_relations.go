package filingaudit

import (
	"slices"
	"strings"
)

// attachFieldAdvisory 用途 将有唯一处置对象的语义提醒附到对应字段，保留原始回执。
// 参数 cards 为字段卡，note 为质量提醒，checks 为同批字段核验，roles 标识原件角色。
// 返回值 已并入唯一一张字段卡时为真，历史回执、独立冲突及多义关联保持原样。
func attachFieldAdvisory(cards []AuditConclusion, note AuditConclusion, checks []AuditSubcheck, roles evidenceMaterialKinds) bool {
	if note.Conclusion != "attention" || !note.qualityFactConflict || note.CarriedOver ||
		note.owner == ambiguousObjectOwner || len(note.Evidence) != 2 {
		return false
	}
	var target *AuditConclusion
	var detail string
	for i := range cards {
		field := &cards[i]
		if field.owner != note.owner || field.Quality ||
			(field.CheckKey != filingInternalFlowField && field.CheckKey != filingFormBranchPrefix+"personal_selection") {
			continue
		}
		reason := fieldAdvisoryReason(*field, note.Evidence, checks, roles)
		if reason == "" {
			continue
		}
		if target != nil {
			return false
		}
		target, detail = field, reason
	}
	if target == nil {
		return false
	}
	target.Reason = detail
	// 仅跨材料同段中的两处独立原话需要并存；流转字段仍按物理格收口。
	note.qualityFactConflict = target.CheckKey != filingInternalFlowField
	mergeConclusionSources(target, note)
	target.Sources = appendUniqueStrings(target.Sources, note.Sources...)
	return true
}

// fieldAdvisoryReason 用途 合并实填值和否定范围都能对应的疑点，保留同表的条件性填写提示。
// 参数 field 是字段结论，refs 是质量复核的两处引文，checks 是字段回执，roles 为材料映射。
// 返回值 一个处置动作可同时解决的说明，不具备共同依据时返回空。
func fieldAdvisoryReason(field AuditConclusion, refs []Evidence, checks []AuditSubcheck, roles evidenceMaterialKinds) string {
	a, b := refs[0], refs[1]
	if !a.HasDirectQuote() || !b.HasDirectQuote() || !hasPhysicalReviewLocation(a) || !hasPhysicalReviewLocation(b) ||
		a.materialKey() != b.materialKey() {
		return ""
	}
	switch field.CheckKey {
	case filingFormBranchPrefix + "personal_selection":
		if field.owner == "" || field.owner == "GLOBAL" || field.Conclusion != "defect" || roles[redactEvidence(a).materialKey()] != report || a.Location != b.Location {
			return ""
		}
		if comparable(a.Quote) == "不涉及个人信息" {
			a, b = b, a
		}
		if comparable(b.Quote) != "不涉及个人信息" || personalIdentifier(a.Quote) == "" {
			return ""
		}
		var listed, denied bool
		for _, ref := range field.Evidence {
			if roles[redactEvidence(ref).materialKey()] != form {
				continue
			}
			listed = listed || slices.Contains(splitDataList(ref.Quote, "、"), a.Quote)
			denied = denied || selectedFilingConditionOption(ref.Quote, "不涉及") != ""
		}
		if listed && denied {
			message := "表六和定级报告均列有“" + a.Quote + "”，但均声明不涉及个人信息，请核对数据清单和涉及情况。"
			if strings.HasSuffix(field.Reason, personalCountGuidance) {
				message += personalCountGuidance
			}
			return message
		}
	case filingInternalFlowField:
		if field.Conclusion != "pending" || field.ScopeKey == "" || roles[redactEvidence(a).materialKey()] != form {
			return ""
		}
		if selectedFilingConditionOption(a.Quote, "无交互") != "" {
			a, b = b, a
		}
		if !dataFlowSlot.MatchString(a.Quote) || selectedFilingConditionOption(b.Quote, "无交互") == "" ||
			!sameFieldQuote(field.Evidence, a) {
			return ""
		}
		for _, check := range checks {
			if check.Key == filingExternalInteractionField && check.Status == "checked" &&
				check.ScopeKey == field.ScopeKey && sameFieldQuote(check.Evidence, b) {
				return "表六 10 已填流转单位，11 勾选无交互。请核实流转单位是否属于本单位内部，若为其他数据处理者，再核对第 11 项。"
			}
		}
	}
	return ""
}

// sameFieldQuote 用途 避免将同页或同格中其他事项的提醒归入当前字段。
// 参数 refs 为字段实填依据，quote 为模型已定位的短引。
// 返回值 同一物理位置且存在完整短引时为真。
func sameFieldQuote(refs []Evidence, quote Evidence) bool {
	return slices.ContainsFunc(refs, func(ref Evidence) bool {
		sameParagraph := ref.materialKey() == quote.materialKey() && originalWordParagraph.MatchString(ref.Location) && ref.Location == quote.Location
		return (sameParagraph || sameConclusionEvidencePosition(ref, quote)) && strings.Contains(ref.Quote, quote.Quote)
	})
}
