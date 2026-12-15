package filingaudit

import "testing"

// TestQualitySpellingAlternatives 用途 验证同词备选写法不会误报，真实改字仍可发布。
// 参数 t 为文字校对意见及其原文证据的测试上下文。
// 返回值 无，终审误报或误删实质性校对意见时失败。
func TestQualitySpellingAlternatives(t *testing.T) {
	for _, tc := range []struct {
		name, kind, wrong, correct string
		keep                       bool
	}{
		{"同词与大小写备选", "spelling_error", "DataHub平台", "DataHub平台（或dataHub平台）", false},
		{"旧协议与半角括号", "typo", "WiFi", "Wi-Fi (或 WIFI)", false},
		{"真实字母误拼", "spelling_error", "HTPPS", "HTTPS（或https）", true},
		{"备选中有实质改字", "spelling_error", "服物器", "服物器（或服务器）", true},
		{"括号本身是术语", "spelling_error", "业务系统", "业务系统（查询端）", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx",
				Lines: wordLines([]string{"本系统使用" + tc.wrong + "。"})}
			finding := QualityFinding{Category: "text", Type: tc.kind, Severity: "advisory",
				Message: "请核对术语拼写", Wrong: tc.wrong, Correct: tc.correct,
				Evidence: []Evidence{doc.evidenceAt(doc.Lines[0].Location, doc.Lines[0].Text)}}
			coverage := &Coverage{Quality: &QualityReview{Findings: []QualityFinding{finding}}}
			cards := BuildAuditConclusions(coverage, nil, doc)
			want := 0
			if tc.keep {
				want = 1
			}
			if len(cards) != want || len(coverage.Quality.Findings) != want {
				t.Fatalf("期望保留=%t，实际结论 %+v", tc.keep, cards)
			}
		})
	}
}
