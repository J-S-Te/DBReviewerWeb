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
