package precheck

import (
	"slices"
	"strings"

	"grade-business/internal/filingcontract"
)

// ReviewConclusions 用途 给历史批次的技术缺口补齐去向，保留原始存档和完整性校验输入。
// 参数 c 为已读取的整批覆盖记录。
// 返回值 结论副本，未匹配的业务待核和验源驳回沿用原分类。
func ReviewConclusions(c *filingcontract.Coverage) []filingcontract.AuditConclusion {
	type source struct{ attachment, file, scope, reason string }
	pdfs := make(map[string]bool)
	for _, p := range c.PDFParses {
		if p.Status != "rejected" {
			pdfs[p.AttachmentID] = true
		}
	}
	gaps := make(map[source]bool)
	for _, g := range c.Gaps {
		if g.ReviewKind != "technical" || g.SubcheckKey != "" || g.Reason == "" {
			continue
		}
		// 同一 ZIP 共用附件号，旧回执中的验源驳回也可能被标成技术缺口。
		pdf := pdfs[g.AttachmentID] && strings.HasSuffix(strings.ToLower(g.FileName), ".pdf") &&
			g.Kind != filingcontract.GapKindUnreadable
		batch := g.AttachmentID == "" && g.FileName == "" && g.ScopeID == "" &&
			(g.Kind == filingcontract.GapKindExecutionFailed || g.Kind == filingcontract.GapKindModelIncomplete ||
				g.Kind == filingcontract.GapKindBudgetSkipped)
		if pdf || batch {
			gaps[source{g.AttachmentID, g.FileName, g.ScopeID, g.Reason}] = true
		}
	}
	cards := slices.Clone(c.Conclusions)
	for i := range cards {
		card := &cards[i]
		// 旧版无检查点的缺口曾被默认为材料待核，不能靠“未执行”等关键词猜测。
		if card.Conclusion != "pending" || card.CheckKey != "" || card.ScopeKey != "" ||
			!slices.Contains(card.Sources, "覆盖缺口") || card.ReviewKind == "external" {
			continue
		}
		match := len(card.Evidence) == 0 && gaps[source{reason: card.Reason}]
		for _, ref := range card.Evidence {
			match = gaps[source{ref.AttachmentID, ref.FileName, ref.ScopeID, card.Reason}]
			if !match || ref.Quote != "" {
				match = false
				break
			}
		}
		if match {
			card.ReviewKind = "technical"
			card.ReviewCategory = ""
		}
	}
	return cards
}
