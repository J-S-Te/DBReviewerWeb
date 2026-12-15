package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestAccessRouteInSeparateParagraph 用途 保证人员访问路径可跨段回查，系统互联、运维及其他报告不能替代用户入口。
// 参数 t 为不同访问句式、否定、截断和跨材料的测试上下文。
// 返回值 无。
func TestAccessRouteInSeparateParagraph(t *testing.T) {
	pair := reviewRelation{"service_boundary", "系统边界与服务对象", "R02", "R03"}
	const left = "网关以内属于本次定级范围。"
	const db = "通过行业专网与采购平台数据库互联，调取业务记录。"
	const staff = "本应用主要服务于学校和教育部门工作人员。"
	raw, err := json.Marshal(map[string]any{"reviews": []relationReceipt{
		{Key: pair.Key, Result: "scope_difference", Basis: "comparison", Left: aiCitation{"b", left}, Right: aiCitation{"c", db}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ route, doc, want string }{
		{"业务部署在云上，用户通过业务终端，经由内部交换机进行系统访问，再访问专网。", "r", "用户通过业务终端"},
		{"内部用户使用统一门户登录本系统。", "r", "内部用户使用统一门户"},
		{"员工通过办公网访问平台。", "r", "员工通过办公网"},
		{"用户通过终端访问系统数据库。", "r", ""},
		{"不允许用户通过终端访问本系统。", "r", ""},
		{"运维人员通过后台登录本系统。", "r", ""},
		{"计划升级后，用户通过终端访问系统。", "r", ""},
		{"用户通过业务终端访问本系统。", "other", ""},
	} {
		w := relationWindow{Pairs: []reviewRelation{pair}, Sources: []relationSource{
			{"a", "R02", tc.route, Evidence{AttachmentID: tc.doc, Location: "第 2 段"}},
			{"b", "R02", left, Evidence{AttachmentID: "r", Location: "第 9 段"}},
			{"c", "R03", db, Evidence{AttachmentID: "r", Location: "第 15 段"}},
			{"d", "R10", staff, Evidence{AttachmentID: "r", Location: "第 27 段"}},
		}}
		var out ComprehensiveReview
		w.verify("o", raw, &out)
		if len(out.Items) != 1 || len(out.Limitations) > 0 {
			t.Errorf("未能核验服务范围 %s", tc.route)
			continue
		}
		row := out.Items[0]
		head, _, _ := strings.Cut(row.Message, "。")
		if row.Status != "pending" || !row.reviewable(row.Evidence) || strings.Contains(head, "请核") || strings.Contains(head, "三处引文未说明") {
			t.Error("范围待核应明确口径，不把数据库访问当成人员入口", head)
		}
		if tc.want == "" {
			if len(row.Evidence) != 3 || !strings.Contains(head, "数据库") {
				t.Error("不相关路径被采信", tc.route, head)
			}
			continue
		}
		if len(row.Evidence) != 4 || !strings.Contains(head, tc.want) || !strings.Contains(head, "工作人员") || !strings.Contains(head, "范围") {
			t.Error("未说明实际路径与服务范围差异", tc.route, head)
			continue
		}
		if strings.HasPrefix(tc.want, "用户通过") && !strings.Contains(head, "未注明用户身份") {
			t.Error("没有明确指出未限定人群", head)
		}
		refs := slices.Clone(row.Evidence)
		if refs[0].Location != "第 2 段" || !strings.Contains(tc.route, refs[0].Quote) || refs[3].Quote != left {
			t.Error("遗漏定位或边界", refs)
		}
		refs[0].Quote = "系统通过专网查询数据库"
		if row.reviewable(refs) {
			t.Error("无人员访问证据仍发布")
		}
	}
}
