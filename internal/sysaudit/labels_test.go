package sysaudit

import "testing"

// TestOperationLabelForSensitiveReads 验证读取留痕使用“查看/导出”操作名且不混入 AI 审核。
func TestOperationLabelForSensitiveReads(t *testing.T) {
	cases := []struct{ method, pattern, want string }{
		{"GET", "GET /api/v1/reports/export", "导出测评报告"},
		{"GET", "GET /api/v1/reports/{id}/attachments/{attachmentId}", "查看测评报告"},
		{"GET", "GET /api/v1/audit/export", "导出审计日志"},
		{"POST", "POST /api/v1/reports/{id}/review-actions", "提交测评报告"},
	}
	for _, tc := range cases {
		if got := OperationLabel(tc.method, tc.pattern); got != tc.want {
			t.Errorf("OperationLabel(%q, %q) = %q, want %q", tc.method, tc.pattern, got, tc.want)
		}
	}
}

// TestSensitiveRead 验证只覆盖下载、导出与原件/全文读取，普通列表和 AI 审核不记入。
func TestSensitiveRead(t *testing.T) {
	cases := []struct {
		method, path string
		want         bool
	}{
		{"GET", "/api/v1/reports/export", true},
		{"GET", "/api/v1/reports/123/attachments/456", true},
		{"GET", "/api/v1/reports/123/attachments/456/text", true},
		{"GET", "/api/v1/audit/export", true},
		{"GET", "/api/v1/filings", false},
		{"GET", "/api/v1/reports/123", false},
		{"POST", "/api/v1/reports/export", false},
		{"GET", "/api/v1/reports/123/ai-review/runs/1/original", false},
		{"GET", "/api/v1/ai-review/uploads/1/pdf", false},
	}
	for _, tc := range cases {
		if got := sensitiveRead(tc.method, tc.path); got != tc.want {
			t.Errorf("sensitiveRead(%q, %q) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

// TestFilingWikiAuditLabels 用途 使知识问答与反馈审计记录能区分操作且不依赖正文。
// 参数 t 为审计标签测试上下文。
// 返回值 无，未区分两类知识操作时失败。
func TestFilingWikiAuditLabels(t *testing.T) {
	const root = "POST /api/operator/filing-assistant/knowledge/"
	for action, label := range map[string]string{"answers": "查询备案填报知识", "feedback": "提交备案知识反馈"} {
		if OperationLabel("POST", root+action) != label {
			t.Errorf("缺少知识审计名称 %s", action)
		}
	}
}
