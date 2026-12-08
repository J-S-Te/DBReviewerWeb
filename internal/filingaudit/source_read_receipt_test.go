package filingaudit

import (
	"context"
	"encoding/json"
	"testing"
)

// TestSourceReadRecorderCapturesWireSources 用途 验证从实际请求记录文件名+位置。
func TestSourceReadRecorderCapturesWireSources(t *testing.T) {
	content, _ := json.Marshal(map[string]any{
		"sources": []map[string]string{{"fileName": "备案表.docx", "location": "第 2 段"}},
	})
	wire, _ := json.Marshal(map[string]any{
		"messages": []map[string]any{{"role": "user", "content": string(content)}},
	})
	ctx, recorder := withSourceReadRecorder(context.Background())
	recordWireSourceReads(ctx, wire)
	keys := recorder.Keys()
	want := sourceReadKey("备案表.docx", "第 2 段")
	if len(keys) != 1 || keys[0] != want {
		t.Fatalf("实际来源记录不正确：%v", keys)
	}
}

// TestRecordRequiredReadGapsIsObservational 用途 验证只记录必读未发送，不改 Gaps/Status。
func TestRecordRequiredReadGapsIsObservational(t *testing.T) {
	plan := []AuditSubcheck{{
		RuleID: "unit_information", Key: "filing_unit_name",
		RequiredRead: []string{sourceReadKey("备案表.docx", "第 2 段")},
	}}
	coverage := &Coverage{Status: "complete"}
	recordRequiredReadGaps(coverage, plan, []string{sourceReadKey("报告.docx", "第 3 段")})
	if len(coverage.ReadGaps) != 1 {
		t.Fatalf("应记录必读未发送：%+v", coverage.ReadGaps)
	}
	if len(coverage.Gaps) != 0 || coverage.Status != "complete" {
		t.Fatalf("观测不得改变结论：%+v", coverage)
	}
	coverage = &Coverage{Status: "complete"}
	recordRequiredReadGaps(coverage, plan, []string{sourceReadKey("备案表.docx", "第 2 段")})
	if len(coverage.ReadGaps) != 0 {
		t.Fatalf("已发送来源不应产生缺口：%+v", coverage.ReadGaps)
	}
}
