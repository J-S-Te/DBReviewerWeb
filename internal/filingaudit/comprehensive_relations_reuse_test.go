package filingaudit

import (
	"encoding/json"
	"testing"
)

// TestRelationReuseScope 用途 复现后果被误引为前因，只有同一业务因果链的有效回执可以补证。
// 参数 t 为原文验收及错误隔离测试上下文。
// 返回值 无。
func TestRelationReuseScope(t *testing.T) {
	const scope = "业务信息包括：处方记录、药品目录、检验报告（项目、时间）"
	const result = "处方记录被修改导致处方开具错误"
	const reported = "如果数据遭到破坏，公众利益将受损"
	interest := reviewRelation{"business_interest", "受损程度", "R07", "R08"}
	for _, tc := range []struct {
		label, effect, verdict, expected string
	}{
		{"同句", result, "consistent", "checked"},
		{"同一文件不同定级对象", result, "different_scope", ""},
		{"窗口裁剪", result, "truncated", ""},
		{"列举范围内另一具体后果", "药品目录、检验报告，如果被篡改将导致业务办理受阻", "consistent", "checked"},
		{"同段另一事项", "基金清单，如果被篡改将导致支付受阻", "consistent", ""},
		{"仅部分同名", "药品目录、无关信息，如果被篡改将导致支付受阻", "consistent", ""},
		{"前因未通过", result, "uncertain", ""},
		{"拒绝重复回执", result, "duplicate", ""},
		{"拒绝伪造引文", result, "fabricated", ""},
		{"不覆盖存疑结论", result, "unsupported", "pending"},
	} {
		w := relationWindow{Pairs: []reviewRelation{interest, businessConsequence}, Sources: []relationSource{
			{"s", "R06", scope, Evidence{AttachmentID: "r", Location: "第 1 段"}},
			{"e", "R08", reported + "。" + result + "。" + tc.effect, Evidence{AttachmentID: "r", Location: "第 2 段"}},
			{"a", "R07", "所侵害的客体是公共利益", Evidence{AttachmentID: "r", Location: "第 3 段"}},
			{"b", "R08", "对公共利益造成一般损害", Evidence{AttachmentID: "r", Location: "第 4 段"}},
		}}
		impact := relationReceipt{
			Key: businessConsequence.Key, Result: "consistent", Basis: "impact",
			Left: aiCitation{"s", scope}, Right: aiCitation{"e", result},
		}
		claim := relationReceipt{
			Key: interest.Key, Result: "consistent", Basis: "interest",
			Left: aiCitation{"a", w.Sources[2].Text}, Right: aiCitation{"b", w.Sources[3].Text},
			Scope: aiCitation{"e", reported}, Effect: aiCitation{"e", tc.effect},
		}
		var reviews []relationReceipt
		switch tc.verdict {
		case "different_scope":
			w.Sources[0].ref.ScopeID = "another"
		case "truncated":
			w.incomplete = map[string]bool{businessConsequence.Key: true}
		case "duplicate":
			reviews = append(reviews, impact)
		case "fabricated":
			claim.Scope.Quote = "不存在的内容"
		case "uncertain":
			impact.Result = tc.verdict
		case "unsupported":
			claim.Result = tc.verdict
		}
		raw, err := json.Marshal(map[string][]relationReceipt{"reviews": append(reviews, claim, impact)})
		if err != nil {
			t.Fatal(err)
		}
		var out ComprehensiveReview
		w.verify("o", raw, &out)
		got := ""
		for _, item := range out.Items {
			if item.Key != interest.Key {
				continue
			}
			got = item.Status
			if len(item.Evidence) != 4 || item.Evidence[0].Quote != scope || item.Evidence[1].Quote != tc.effect {
				t.Errorf("%s 前因后果错误 %+v", tc.label, item)
			}
		}
		if got != tc.expected || (got == "") != (len(out.Limitations) > 0) {
			t.Errorf("%s 核验得到 %q，预期 %q，限制 %v", tc.label, got, tc.expected, out.Limitations)
		}
	}
}

// TestRelationAudienceCorroboration 用途 防止把两种接入渠道直接判断为与两类服务人群冲突。
// 参数 t 为服务范围交叉验证测试环境。
// 返回值 无。
func TestRelationAudienceCorroboration(t *testing.T) {
	const perimeter = "网关以内属于本次定级范围"
	const audience = "为公众和内部工作人员提供服务"
	const access = "公网用户通过门户访问系统；专网用户通过内部入口登录系统"
	const service = "服务对象为单位内部人员和社会公众"
	pair := reviewRelation{"service_boundary", "服务对象", "R02", "R03"}
	reply, err := json.Marshal(map[string][]relationReceipt{"reviews": {{
		Key: pair.Key, Result: "scope_difference", Basis: "comparison",
		Left: aiCitation{"a", perimeter}, Right: aiCitation{"b", audience},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		choice, audience, exclusion, expected string
	}{
		{"√3两者均包括", service, "", "checked"},
		{"√1单位内部人员", service, "", "pending"},
		{"√3两者均包括（待确认）", service, "", "pending"},
		{"√3两者均包括", service, "该系统不向社会公众开放", "pending"},
		{"√3两者均包括", "服务对象为单位内部人员（不含社会公众）", "", "pending"},
		{"√3两者均包括", "服务对象为单位内部人员，社会公众除外", "", "pending"},
		{"√3两者均包括", service, "暂未允许公众接入", "pending"},
		{"√3两者均包括", service, "本系统仅供内部人员访问", "pending"},
		{"√3两者均包括", "服务对象为单位内部人员，不面向公众", "", "pending"},
		{"√3两者均包括", service, "本系统禁止公众通过互联网访问", "pending"},
	} {
		w := relationWindow{Pairs: []reviewRelation{pair}, Sources: []relationSource{
			{"a", "R02", perimeter + "。" + tc.exclusion, Evidence{AttachmentID: "r", Location: "第 1 段"}},
			{"b", "R03", audience, Evidence{AttachmentID: "r", Location: "第 2 段"}},
			{"c", "R02", access, Evidence{AttachmentID: "r", Location: "第 3 段"}},
			{"d", "R10", tc.audience, Evidence{AttachmentID: "r", Location: "第 4 段"}},
			{"e", "F02", tc.choice, Evidence{AttachmentID: "f", Location: "第 5 段"}},
		}}
		var out ComprehensiveReview
		w.verify("o", reply, &out)
		if len(out.Items) != 1 || out.Items[0].Status != tc.expected || len(out.Limitations) != 0 {
			t.Errorf("%+v 关系结论数 %d，未完原因 %v", tc, len(out.Items), out.Limitations)
			continue
		}
		refs := out.Items[0].Evidence
		if tc.expected == "checked" && (len(refs) < 3 || refs[2].Location != "第 4 段") {
			t.Errorf("未保留服务对象的实证 %+v", refs)
		}
	}
}
