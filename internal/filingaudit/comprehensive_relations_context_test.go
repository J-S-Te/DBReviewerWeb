package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestRelationConsequenceOutcomes 用途 验证具体履职影响和纠纷可回引，条件、否定和笼统损害不能冒充后果。
// 参数 t 为跨章双边回执校验上下文。
// 返回值 无。
func TestRelationConsequenceOutcomes(t *testing.T) {
	const scope = "业务信息包含结算清单和交易记录"
	for _, tc := range []struct {
		text  string
		valid bool
	}{
		{"结算清单被修改或删除后，导致业务处理能力下降。", true},
		{"错误的结算清单可能引发合同纠纷。", true},
		{"交易记录被恶意修改后，可能造成不良影响。", false},
		{"交易记录被修改后，不会导致业务处理能力下降。", false},
		{"本次调整并未引发合同纠纷。", false},
		{"结算清单被修改后，不会导致业务流程中断。", false},
		{"漏录并不一定会导致服务质量下降。", false},
		{"系统用于解决合同纠纷和交易争议。", false},
		{"如果服务效率降低，可能会造成一般损害。", false},
	} {
		w := relationWindow{Pairs: []reviewRelation{businessConsequence}, Sources: []relationSource{
			{"a", "R06", scope, Evidence{AttachmentID: "r", Location: "第 1 段"}},
			{"b", "R08", tc.text, Evidence{AttachmentID: "r", Location: "第 2 段"}},
		}}
		reply, err := json.Marshal(map[string]any{"reviews": []relationReceipt{{
			Key: businessConsequence.Key, Result: "consistent", Basis: "impact",
			Left: aiCitation{"a", scope}, Right: aiCitation{"b", tc.text},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		var out ComprehensiveReview
		w.verify("o", reply, &out)
		if tc.valid {
			if len(out.Items) != 1 || out.Items[0].Status != "checked" || len(out.Items[0].Evidence) != 2 ||
				out.Items[0].Evidence[1].Quote != tc.text {
				t.Errorf("具体后果未回引 %q：%+v", tc.text, out)
			}
		} else if len(out.Items) != 0 || len(out.Limitations) != 1 {
			t.Errorf("没有具体后果 %q 不应通过：%+v", tc.text, out)
		}
	}
}

// TestRelationBoundaryContext 用途 验证边界与服务对象错引时只允许同报告当前用户接入原文支持待核。
// 参数 t 为同案材料归属、截断和双边定位测试上下文。
// 返回值 无。
func TestRelationBoundaryContext(t *testing.T) {
	const perimeter = "网关以内属于本次定级范围"
	const audience = "系统面向社会公众及本单位工作人员提供查询服务"
	const access = "外部用户通过公共入口，访问系统；内网用户通过专网登录平台"
	pair := reviewRelation{"service_boundary", "系统边界与服务对象", "R02", "R03"}
	reply, err := json.Marshal(map[string]any{"reviews": []relationReceipt{{
		Key: pair.Key, Result: "consistent", Basis: "comparison",
		Left: aiCitation{"a", perimeter}, Right: aiCitation{"b", audience},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body, scope         string
		incomplete, pending bool
	}{
		{access, "x", false, true},
		{access, "y", false, false},
		{access, "x", true, false},
		{"服务器通过内部网络访问数据库", "x", false, false},
		{"计划新增外部用户通过公共入口访问系统", "x", false, false},
		{"按计划，外部用户通过认证登录本平台", "x", false, false},
		{"外部用户通过内网访问系统后台", "x", false, false},
		{"运维人员通过运维网关登录管理平台", "x", false, false},
		{"外部用户通过公共入口访问其他系统", "x", false, false},
	} {
		w := relationWindow{Pairs: []reviewRelation{pair}, incomplete: map[string]bool{pair.Key: tc.incomplete},
			Sources: []relationSource{
				{"a", "R02", perimeter, Evidence{AttachmentID: "r", ScopeID: "x", Location: "第 3 段"}},
				{"b", "R03", audience, Evidence{AttachmentID: "r", ScopeID: "x", Location: "第 8 段"}},
				{"c", "R02", tc.body, Evidence{AttachmentID: "r", ScopeID: tc.scope, Location: "第 2 段"}},
			}}
		var out ComprehensiveReview
		w.verify("o", reply, &out)
		if !tc.pending {
			if len(out.Items) != 0 || len(out.Limitations) != 1 {
				t.Errorf("不应借用不完整或不相关依据：%+v %+v", tc, out)
			}
			continue
		}
		if len(out.Limitations) != 0 || len(out.Items) != 1 || out.Items[0].Status != "pending" {
			t.Errorf("直接用户接入与服务对象应保留待核，不能沿用原判 %+v", out)
			continue
		}
		refs := out.Items[0].Evidence
		if len(refs) != 2 || refs[0].Location != "第 2 段" || !strings.Contains(refs[0].Quote, "外部用户") ||
			!strings.Contains(refs[0].Quote, "内网用户") || refs[1].Quote != audience {
			t.Errorf("应保留两组接入角色和服务声明，实际 %+v", refs)
		}
	}
}

// TestRelationBoundaryRequiresRealAudience 用途 验证带服务对象标签的空白答案不能被接入信息补成业务证据。
// 参数 t 为占位正文和不同引用来源的回执校验上下文。
// 返回值 无。
func TestRelationBoundaryRequiresRealAudience(t *testing.T) {
	const placeholder = "服务对象为待确认"
	const perimeter = "网关以内属于本次定级范围"
	pair := reviewRelation{"service_boundary", "系统边界与服务对象", "R02", "R03"}
	w := relationWindow{Pairs: []reviewRelation{pair}, Sources: []relationSource{
		{"a", "R02", perimeter, Evidence{AttachmentID: "r", Location: "第 1 段"}},
		{"b", "R03", placeholder, Evidence{AttachmentID: "r", Location: "第 2 段"}},
		{"c", "R02", "内部用户通过专网登录系统", Evidence{AttachmentID: "r", Location: "第 3 段"}},
	}}
	reply, err := json.Marshal(map[string]any{"reviews": []relationReceipt{{
		Key: pair.Key, Result: "scope_difference", Left: aiCitation{"a", perimeter}, Right: aiCitation{"b", placeholder},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	var out ComprehensiveReview
	w.verify("o", reply, &out)
	if len(out.Items) != 0 || len(out.Limitations) != 1 {
		t.Errorf("服务对象占位仍生成了 %d 条核对结果", len(out.Items))
	}
}
