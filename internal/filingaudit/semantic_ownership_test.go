package filingaudit

import "testing"

// TestSemanticObjectsInheritFormOwnerForIdentitylessReport 用途 验证唯一备案表与唯一无身份报告按备案表归属。
func TestSemanticObjectsInheritFormOwnerForIdentitylessReport(t *testing.T) {
	form := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	report := auditFixture(report, "无身份报告.docx", "正文只有业务描述，没有对象编号或名称。")
	objects := semanticObjects([]Document{form, report})
	if len(objects) != 1 || len(objects[0].documents) != 2 {
		t.Fatalf("无身份报告应继承唯一备案表对象：%+v", objects)
	}
	if objects[0].unresolved {
		t.Fatal("继承备案表后的对象不应标记为未解析")
	}
}

// TestSemanticObjectsDoNotInheritForConflictingReport 用途 验证报告自带不同对象身份时不得继承备案表。
func TestSemanticObjectsDoNotInheritForConflictingReport(t *testing.T) {
	form := goldenForm("26001", "甲业务系统", "第二级", [4]string{"1个", "0个", "0个", "0个"})
	report := auditFixture(report, "冲突报告.docx", "定级对象编号：26002", "定级对象名称：乙业务系统")
	objects := semanticObjects([]Document{form, report})
	if len(objects) == 1 && len(objects[0].documents) == 2 {
		t.Fatalf("对象编号冲突时不得按备案表继承：%+v", objects)
	}
}
