package filingaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestCommissionDateSemanticContract 用途 防止两种语义协议将委托、建设日期误报成待核的投运日期。
// 参数 t 为请求构造、事实与待核回执的测试上下文。
// 返回值 无。
func TestCommissionDateSemanticContract(t *testing.T) {
	spec := checkpointRegistration{"classification_date", "report_commission_date", aiExtract, bundleA, onReport, "R01"}
	client := newDeepSeek(defaultDeepSeekConfig(), "fixture")
	for _, compact := range []bool{true, false} {
		for _, label := range []string{"委托日期", "建设日期", "实际投入运行日期"} {
			const date = "2024年6月5日"
			line := label + "：" + date
			doc := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx", Lines: wordLines([]string{"R01 责任主体", line})}
			job := semanticJob{compact: compact, owner: "x", bundle: bundleA, docs: []Document{doc},
				sources: client.semanticSources(doc, "x"), checks: []checkpointRegistration{spec}}
			wire, err := client.semanticJobWire(job, Unit{})
			if err != nil {
				t.Fatal(err)
			}
			var req struct{ Messages []struct{ Content string } }
			var payload struct {
				Instructions map[string]string `json:"checkpoint_instructions"`
			}
			if json.Unmarshal(wire, &req) != nil || len(req.Messages) != 2 || json.Unmarshal([]byte(req.Messages[1].Content), &payload) != nil {
				t.Fatal("无法读取检查点语义请求")
			}
			instruction := payload.Instructions[spec.CheckpointID]
			for _, term := range []string{"投入运行日期", "委托日期", "建设日期"} {
				if !strings.Contains(instruction, term) {
					t.Errorf("投运检查指令未界定%s", term)
				}
			}
			truth := true
			block := job.sources[1].Prompt.ID
			fact, err := json.Marshal(semanticFact{date, &truth, line, block})
			if err != nil {
				t.Fatal(err)
			}
			item := semanticModelItem{aiItem: aiItem{RuleID: spec.RuleID, CheckKey: spec.CheckpointID, Status: "manual"},
				Findings: []semanticModelFinding{{aiFinding: aiFinding{Kind: "pending", Text: "请核实委托日期和建设日期"},
					Evidence: []semanticQuote{{BlockID: block, ExactQuote: line}}}}}
			reply := semanticReply{Facts: map[string][]json.RawMessage{spec.CheckpointID: {fact}},
				Checks: map[string]semanticModelItem{spec.CheckpointID: item}}
			got := semanticJobReceipts(job, reply)[0].result
			if label == "实际投入运行日期" {
				if got.Status != "pass" || len(got.Evidence) != 1 || got.Evidence[0].Quote != line {
					t.Errorf("实填投运日期被丢弃：%+v", got)
				}
			} else if got.Status != "manual" || len(got.Evidence) != 0 || !strings.Contains(got.Message, "投入运行日期") ||
				strings.Contains(got.Message, "委托") || strings.Contains(got.Message, "建设") {
				t.Errorf("compact=%v %s 被误用：%+v", compact, label, got)
			}
		}
	}
}
