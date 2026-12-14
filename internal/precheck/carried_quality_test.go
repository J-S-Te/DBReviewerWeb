package precheck

import (
	"testing"

	"grade-business/internal/filingaudit"
)

// TestWeakCarriedQualityEvidence 用途 验证泛化坐标或无证据的上次缺陷不再作为明确缺陷继承。
func TestWeakCarriedQualityEvidence(t *testing.T) {
	cases := []filingaudit.QualityFinding{
		{Message: "已定位原件候选位置，但模型未返回可核验的字段对应关系，请核对：第 29 段"},
		{Message: "无法确认引用位置或字段对应关系"},
		{Message: "明确问题", Evidence: nil},
	}
	for _, finding := range cases {
		if !weakCarriedQualityEvidence(finding) {
			t.Errorf("应判为弱证据：%+v", finding)
		}
	}
	if weakCarriedQualityEvidence(filingaudit.QualityFinding{Message: "明确冲突", Evidence: []filingaudit.Evidence{{AttachmentID: "doc", Location: "第 1 段", Quote: "原文"}}}) {
		t.Fatal("有具体证据的缺陷不应降级")
	}
}

// TestCarryForwardQualityByAnchor 用途 验证措辞改写不重复结转，同一附件的不同对象仍保留。
// 参数 t 为合成历史审核上下文。
// 返回值 无，重复或漏掉其他对象的历史事项时失败。
func TestCarryForwardQualityByAnchor(t *testing.T) {
	old := filingaudit.QualityFinding{Type: "fact_conflict", Severity: "defect", Message: "描述冲突", Evidence: []filingaudit.Evidence{{AttachmentID: "a", ScopeID: "x", Location: "第 5 段", Quote: "原文"}}}
	reworded := old
	reworded.Message = "前后描述矛盾"
	other := old
	other.Evidence = []filingaudit.Evidence{old.Evidence[0]}
	other.Evidence[0].ScopeID = "y"
	current := &filingaudit.QualityReview{Status: "complete", Findings: []filingaudit.QualityFinding{reworded}}
	carryForwardQualityDefects(current, &filingaudit.QualityReview{Findings: []filingaudit.QualityFinding{old, other}})
	if len(current.Findings) != 2 || current.Findings[1].Evidence[0].ScopeID != "y" || current.Findings[1].Severity != "review" {
		t.Fatal("跨对象合并或同一历史问题被重复计入")
	}
}
