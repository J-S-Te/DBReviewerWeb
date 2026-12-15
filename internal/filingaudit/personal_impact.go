package filingaudit

import (
	"regexp"
	"strings"
)

const personalImpactKey = "personal_impact_reason"

var (
	privacyRights        = regexp.MustCompile(`(?:公民|个人|自然人|用户|居民|患者|学生).{0,20}(?:权益|权利|隐私|财产安全|人身安全)`)
	privacyDeniesHarm    = regexp.MustCompile(`(?:不可能|不会|不对|未对|不造成|无任何|没有|不存在).{0,40}(?:损害|侵害|影响|危害)|无损害|不受(?:侵害|损害)`)
	privacyOnlySafeguard = regexp.MustCompile(`(?:加密|脱敏|去标识化|掩码|打码).{0,32}(?:因此|所以|故|从而|即可|可以|无需).{0,24}(?:不涉及|无需分析|不考虑|降[为至级]|定为|定级|无损害)`)
	privacyConsequence   = regexp.MustCompile(`冒用|冒名|盗用|冒领|诈骗|勒索|歧视|骚扰|非法转账|身份盗窃|名誉受损|财产损失|经济损失|人身伤害|隐私泄露|泄露隐私|人格尊严受损|权益受阻|就医受阻`)
)

// personalImpactConcern 用途 核对业务信息受损时的个人权益论证，对措施替代理由和否定损害优先提示。
// 参数 doc 为定级报告，sections 为其原件章节索引，sensitive 表示是否有敏感字段。
// 返回值 需要复核的具体理由和论证出处，已有具体后果时不因一般损害单独提醒。
func personalImpactConcern(doc Document, sections []string, sensitive bool) (string, Evidence) {
	var degree Evidence
	explained := false
	for i, section := range sections {
		if section != "R07" && section != "R08" && section != "R09" {
			continue
		}
		line := doc.Lines[i]
		if line.Matrix != nil || semanticReportHeading(line.Text) != "" {
			continue
		}
		for _, raw := range splitDataList(maskPersonalData(line.Text), "。；;\n") {
			text := strings.TrimSpace(raw)
			if text == "" || privacyExample.MatchString(text) {
				continue
			}
			ref, ok := semanticOriginalAnchor(doc, doc.evidenceAt(line.Location, text))
			if !ok {
				continue
			}
			if privacyOnlySafeguard.MatchString(text) && !containsOne(text, []string{"未加密", "未经加密", "未脱敏", "未经脱敏"}) {
				return "报告用防护措施直接推导无需分析或保护等级，请核对原始信息泄露或被滥用的后果及定级依据。", ref
			}
			for _, clause := range splitDataList(text, "，,") {
				if privacyRights.MatchString(clause) {
					if privacyDeniesHarm.MatchString(clause) {
						return "报告称个人权益不受损害，请核对信息泄露或被滥用对相关人员的影响及判断依据。", ref
					}
					if sensitive && strings.Contains(clause, "一般损害") {
						degree = ref
					}
				}
				if !privacyDeniesHarm.MatchString(clause) && (privacyConsequence.MatchString(clause) || relationEffect(clause)) {
					explained = true
				}
			}
		}
	}
	if !explained && degree.Location != "" {
		return "报告将个人权益损害判为一般，未能核实具体后果，请核对受影响人员、可能后果和损害程度的依据。", degree
	}
	return "", Evidence{}
}

// personalImpactReview 用途 仅在报告中有个人信息实据及可回查的论证疑点时生成一项建议。
// 参数 doc 为当前对象的定级报告，objectID 为其已确认的对象标识。
// 返回值 零或一项建议，不推算人数、不改变矩阵及最终等级。
func personalImpactReview(doc Document, objectID string) []ComprehensiveItem {
	sections := semanticSectionCodes(doc)
	var best personalFact
	for _, fact := range personalReportClauses(doc, sections) {
		if fact.class == 0 {
			continue
		}
		best = fact
		if best.class&personalSensitive != 0 {
			break
		}
	}
	if best.class == 0 {
		return nil
	}
	sensitive := best.class&personalSensitive != 0
	reason, claim := personalImpactConcern(doc, sections, sensitive)
	if reason == "" {
		return nil
	}
	title := "个人信息损害后果论证"
	if sensitive {
		title = "敏感" + title
	}
	return []ComprehensiveItem{{
		Domain: "privacy", ObjectID: objectID, Key: personalImpactKey, Subject: title,
		Status: "attention", Evidence: []Evidence{best.source, claim},
		Message: "报告列有“" + best.field + "”。" + reason,
	}}
}
