package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestFilingServiceAudienceEvidence 用途 核对服务对象的有效勾选能进入本地结果和汇总。
// 参数 t 为含不同勾选样式的合成备案表。
// 返回值 无。
func TestFilingServiceAudienceEvidence(t *testing.T) {
	for _, test := range []struct {
		name string
		rows []string
		want bool
	}{
		{"跨单元格单选", []string{"服 务 对象", "□1单位内部人员 □2社会公众人员 ☑3两者均包括 □9其他"}, true},
		{"同行和两位编号", []string{"服务对象：□01单位内部人员 □02社会公众人员 √03两者均包括 □09其他"}, true},
		{"选项未勾", []string{"服务对象", "☑1单位内部人员 □2社会公众人员 □3两者均包括 □9其他"}, false},
		{"标记缺失", []string{"服务对象", "(1单位内部人员 (2社会公众人员 (3两者均包括 (9其他"}, false},
		{"邻栏不混用", []string{"服务对象", "网络平台", "☑3两者均包括"}, false},
		{"同行后续栏不混用", []string{"服务对象 □1单位内部人员 网络平台 ☑3两者均包括"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := auditFixture(form, "备案表.doc", test.rows...)
			_, sources := summarySources([]reviewedDocument{{doc: doc}})
			local := EvaluateForReview([]Document{doc}, Unit{}, time.Now())[7]
			hasSelection := func(quote string) bool {
				return strings.Contains(quote, "☑3两者均包括") || strings.Contains(quote, "√03两者均包括")
			}
			anchored := slices.ContainsFunc(sources, func(source preparedSource) bool {
				return hasSelection(source.Prompt.Text)
			})
			locallyRead := slices.ContainsFunc(local.Evidence, func(ref Evidence) bool {
				return hasSelection(ref.Quote)
			})
			if anchored != test.want || locallyRead != test.want {
				t.Fatalf("预期已选 %t，汇总结果为 %t，本地结果为 %t", test.want, anchored, locallyRead)
			}
		})
	}
}

// TestReportServiceAudiencesCanComplement 用途 核对报告单件的互补描述不会判为前后冲突。
// 参数 t 为合成定级报告及模拟的单件模型结论。
// 返回值 无。
func TestReportServiceAudiencesCanComplement(t *testing.T) {
	doc := auditFixture(report, "定级报告.doc", "承载业务为本地民众提供查询。",
		"系统服务为内部工作人员提供档案管理。")
	sources, _ := prepareAISources(doc, false)
	check := structuredFixture(t, "business_description", "fail", `[
		{"kind":"defect","field":"service_audience_consistency","code":"R03",
		"text":"服务对象前后不一致。",
		"evidence":[{"sourceId":"S1","quote":"为本地民众提供查询"},
			{"sourceId":"S2","quote":"为内部工作人员提供档案管理"}]}
	]`, sources)
	if check.Status == "fail" || len(check.findings) != 1 || check.findings[0].Kind != findingScope {
		t.Fatalf("两种服务对象可同时存在，实际 %+v", check)
	}
}

// TestStructuredServiceAudience 用途 区分勾选事实、互补描述与明确排除。
// 参数 t 为备案表和报告的合成原文与结构化模型输出。
// 返回值 无。
func TestStructuredServiceAudience(t *testing.T) {
	const options = "服务对象：□1单位内部人员 □2社会公众人员 ☑3两者均包括 □9其他"
	for _, test := range []struct {
		name, field, kind, reportLine, want string
	}{
		{"勾选事实纠正模型漏判", "filing_service_audience", "pending", "", findingChecked},
		{"对外描述包含于两者", "service_audience_consistency", "cross_defect", "为本地民众提供服务。", findingChecked},
		{"内部描述包含于两者", "service_audience_consistency", "cross_defect", "为内部工作人员提供档案管理。", findingChecked},
		{"明确同时限制在这两类", "service_audience_consistency", "cross_defect", "服务对象仅限单位内部人员和社会公众人员。", findingChecked},
		{"公众免收费", "service_audience_consistency", "cross_defect", "在线查询不对社会公众人员收费。", findingChecked},
		{"只限制单个功能", "service_audience_consistency", "cross_defect", "后台管理功能仅面向内部人员，公众可在线查询。", findingChecked},
		{"明确排除社会公众", "service_audience_consistency", "cross_defect", "服务对象：仅限单位内部人员，不面向社会公众人员。", findingCrossDefect},
		{"系统不对社会公众开放", "service_audience_consistency", "cross_defect", "本系统不对社会公众人员开放。", findingCrossDefect},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := auditFixture(form, "备案表.doc", options)
			sources, _ := prepareAISources(doc, false)
			refs := []aiCitation{{SourceID: "S1", Quote: options}}
			if test.reportLine != "" {
				doc := auditFixture(report, "定级报告.doc", test.reportLine)
				source := aiSource(2, doc, doc.Lines[0].Location)
				source.Prompt.Text, source.OriginalText = test.reportLine, doc.Lines
				sources = append(sources, source)
				refs = append(refs, aiCitation{SourceID: "S2", Quote: test.reportLine})
			}
			raw, _ := json.Marshal([]aiFinding{{
				Field: test.field, Kind: test.kind, Code: "R10", Text: "模型提出服务对象待核对。", Evidence: refs,
			}})
			got := structuredFixture(t, "business_description", "fail", string(raw), sources)
			if len(got.findings) != 1 || got.findings[0].Kind != test.want ||
				(test.want == findingChecked && got.Status == "fail") {
				t.Fatalf("预期 %s，实际 %+v", test.want, got)
			}
		})
	}
}
