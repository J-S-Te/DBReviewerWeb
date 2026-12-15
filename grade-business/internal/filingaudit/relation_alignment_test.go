package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestRelationRoleAlignment 用途 检查同窗同分项的后果只能用于补证和待核，不能把错引的程度判成通过。
// 参数 t 为关系回执回归上下文。
// 返回值 无。
func TestRelationRoleAlignment(t *testing.T) {
	scope := aiCitation{"a", "系统面向全市企业提供申报服务"}
	subject := aiCitation{"b", "侵害客体为社会秩序和公众利益"}
	effect := aiCitation{"b", "中断导致申报办理停滞"}
	degree := aiCitation{"c", "对社会秩序造成一般损害"}
	for _, mode := range []string{"完整", "同句", "截断", "其他报告", "错引", "重复", "不同范围", "缺项", "否定"} {
		boundary := "。"
		if mode == "同句" {
			boundary = "，"
		}
		if mode == "否定" {
			effect.Quote = "不会导致申报办理停滞"
		}
		left := aiCitation{"b", subject.Quote + boundary + effect.Quote}
		w := relationWindow{Pairs: []reviewRelation{reviewRelations[3], serviceConsequence}}
		for i, c := range []aiCitation{scope, left, degree} {
			ref := Evidence{Location: c.SourceID, AttachmentID: "A"}
			if mode == "其他报告" && i == 1 {
				ref.AttachmentID = "B"
			}
			w.Sources = append(w.Sources, relationSource{c.SourceID, []string{"R10", "R11", "R12"}[i], c.Quote, ref})
		}
		r := relationReceipt{Key: serviceConsequence.Key, Result: "consistent", Basis: "impact", Left: scope, Right: degree}
		s := relationReceipt{Key: "service_interest", Result: "consistent", Basis: "interest", Scope: scope, Effect: effect, Left: left, Right: degree}
		rows := []relationReceipt{s, r}
		switch mode {
		case "截断":
			w.incomplete = map[string]bool{s.Key: true}
		case "错引":
			rows[1].Right.Quote = "对公民权益造成一般损害"
		case "重复":
			rows = append(rows, s)
		case "不同范围":
			w.Sources = append(w.Sources, relationSource{"d", "R10", "系统面向居民提供查询服务", Evidence{AttachmentID: "A", Location: "d"}})
			rows[0].Scope = aiCitation{"d", "系统面向居民提供查询服务"}
		case "缺项":
			rows = rows[1:]
		}
		raw, err := json.Marshal(map[string][]relationReceipt{"reviews": rows})
		if err != nil {
			t.Fatal(err)
		}
		var out ComprehensiveReview
		w.verify("object", raw, &out)
		if mode != "完整" {
			if slices.ContainsFunc(out.Items, func(i ComprehensiveItem) bool { return i.Key == r.Key }) {
				t.Errorf("%s 错误补证", mode)
			}
			continue
		}
		if len(out.Items) != 2 || len(out.Limitations) != 0 {
			t.Errorf("复核结果 %d %v", len(out.Items), out.Limitations)
			continue
		}
		if item := out.Items[0]; item.Status != "pending" || len(item.Evidence) != 2 || item.Evidence[1].Quote != effect.Quote {
			t.Errorf("后果不能自动通过或沿用程度 %v", item)
		}
		if item := out.Items[1]; item.Status != "checked" || len(item.Evidence) != 4 || strings.Contains(item.Evidence[2].Quote, effect.Quote) {
			t.Errorf("同段不同句应分别核验 %v", item)
		}
	}
}
