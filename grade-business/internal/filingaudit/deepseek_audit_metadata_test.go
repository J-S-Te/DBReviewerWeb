package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestVisionAuditSeparatesReportedAndVerified 用途 核对模型声明与本地验收分别记账且不保留视觉原文。
// 参数 t 为使用合成材料和回环模型的测试上下文。
// 返回值 无，摘要缺失、混淆待核或泄露原文时失败。
func TestVisionAuditSeparatesReportedAndVerified(t *testing.T) {
	const raw = `{"devices":[{"name":"SENSITIVE设备"}],
		"items":[{"dimension":"links","status":"match","observed":"SENSITIVE"},
			{"dimension":"SENSITIVE","status":"match"},{"dimension":"boundary","status":"SENSITIVE"}],
		"connections":["接入设备->业务服务器","业务服务器->归档服务器"],
		"extra":"SENSITIVE","status":"observed"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": raw}}},
		})
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture-key")
	model.endpoint = server.URL
	var usage Usage
	ctx := WithUsageObserver(WithTargetImageAuthorization(t.Context()), func(_ context.Context, u Usage) {
		usage = u
	})
	job := topologyReceiptFixture("接入设备连接业务服务器。")
	if _, err := model.runTargetVision(ctx, job, nil); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(usage.Trace)
	if err != nil || usage.Content != nil || strings.Contains(string(data), "SENSITIVE") {
		t.Fatal("视觉台账只允许保留枚举和计数")
	}
	assertVisionAuditCounts(t, usage.Trace.Returned)
}

// assertVisionAuditCounts 用途 确认图示连接总数、维度自报以及逐条核验结果相互独立。
// 参数 t 为测试上下文，rows 为本次调用的公开结构化摘要。
// 返回值 无，连接回执缺失时失败。
func assertVisionAuditCounts(t *testing.T, rows []ModelReviewReceipt) {
	t.Helper()
	for _, want := range []struct {
		category, status, reported string
		count                      int
	}{
		{"vision_extraction", "observed", "", 2},
		{"vision_dimension", "returned", "match", 1},
		{"vision_validation", "checked", "", 1},
		{"vision_validation", "insufficient_evidence", "", 1},
	} {
		if !slices.ContainsFunc(rows, func(row ModelReviewReceipt) bool {
			return row.RuleID == "assets" && row.Field == "topology_visual_links" &&
				row.ReceiptType == want.category && row.Status == want.status &&
				row.ReportedStatus == want.reported && row.FindingCount != nil && *row.FindingCount == want.count
		}) {
			t.Errorf("缺少回执 %+v，实际 %+v", want, rows)
		}
	}
}

// TestSemanticAuditTracksRecoveredJSONRoot 用途 区分完整回包、恢复根括号与无法恢复的截断。
// 参数 t 为合成语义请求及其回包的测试上下文。
// 返回值 无，协议恢复状态不实或覆盖业务判断时失败。
func TestSemanticAuditTracksRecoveredJSONRoot(t *testing.T) {
	for _, test := range []struct {
		raw       string
		recovered bool
	}{
		{exampleSemanticReply, false},
		{strings.TrimSuffix(exampleSemanticReply, "}"), true},
		{strings.TrimSuffix(exampleSemanticReply, "]\n}"), false},
	} {
		trace := &ModelCallTrace{}
		if !readUsageEvidenceScope(exampleSemanticRequest, trace) {
			t.Fatal("应能读取测试请求")
		}
		usage := Usage{Stage: ReviewingMaterials, Trace: trace, Validation: "valid"}
		usage.captureModelReviewResponse([]byte(test.raw))
		found := slices.ContainsFunc(trace.Returned, func(row ModelReviewReceipt) bool {
			return row.ReceiptType == "json_root_recovery" && row.Status == "recovered"
		})
		if found != test.recovered || usage.Validation != "valid" {
			t.Errorf("恢复标记应为 %v，实际 %v", test.recovered, found)
		}
	}
}

// TestPublicReviewMetadataKeepsOnlySafeAggregates 用途 防止内部检查点和来源标识进入独立服务快照。
// 参数 t 为带有越界字段与合规摘要的测试上下文。
// 返回值 无，误传原文、未知字段或复用内部计数指针时失败。
func TestPublicReviewMetadataKeepsOnlySafeAggregates(t *testing.T) {
	trace := &ModelCallTrace{Returned: []ModelReviewReceipt{
		{RuleID: "assets", ReceiptType: "checks", SourceIDs: []string{"SECRET"}},
		{RuleID: "assets", ReceiptType: "vision_validation", Status: "checked", Field: "SECRET", FindingCount: new(2)},
		{RuleID: "assets", ReceiptType: "vision_extraction", Status: "observed", Field: "topology_visual_nodes",
			FindingCount: new(3), SourceIDs: []string{"SECRET"}, Action: "SECRET"},
		{RuleID: "SECRET", ReceiptType: "json_root_recovery", Status: "recovered"},
	}}
	rows := trace.PublicReviewMetadata()
	data, err := json.Marshal(rows)
	if err != nil || len(rows) != 2 || strings.Contains(string(data), "SECRET") ||
		rows[0].FindingCount == nil || *rows[0].FindingCount != 3 {
		t.Fatalf("公开摘要不符合约束，实际 %s", data)
	}
	*rows[0].FindingCount = 1
	if *trace.Returned[2].FindingCount != 3 {
		t.Fatal("服务投影与内部计量共享可变数量")
	}
}

// TestVisionAuditRejectsNullAndUnknownFields 用途 防止无效回包影响正常错误处理或伪造审计数据。
// 参数 t 为合成结构错误和未知字段测试上下文。
// 返回值 无，解析异常或错误回执入账时失败。
func TestVisionAuditRejectsNullAndUnknownFields(t *testing.T) {
	for _, raw := range []string{
		"null", "[]", "{", `{"status":"observed","name":"SENSITIVE"}`,
		`{"items":[{"dimension":"new","status":"match"},{"dimension":"links","status":"bad"}]}`,
	} {
		trace := &ModelCallTrace{RuleIDs: []string{"assets"}, RuleGroup: targetVisionGroup}
		usage := Usage{Trace: trace, Stage: ObservingImages}
		usage.captureModelReviewResponse([]byte(raw))
		if len(trace.Returned) != 0 {
			t.Errorf("不允许伪造视觉摘要 %+v", trace.Returned)
		}
	}
}

// TestVisionAuditIncludesContainmentAndCertificateVerification 用途 记录归属关系待核与证明差异，不暴露内容。
// 参数 t 为合成本机验收回执测试上下文。
// 返回值 无，证据正文进入投影或有效回执被丢弃时失败。
func TestVisionAuditIncludesContainmentAndCertificateVerification(t *testing.T) {
	for _, test := range []struct{ rule, field, status string }{
		{"assets", "topology_visual_containment", "insufficient_evidence"},
		{"filing_certificate", "cloud_certificate_content", "issue_found"},
	} {
		trace := &ModelCallTrace{RuleIDs: []string{test.rule}, RuleGroup: targetVisionGroup}
		check := AuditSubcheck{Key: test.field, Status: test.status, Message: "SENSITIVE"}
		trace.captureVisionValidation(&targetVisionOutcome{details: []AuditSubcheck{check}})
		records := trace.PublicReviewMetadata()
		data, err := json.Marshal(records)
		if err != nil || strings.Contains(string(data), "SENSITIVE") || len(records) != 1 ||
			records[0].Field != test.field || records[0].Status != test.status {
			t.Errorf("脱敏回执错误 %s", data)
		}
	}
}
