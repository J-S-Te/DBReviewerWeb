package filingaudit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestVisionServerRoles 用途 仅同区具名服务器清单才能提示角色差异，不能用图符数推断设备数量。
// 参数 t 为图文核对回归上下文。
// 返回值 无。
func TestVisionServerRoles(t *testing.T) {
	const diagram = `{"devices":[{"name":"应用服务器 01","parent":"业务网（主区）"},{"name":"应用服务器 02","parent":"业务网（主区）"},{"name":"防火墙","parent":"业务网（主区）"},{"name":"防火墙","parent":"办公区"}]}`
	for _, tc := range []struct {
		prose string
		want  bool
	}{
		{"业务网络内包含 2 台服务器，分别为数据库服务器、应用服务器。", true},
		{"办公区内包含2台服务器，分别为数据库服务器、应用服务器。", false},
		{"业务网络内拟部署2台服务器，分别为数据库服务器、应用服务器。", false},
		{"业务网络内包含2台服务器，分别为应用服务器、应用服务器。", false},
		{"业务网络内包含3台服务器，分别为数据库服务器、应用服务器。", false},
	} {
		got := verifyTargetVision(topologyReceiptFixture(tc.prose), []byte(diagram))
		var roles int
		for _, item := range comprehensiveTopology(got.details) {
			if strings.Contains(item.Message, "同名图符") {
				t.Error("不同区域的同名设备不应重复询问")
			}
			if !strings.Contains(item.Message, "数据库服务器") || !strings.Contains(item.Message, "应用服务器 02") {
				continue
			}
			roles++
			if item.Status != "pending" || len(item.Evidence) < 2 || !strings.Contains(tc.prose, item.Evidence[1].Quote) {
				t.Errorf("缺少图文双证或误认缺陷 %+v", item)
			}
		}
		if (roles == 1) != tc.want || roles > 1 {
			t.Errorf("角色清单核对 %s 结果 %d", tc.prose, roles)
		}
	}
}

// TestNearCertificateRecheck 用途 核验仅平台名称近似时在原预算内盲读一次，互相冲突的转录不得自动放行。
// 参数 t 为隔离的回环模型测试上下文。
// 返回值 无。
func TestNearCertificateRecheck(t *testing.T) {
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := count.Add(1)
		name := "合成服务期甲"
		if i == 2 {
			name = "合成服务区甲"
		}
		reply, _ := json.Marshal(map[string]string{"name": name, "number": "ZJ12345678", "level": "第三级"})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": string(reply)}}}})
	}))
	defer server.Close()
	model := newDeepSeek(defaultDeepSeekConfig(), "fixture").WithDefaultSemanticBundles()
	model.endpoint = server.URL
	doc := Document{Kind: form, AttachmentID: "test", FileName: "表.docx"}
	job := targetVisionJob{doc: doc, image: Image{RuleID: "filing_certificate", CertificateTechnology: "cloud", Location: "第 8 段", MIME: "image/png", Data: []byte("fixture")},
		expected: [3]string{"合成服务区甲", "3", "ZJ12345678"}, textEvidence: []Evidence{doc.evidenceAt("第 7 段", "合成服务区甲")}}
	var usage []Usage
	ctx := WithUsageObserver(WithTargetImageAuthorization(t.Context()), func(_ context.Context, u Usage) { usage = append(usage, u) })
	got, err := model.runTargetVision(ctx, job, nil)
	if err != nil || count.Load() != 2 || len(usage) != 2 || usage[1].Trace.Attempt != 2 || got.Status != "insufficient_evidence" || !strings.Contains(got.Message, "两次") {
		t.Fatalf("重读响应 %d 次，状态 %s，说明 %s，错误 %v", count.Load(), got.Status, got.Message, err)
	}
}

// TestFieldRejectedIsNotMissing 用途 区分已回答但未通过原件校验和模型没有返回。
// 参数 t 为报告字段审核上下文。
// 返回值 无。
func TestFieldRejectedIsNotMissing(t *testing.T) {
	doc := auditFixture(report, "合成报告.docx", "定级对象名称：甲系统", "定级日期：2026年1月1日")
	spec := checkpointRegistration{RuleID: SystemInformationRuleID, CheckpointID: "report_system_name", ReportCheck: "R02-01"}
	got, _ := semanticFactReceipt(spec, []json.RawMessage{json.RawMessage(`{"extracted_value":"甲系统","role_verified":true,"block_id":"missing","exact_quote":"甲系统"}`)}, semanticJob{docs: []Document{doc}}, nil)
	if got.result.Status != "manual" || strings.Contains(got.result.Message, "未返回") ||
		!slices.ContainsFunc(got.result.Evidence, func(e Evidence) bool { return e.Location != "" }) {
		t.Fatalf("错误归因 %s", got.result.Message)
	}
}
