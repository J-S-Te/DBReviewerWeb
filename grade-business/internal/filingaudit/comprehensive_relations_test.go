package filingaudit

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestComprehensiveRelations 用途 验证跨节复核只接受同对象的双边实引，且沿用原有预算与脱敏。
// 参数 t 为本地回环模型测试上下文。
// 返回值 无。
func TestComprehensiveRelations(t *testing.T) {
	reportDoc := Document{Kind: report, AttachmentID: "r", FileName: "申报.docx", Lines: wordLines([]string{
		"R03 承载业务情况", "只提供内部考勤服务，电话13812345678。", "R04 承载数据情况", "承载外部用户交易记录。",
	})}
	object := semanticObject{id: "scope", documents: []Document{reportDoc}}
	for _, scenario := range []string{"valid", "fabricated", "same", "budget", "ambiguous", "duplicate", "missing", "checked"} {
		t.Run(scenario, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				if scenario == "budget" || scenario == "ambiguous" || strings.Contains(string(body), "13812345678") {
					t.Error("授权、对象边界或脱敏失效")
				}
				var req struct{ Messages []struct{ Content string } }
				if json.Unmarshal(body, &req) != nil || len(req.Messages) != 2 {
					t.Error("请求结构错误")
					return
				}
				if !strings.Contains(strings.ToLower(req.Messages[0].Content), "json") {
					t.Error("启用 JSON 输出时必须在提示中明确 JSON 契约")
				}
				var payload struct {
					Sources []struct{ SourceID, Text string }
					Pairs   []struct{ Key string }
				}
				if json.Unmarshal([]byte(req.Messages[1].Content), &payload) != nil || len(payload.Sources) != 2 || len(payload.Pairs) != 1 {
					t.Error("应只复核有实填证据的关系")
					return
				}
				first, second := payload.Sources[0], payload.Sources[1]
				if strings.Contains(first.Text, "交易记录") {
					first, second = second, first
				}
				left, right := aiCitation{first.SourceID, "只提供内部考勤服务"}, aiCitation{second.SourceID, "承载外部用户交易记录"}
				switch scenario {
				case "fabricated":
					right.Quote = "并不存在的记录"
				case "same":
					right = left
				}
				status := "scope_difference"
				if scenario == "checked" {
					status = "consistent"
				}
				item := map[string]any{"key": payload.Pairs[0].Key, "left": left, "right": right, "result": status}
				list := []any{item}
				if scenario == "duplicate" {
					list = append(list, item)
				}
				if scenario == "missing" {
					list = nil
				}
				output, _ := json.Marshal(map[string]any{"reviews": list})
				json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": string(output)}}}})
			}))
			defer server.Close()
			client := newDeepSeek(defaultDeepSeekConfig(), "fixture")
			client.endpoint = server.URL
			ctx := WithModelRequestGate(t.Context(), func(context.Context, int64) error {
				if scenario == "budget" {
					return ErrModelCallBudget
				}
				return nil
			})
			obj := object
			obj.unresolved = scenario == "ambiguous"
			out := ComprehensiveReview{}
			client.reviewRelations(ctx, []semanticObject{obj}, &out, nil)
			if scenario == "valid" || scenario == "checked" {
				if len(out.Items) != 1 || len(out.Items[0].Evidence) != 2 || out.Items[0].ObjectID != "scope" || (out.Items[0].Status == "checked") != (scenario == "checked") || out.Items[0].Status == "defect" {
					t.Fatalf("复核结果错误 %+v", out)
				}
			} else if len(out.Limitations) == 0 || len(out.Items) != 0 {
				t.Fatalf("无效关系未隔离 %+v", out)
			}
		})
	}
}

// TestComprehensiveSinglePublication 用途 逐类复核与本地分级裁决共用同一条双边冲突。
// 参数 t 为同对象的表六及报告测试上下文。
// 返回值 无。
func TestComprehensiveSinglePublication(t *testing.T) {
	docs := []Document{
		carriedGradeFormFixture(t, "档案系统", "档案数据", "√1 一般数据 □2 重要及以上数据", "第三级"),
		carriedGradeReportFixture("档案数据属于重要数据。", "第三级"),
	}
	detail, extra := PlanComprehensive(docs, BatchResult{})
	if len(localCarriedGradeConflicts(docs)) != 1 || len(detail.Items) == 0 || detail.Items[0].Status != "defect" || len(extra) != 0 {
		t.Fatalf("本地已裁决的同一项不应追加子项，新增 %d 条", len(extra))
	}
}

// TestRelationEvidenceAlternatives 用途 验证缺少默认章节时仍能送审并展示实际取证章节。
// 参数 t 为跨章正文与回执校验的测试上下文。
// 返回值 无。
func TestRelationEvidenceAlternatives(t *testing.T) {
	client := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	for _, tc := range []struct{ key, left, right, scope, effect string }{
		{"service_consequence", "R03", "R11", "系统面向全市办事群众提供查询服务。", "服务中断导致群众无法查询办理进度。"},
		{"business_consequence", "R06", "R07", "业务信息包含受理记录。", "受理记录丢失导致无法核实已办事项。"},
	} {
		doc := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx", Lines: wordLines([]string{
			tc.left + " 实填情况", tc.scope, tc.right + " 影响说明", tc.effect,
		})}
		obj := semanticObject{id: "a", documents: []Document{doc}}
		windows := client.relationWindows(obj, &ComprehensiveReview{}, nil)
		if len(windows) != 1 || len(windows[0].Pairs) != 1 || len(windows[0].Sources) != 2 {
			t.Errorf("%s 未按可用事实组装双边取证范围：%+v", tc.key, windows)
			continue
		}
		window := windows[0]
		reply, err := json.Marshal(map[string]any{"reviews": []any{map[string]any{
			"key": tc.key, "result": "consistent", "left": aiCitation{window.Sources[0].SourceID, tc.scope},
			"right": aiCitation{window.Sources[1].SourceID, tc.effect},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		var out ComprehensiveReview
		window.verify(obj.id, reply, &out)
		if len(out.Items) != 1 || out.Items[0].Status != "checked" ||
			!strings.Contains(out.Items[0].Message, tc.left+"「"+tc.scope) ||
			!strings.Contains(out.Items[0].Message, tc.right+"「"+tc.effect) {
			t.Errorf("%s 复核未保留实际章节：%+v", tc.key, out)
		}
	}
}

// TestRelationEvidenceRoleIsolation 用途 防止借用相邻章节的其他事实、错误损害程度或伪引文。
// 参数 t 为模型回包和公开限制原因的测试上下文。
// 返回值 无。
func TestRelationEvidenceRoleIsolation(t *testing.T) {
	for _, tc := range []struct{ key, left, right, scope, effect, reason string }{
		{"service_consequence", "R10", "R11", "服务对象为馆内人员", "中断导致无法办理借阅手续", ""},
		{"service_consequence", "R03", "R11", "服务对象为全校师生", "中断导致无法办理借阅手续", ""},
		{"service_consequence", "R03", "R11", "服务对象为全校师生", "服务中断导致业务流程混乱", ""},
		{"service_consequence", "R03", "R11", "服务对象：待确认", "服务中断导致无法办理借阅手续", "服务对象"},
		{"service_consequence", "R03", "R11", "主要功能为用户管理", "中断导致无法办理借阅手续", "服务对象"},
		{"service_consequence", "R10", "R11", "服务对象为馆内人员", "服务中断将造成一般损害", "具体后果"},
		{"service_consequence", "R10", "R12", "服务对象为馆内人员", "系统服务发生中断将造成严重损害", "具体后果"},
		{"business_consequence", "R06", "R08", "业务信息包括付款记录", "业务信息被篡改时会造成严重损害", "具体后果"},
		{"service_consequence", "R03", "R11", "系统包含借阅模块", "中断导致无法办理借阅手续", "服务对象"},
		{"service_consequence", "R10", "R11", "服务对象为馆内人员", "所侵害的客体为公共利益", "具体后果"},
		{"service_consequence", "R10", "R07", "服务对象为馆内人员", "中断导致无法办理借阅手续", "R07"},
		{"service_interest", "R11", "R11", "所侵害的客体为公共利益", "中断导致无法借阅，造成严重损害", "R12"},
		{"business_interest", "R07", "R07", "所侵害的客体为公共利益", "丢失导致无法借阅，造成严重损害", "R08"},
	} {
		w := relationWindow{Sources: []relationSource{
			{"a", tc.left, tc.scope, Evidence{AttachmentID: "r", Location: "第 1 段"}},
			{"b", tc.right, tc.effect, Evidence{AttachmentID: "r", Location: "第 2 段"}},
		}}
		for _, pair := range reviewRelations {
			if pair.Key == tc.key {
				w.Pairs = append(w.Pairs, pair)
			}
		}
		raw, err := json.Marshal(map[string]any{"reviews": []any{map[string]any{
			"key": tc.key, "result": "unsupported", "left": aiCitation{"a", tc.scope}, "right": aiCitation{"b", tc.effect},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		var out ComprehensiveReview
		w.verify("a", raw, &out)
		if tc.reason == "" {
			if len(out.Items) != 1 || out.Items[0].Status != "pending" || !strings.Contains(out.Items[0].Message, "R11「") {
				t.Errorf("同一窗口中的有效跨章后果未保留：%+v", out)
			}
		} else if len(out.Items) != 0 || len(out.Limitations) != 1 || !strings.Contains(out.Limitations[0], tc.reason) {
			t.Errorf("%+v 未隔离或未解释具体原因：%+v", tc, out)
		}
	}
}

// TestRelationProgressIncludesMissingPairs 用途 验证缺少章节不能被忽略或计为通过。
// 参数 t 为合成报告测试上下文。
// 返回值 无，计划量和未完成量无法对账时失败。
func TestRelationProgressIncludesMissingPairs(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "r", Lines: wordLines([]string{"R03 承载业务情况", "提供预约服务。"})}
	out := &ComprehensiveReview{}
	client := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	client.relationWindows(semanticObject{id: "a", documents: []Document{doc}}, out, nil)
	saved, _ := PlanComprehensive(nil, BatchResult{Relations: out})
	wire, err := json.Marshal(saved)
	var result struct{ RelationTotal int }
	if err != nil || json.Unmarshal(wire, &result) != nil || result.RelationTotal != len(reviewRelations) || len(out.Items) != 0 {
		t.Fatalf("未保留缺少证据的关系计划数 %d", result.RelationTotal)
	}
}

// TestRelationCausalRecord 用途 验证因果链必须引用本分项实际后果，不采信孤立程度词或跨项补证。
// 参数 t 为同报告多章节取证的测试上下文。
// 返回值 无。
func TestRelationCausalRecord(t *testing.T) {
	w := relationWindow{}
	for _, pair := range reviewRelations {
		if pair.Key == "service_interest" || pair.Key == "service_consequence" {
			w.Pairs = append(w.Pairs, pair)
		}
	}
	for _, item := range []struct{ section, text string }{
		{"R10", "服务对象为柜面工作人员"},
		{"R11", "工作人员无法核验资格，居民无法领取补贴"},
		{"R11", "所侵害的客体为社会秩序和公众利益"},
		{"R12", "对社会秩序和公众利益造成严重损害"},
		{"R07", "错误信息导致无法领取补贴"},
	} {
		w.Sources = append(w.Sources, relationSource{item.text, item.section, item.text,
			Evidence{AttachmentID: "r", Location: "原段" + item.text}})
	}
	cite := func(i int) aiCitation { return aiCitation{w.Sources[i].SourceID, w.Sources[i].Text} }
	for _, tc := range []struct {
		result string
		effect int
	}{
		{"unsupported", 1}, {"consistent", 1}, {"consistent", 4}, {"consistent", 2}, {"unsupported", -1},
	} {
		interest := map[string]any{"key": "service_interest", "left": cite(2), "right": cite(3),
			"scope": cite(0), "result": tc.result, "basis": "severity"}
		if tc.effect >= 0 {
			interest["effect"] = cite(tc.effect)
		}
		raw, err := json.Marshal(map[string]any{"reviews": []any{
			map[string]any{"key": "service_consequence", "left": cite(0), "right": cite(3), "result": tc.result},
			interest,
		}})
		if err != nil {
			t.Fatal(err)
		}
		var out ComprehensiveReview
		w.verify("o", raw, &out)
		if tc.effect != 1 {
			if len(out.Items) != 0 || len(out.Limitations) != 2 {
				t.Errorf("错误后果或缺证没有隔离 %+v", out)
			}
			continue
		}
		if len(out.Items) != 1 || out.Items[0].Key != "service_interest" || len(out.Items[0].Evidence) != 4 ||
			(out.Items[0].Status == "checked") != (tc.result == "consistent") ||
			!strings.Contains(out.Items[0].Message, "居民无法领取补贴") ||
			tc.result == "unsupported" && (!strings.Contains(out.Items[0].Message, "损害程度") ||
				!strings.Contains(out.Items[0].Message, "依据不足")) {
			t.Errorf("应仅接受完整链，并指出需要核实的程度依据 %+v", out)
		}
	}
}

// TestRelationBoundaryDimensions 用途 防止把部署边界、网络互联和用户范围互作矛盾依据。
// 参数 t 为同一对象不同口径的实引测试上下文。
// 返回值 无。
func TestRelationBoundaryDimensions(t *testing.T) {
	for _, tc := range []struct {
		left, right, result string
		conflict            bool
	}{
		{"以安全网关内侧为定级范围", "应用通过专网连接数据库", "scope_difference", false},
		{"服务器部署在机关内网", "面向全市居民提供服务", "conflict", false},
		{"本系统仅供本单位内部人员使用", "本系统面向社会公众提供服务", "conflict", true},
	} {
		w := relationWindow{Sources: []relationSource{
			{"a", "R02", tc.left, Evidence{AttachmentID: "r", Location: "第 1 段"}},
			{"b", "R03", tc.right, Evidence{AttachmentID: "r", Location: "第 2 段"}},
		}}
		for _, pair := range reviewRelations {
			if pair.Key == "service_boundary" {
				w.Pairs = append(w.Pairs, pair)
			}
		}
		raw, err := json.Marshal(map[string]any{"reviews": []any{map[string]any{
			"key": "service_boundary", "left": aiCitation{"a", tc.left}, "right": aiCitation{"b", tc.right}, "result": tc.result,
		}}})
		if err != nil {
			t.Fatal(err)
		}
		var out ComprehensiveReview
		w.verify("o", raw, &out)
		if tc.conflict {
			if len(out.Items) != 1 || out.Items[0].Status != "pending" {
				t.Errorf("真实排他冲突丢失 %+v", out)
			}
		} else if len(out.Items) != 0 || len(out.Limitations) != 1 {
			t.Errorf("不同事实不应发卡或当作通过 %+v", out)
		}
	}
}

// TestRelationCausalContext 用途 验证各因果关系分窗后仍可读取前因、实际后果、客体与程度。
// 参数 t 为跨章字数预算及实质语句的测试上下文。
// 返回值 无。
func TestRelationCausalContext(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx", Lines: wordLines([]string{
		"R06 业务信息描述", "业务信息包括计费记录。", strings.Repeat("计费信息", 425), "R07 侵害客体", "篡改将使账单失真并引发错误扣费。", "所侵害的客体是公民的合法权益。",
		"R08 侵害程度", "对公民的合法权益造成严重损害。", "R10 系统服务描述", "系统面向营业厅员工提供服务。",
		"R11 侵害客体", "工作人员无法开票，客户无法现场报销。", "所侵害的客体是公共利益。", "R12 侵害程度", strings.Repeat("服务说明", 425), "对公共利益造成一般损害。",
	})}
	windows := newDeepSeek(defaultDeepSeekConfig(), "fixture").relationWindows(semanticObject{id: "a", documents: []Document{doc}}, &ComprehensiveReview{}, nil)
	count := 0
	for _, w := range windows {
		var text string
		for _, src := range w.Sources {
			text += src.Text
		}
		if len([]rune(text)) > maxQualityWindowChars {
			t.Error("正文超出窗口预算")
		}
		for _, pair := range w.Pairs {
			var required []string
			switch pair.Key {
			case "business_consequence", "business_interest":
				required = []string{"计费记录", "错误扣费", "公民的合法权益", "严重损害"}
			case "service_consequence", "service_interest":
				required = []string{"营业厅员工", "客户无法现场报销", "公共利益", "一般损害"}
			default:
				continue
			}
			count++
			for _, s := range required {
				if !strings.Contains(text, s) {
					t.Errorf("%s 缺少 %s", pair.Key, s)
				}
			}
		}
	}
	if count != 4 {
		t.Errorf("只覆盖 %d 项", count)
	}
}

// TestRelationAudienceContext 用途 验证同对象表二的已填服务对象只作上下文，报告引文仍独立核验。
// 参数 t 为合成表格及同对象报告的测试上下文。
// 返回值 无。
func TestRelationAudienceContext(t *testing.T) {
	reportDoc := Document{Kind: report, AttachmentID: "r", Lines: wordLines([]string{
		"R10 服务范围", "本系统仅供本单位内部人员使用。", "R11 中断影响", "中断后群众无法在线查询办理进度。",
	})}
	for _, mark := range []string{"☑", "□"} {
		filing := Document{Kind: form, AttachmentID: "f", Lines: wordLines([]string{
			"表二 定级对象情况", "服务对象 " + mark + "1单位内部人员 □2社会公众人员 □3两者均包括", "网络平台", "其他内容禁止传入",
		})}
		obj := semanticObject{id: "a", documents: []Document{filing, reportDoc}}
		windows := newDeepSeek(defaultDeepSeekConfig(), "fixture").relationWindows(obj, &ComprehensiveReview{}, nil)
		if len(windows) != 1 {
			t.Fatalf("未能核对中断后果 %v", windows)
		}
		w := windows[0]
		refs := map[string]aiCitation{}
		for _, src := range w.Sources {
			refs[src.Section] = aiCitation{src.SourceID, src.Text}
		}
		if (mark == "☑") != strings.Contains(refs["F02"].Quote, "☑1单位内部人员") {
			t.Errorf("未按服务对象实填状态补充背景 %+v", refs)
		}
		raw, err := json.Marshal(map[string]any{"reviews": []any{map[string]any{
			"key": "service_consequence", "left": refs["R10"], "right": refs["R11"], "result": "consistent", "basis": "impact",
		}}})
		if err != nil {
			t.Fatal(err)
		}
		var out ComprehensiveReview
		w.verify(obj.id, raw, &out)
		if len(out.Items) != 1 || out.Items[0].Status != "pending" || !strings.Contains(out.Items[0].Message, "入口") {
			t.Errorf("内部限定与公众直接在线使用须核实具体入口 %+v", out)
		}
	}
}

// TestRelationDirectPublicAccess 用途 验证仅内部勾选与公众直接使用存在疑点时保留完整原件定位。
// 参数 t 为同对象表二、服务描述及中断原文测试上下文。
// 返回值 无。
func TestRelationDirectPublicAccess(t *testing.T) {
	for _, tc := range []struct {
		selection, impact string
		pending           bool
	}{
		{"√01单位内部人员 □02社会公众人员 □03两者均包括", "中断后市民也无法在线提交预约。", true},
		{"□01单位内部人员 □02社会公众人员 √03两者均包括", "中断后市民也无法在线提交预约。", false},
		{"√01单位内部人员 □02社会公众人员 □03两者均包括", "中断后市民无法在窗口办理预约。", false},
	} {
		filing := Document{Kind: form, AttachmentID: "f", Lines: wordLines([]string{
			"表二 定级对象情况", "服务对象 " + tc.selection, "网络平台",
		})}
		doc := Document{Kind: report, AttachmentID: "r", Lines: wordLines([]string{
			"R03 业务说明", "面向工作人员提供" + strings.Repeat("业务模块", 861),
			"R10 服务范围", "主要服务于各部门、机构工作人员。",
			"R11 中断影响", tc.impact, "R12 损害程度", "对公众利益造成一般损害。",
		})}
		obj := semanticObject{id: "a", documents: []Document{filing, doc}}
		windows := newDeepSeek(defaultDeepSeekConfig(), "fixture").relationWindows(obj, &ComprehensiveReview{}, nil)
		if len(windows) != 1 {
			t.Fatalf("服务复核窗口缺失 %v", windows)
		}
		w := windows[0]
		refs := map[string]aiCitation{}
		for _, src := range w.Sources {
			refs[src.Section] = aiCitation{src.SourceID, src.Text}
		}
		raw, err := json.Marshal(map[string]any{"reviews": []any{map[string]any{
			"key": "service_consequence", "left": refs["R10"], "right": refs["R12"], "result": "unsupported",
		}}})
		if err != nil {
			t.Fatal(err)
		}
		var out ComprehensiveReview
		w.verify(obj.id, raw, &out)
		if !tc.pending {
			if len(out.Items) > 0 {
				t.Errorf("互补、间接或缺证不得据此发卡 %+v", out)
			}
			continue
		}
		if len(out.Items) != 1 || out.Items[0].Status != "pending" || len(out.Items[0].Evidence) != 3 ||
			out.Items[0].Evidence[2].AttachmentID != "f" || out.Items[0].Evidence[2].Quote != "√01单位内部人员" ||
			!strings.Contains(out.Items[0].Message, "市民也无法在线提交预约") {
			t.Errorf("实质疑点未绑定三处证据 %+v", out)
		}
		cards := BuildAuditConclusions(&Coverage{Comprehensive: &out}, nil, filing, doc)
		if len(cards) != 1 || cards[0].CheckKey != "service_consequence" ||
			len(cards[0].Evidence) != 3 || !strings.Contains(cards[0].Reason, "核实公众入口") {
			t.Errorf("原件绑定后应发布一张含报告与表二依据的卡片 %+v", cards)
		}
	}
}
