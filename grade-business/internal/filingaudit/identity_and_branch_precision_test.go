package filingaudit

import (
	"fmt"
	"strings"
	"testing"
)

// pairingMaterial 用途 构造同单位不同对象的可追溯材料。
// 参数 kind、id、name、number 分别为材料类型、标识、对象名称与可缺省编号。
// 返回值 带实际段落的测试原件。
func pairingMaterial(kind, id, name, number string) Document {
	unit := "备案单位：合成单位"
	if kind == report {
		unit = "责任单位：合成单位"
	}
	lines := []string{unit, "定级对象名称：" + name}
	if number != "" {
		lines = append(lines, "定级对象编号："+number)
	}
	return Document{Kind: kind, AttachmentID: id, FileName: id + ".docx", Lines: wordLines(lines)}
}

// TestPairingNoWeakEdges 用途 防止单位相同或身份重复时按顺序分配报告。
// 参数 t 为多对象测试上下文。
// 返回值 无，发生错配时失败。
func TestPairingNoWeakEdges(t *testing.T) {
	forms := []Document{pairingMaterial(form, "a", "财务管理系统", ""), pairingMaterial(form, "b", "资产管理系统", "")}
	reports := []Document{pairingMaterial(report, "c", "人事档案平台", ""), pairingMaterial(report, "d", "流量采集平台", "")}
	if got := semanticMaxObjectPairs(forms, reports); len(got) != 0 {
		t.Errorf("仅单位一致不能配对 %v", got)
	}
	reports = []Document{pairingMaterial(report, "c", "财务管理系统", ""), pairingMaterial(report, "d", "财务管理系统", "")}
	if got := semanticMaxObjectPairs(forms, reports); len(got) != 0 {
		t.Errorf("同名重复不能配对 %v", got)
	}
}

// TestPairingMissingNumber 用途 验证缺号报告仍可通过唯一同名对象匹配。
// 参数 t 为测试上下文。
// 返回值 无，越界或依赖附件顺序时失败。
func TestPairingMissingNumber(t *testing.T) {
	forms := []Document{pairingMaterial(form, "a", "财务管理系统", "260001"), pairingMaterial(form, "b", "资产管理系统", "260002")}
	reports := []Document{pairingMaterial(report, "c", "资产管理系统", ""), pairingMaterial(report, "d", "财务管理系统", "")}
	if got := semanticMaxObjectPairs(forms, reports); len(got) != 2 || got[0] != 1 || got[1] != 0 {
		t.Errorf("缺号按唯一名称匹配 %v", got)
	}
}

// TestDeclinedUnreadableCell 用途 验证无法读取的值格不会按确认空白处理。
// 参数 t 为带图像及损坏字符的测试上下文。
// 返回值 无，无法读出的补充内容被误判时失败。
func TestDeclinedUnreadableCell(t *testing.T) {
	four := branchWordFixture(t, "表四 新技术新应用场景", [][]string{{"01是否采用云计算技术", "□是 ☑否"}, {"云平台名称", "�"}})
	five := gradedBranchMaterialsFixture(t, [][]string{{"01", "拓扑及说明", "□有 ☑无", "附件名称", "图示"}})
	for i, line := range five.Lines {
		if line.Text == "图示" {
			five.Lines[i].WordImages = []string{"proof.png"}
		}
	}
	for key, doc := range map[string]Document{"cloud_adoption": four, "materials_01_attachment": five} {
		got := branchTestCheck(t, planFilingBranchSubchecks([]Document{doc}), key)
		if got.Status != "insufficient_evidence" || !strings.Contains(got.Message, "读取") {
			t.Errorf("%s 不可读值格误判 %s %s", key, got.Status, got.Message)
		}
	}
}

// BenchmarkConclusionPublication 用途 测量大量不同检查点的发布耗时和内存分配。
// 参数 b 为离线重复执行的基准上下文。
// 返回值 无，若独立问题被吞并则终止基准。
func BenchmarkConclusionPublication(b *testing.B) {
	var plan []AuditSubcheck
	for i := range 160 {
		key := fmt.Sprintf("field_%03d", i)
		item := AuditSubcheck{RuleID: "assets", Key: key, Title: key, ScopeKey: key, Status: "checked", Message: "已核对",
			Evidence: []Evidence{{AttachmentID: "a", FileName: "合成报告.docx", Location: fmt.Sprintf("第 %d 段", i+1), Quote: "测试证据" + key}}}
		if i%4 == 0 {
			item.Status = "insufficient_evidence"
			item.Message = "待核事项" + key
		}
		plan = append(plan, item)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		results := BuildAuditConclusions(&Coverage{Subchecks: plan}, nil)
		if len(results) != 40 {
			b.Fatalf("得到 %d 条", len(results))
		}
	}
}

// TestDeclinedEmptyComposite 用途 区分确认空白的复合栏与损坏的附件格。
// 参数 t 为合成否选模板的测试上下文。
// 返回值 无，空白复合栏产生待核时失败。
func TestDeclinedEmptyComposite(t *testing.T) {
	doc := branchWordFixture(t, "表四 新技术新应用场景", [][]string{{"01是否采用云计算技术", "□是 ☑否"}, {"云服务商选择", ""}})
	got := branchTestCheck(t, planFilingBranchSubchecks([]Document{doc}), "cloud_adoption")
	if got.Status != "checked" {
		t.Fatalf("空白复合格错误：%s %s", got.Status, got.Message)
	}
}
