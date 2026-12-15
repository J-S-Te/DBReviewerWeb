package cases

import "testing"

// TestMaterialTitleKindUnifiesTitles 用途 验证上传仅将正式备案表和报告计为必传主件。
// 参数 t 为材料包文件名及类别测试上下文。
// 返回值 无。
func TestMaterialTitleKindUnifiesTitles(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"附件2 网络安全等级保护备案表（2025版）.doc", materialKindForm},
		{"附件1 网络安全等级保护定级报告模版（2025版）.docx", materialKindReport},
		{"2、台州市某系统网络安全等级保护定级报告（2025版）.docx", ""},
		{"专家评审意见表.doc", ""},
		{"备案授权书.docx", ""},
		{"其他说明.docx", ""},
		{"__MACOSX/._备案表.doc", ""},
	} {
		if got := materialTitleKind(tc.name); got != tc.want {
			t.Errorf("materialTitleKind(%q)=%q，期望 %q", tc.name, got, tc.want)
		}
	}
	if got := filingPackageCategory("网络安全等级保护备案表.doc"); got != filingPackageForm {
		t.Errorf("打包类别为 %q，期望 %q", got, filingPackageForm)
	}
	if got := filingPackageCategory("网络安全等级保护定级报告.docx"); got != filingPackageReport {
		t.Errorf("打包类别为 %q，期望 %q", got, filingPackageReport)
	}
}
