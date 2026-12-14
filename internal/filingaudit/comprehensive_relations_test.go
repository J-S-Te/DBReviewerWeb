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
