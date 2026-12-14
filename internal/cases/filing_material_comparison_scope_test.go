package cases

import (
	"testing"

	"grade-business/internal/filingaudit"
)

// TestMaterialComparisonRequiresSameObject 用途 禁止使用其他对象的通过回执将旧问题标记为已修复。
// 参数 t 为测试上下文。
// 返回值 无，错误修复时失败。
func TestMaterialComparisonRequiresSameObject(t *testing.T) {
	prior := filingaudit.Issue{ID: "prior", RuleID: "assets", CheckKey: "device", Status: "pending",
		Evidence: []filingaudit.Evidence{{AttachmentID: "old", FileName: "材料.docx", ScopeID: "object-a", Location: "第 6 段"}}}
	check := filingaudit.AuditSubcheck{RuleID: "assets", Key: "device", Status: "checked",
		Evidence: []filingaudit.Evidence{{AttachmentID: "new", FileName: "材料.docx", ScopeID: "object-b", Location: "第 6 段", Quote: "原文"}}}
	result := compareMaterialVersions([]filingaudit.Issue{prior}, nil, &filingaudit.Coverage{Subchecks: []filingaudit.AuditSubcheck{check}})
	if len(result.Fixed) != 0 || len(result.Open) != 1 || len(result.UnverifiedIDs) != 1 {
		t.Fatalf("其他对象的通过回执不能证明本对象整改：%+v", result)
	}
	check.Evidence[0].ScopeID = "object-a"
	coverage := &filingaudit.Coverage{Subchecks: []filingaudit.AuditSubcheck{check}}
	result = compareMaterialVersions([]filingaudit.Issue{prior}, nil, coverage)
	if len(result.Fixed) != 1 || len(result.Open) != 0 || len(result.UnverifiedIDs) != 0 {
		t.Fatalf("同对象换版通过应可结清：%+v", result)
	}
	prior.Evidence = nil
	result = compareMaterialVersions([]filingaudit.Issue{prior}, nil, coverage)
	if len(result.Fixed) != 0 || len(result.UnverifiedIDs) != 1 {
		t.Fatalf("缺少原对象出处时不可跨范围结清：%+v", result)
	}
}
