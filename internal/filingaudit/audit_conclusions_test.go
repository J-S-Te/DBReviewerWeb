package filingaudit

import (
	"slices"
	"testing"
)

// TestBuildAuditConclusionsMergesSameFact 用途 验证统一结论把同事实的规则问题、子项和质量意见合并。
func TestBuildAuditConclusionsMergesSameFact(t *testing.T) {
	ref := Evidence{AttachmentID: "form", FileName: "备案表.docx", Location: "第 77 段", Quote: "信用代码 123"}
	issue := Issue{ID: "issue-1", RuleID: "unit_information", Status: "confirmed", Source: "deepseek",
		Message: "统一社会信用代码与名录不一致。", Evidence: []Evidence{ref}}
	coverage := &Coverage{Subchecks: []AuditSubcheck{{RuleID: "unit_information", Key: "unit_code", Title: "信用代码",
		Status: "issue_found", Message: "统一社会信用代码与名录不一致。", Evidence: []Evidence{ref}}},
		Quality: &QualityReview{Status: "complete", Findings: []QualityFinding{{Category: "business_description",
			Severity: "advisory", Message: "统一社会信用代码与名录不一致。", Evidence: []Evidence{ref}}}}}
	got := BuildAuditConclusions(coverage, []Issue{issue})
	if len(got) != 1 || got[0].Domain != "unit" || got[0].Conclusion != "defect" || !got[0].Quality {
		t.Fatalf("同事实应合并为一个单位信息缺陷：%+v", got)
	}
	if len(got[0].Sources) != 3 || got[0].Sources[0] != "AI" || got[0].Sources[1] != "子项回执" || got[0].Sources[2] != "语义质量" {
		t.Fatalf("来源应保留 AI、子项回执和语义质量：%+v", got[0].Sources)
	}
}

// TestBuildAuditConclusionsMarksPassConflict 用途 验证规则通过回执与同证据问题同时存在时标为结论冲突。
func TestBuildAuditConclusionsMarksPassConflict(t *testing.T) {
	ref := Evidence{AttachmentID: "report", FileName: "报告.docx", Location: "第 9 段", Quote: "部署模式为政务云"}
	issue := Issue{ID: "issue-conflict", RuleID: "assets", Status: "pending", Source: "deepseek",
		Message: "部署模式与报告不一致。", Evidence: []Evidence{ref}}
	coverage := &Coverage{Subchecks: []AuditSubcheck{{RuleID: "assets", Key: "cloud_deployment", Title: "云部署模式",
		Status: "checked", Message: "已核对云部署模式", Evidence: []Evidence{ref}}}}
	got := BuildAuditConclusions(coverage, []Issue{issue})
	if len(got) != 1 || got[0].Conclusion != "conflict" || got[0].Conflict == "" ||
		!slices.Contains(got[0].Sources, "通过回执") {
		t.Fatalf("同证据通过与问题应标为冲突：%+v", got)
	}
}
