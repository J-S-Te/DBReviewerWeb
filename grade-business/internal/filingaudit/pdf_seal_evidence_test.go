package filingaudit

import "testing"

// TestPDFSealDefectCitesOnlyMissingSource 用途 检查内网的格式门禁和缺章引文同时生效。
// 参数 t 为测试上下文，依次构造备案表和定级报告。
// 返回值 无，电子稿误判或缺章证据指向其他材料时测试失败。
func TestPDFSealDefectCitesOnlyMissingSource(t *testing.T) {
	for kind, field := range map[string]string{form: "filing_cover_seal", report: "report_seal"} {
		sources := entries{kind: {"seal": {
			{text: "未盖章", source: Evidence{FileName: "电子稿.docx", Location: "第1段"}},
			{text: "已盖章", source: Evidence{FileName: "扫描件.pdf", Location: "第1页"}},
		}}}
		var clean evaluation
		evaluateSeals(&clean, auditInput{entries: sources})
		if len(clean.Failed) > 0 || len(clean.findings) > 0 {
			t.Fatalf("%s 电子稿引发缺章误报", kind)
		}
		ref := Evidence{FileName: "扫描件.pdf", Location: "第2页", Quote: "盖章状态：缺章"}
		sources[kind]["seal"] = append(sources[kind]["seal"], value{text: "缺章", source: ref})
		var out evaluation
		evaluateSeals(&out, auditInput{entries: sources})
		if len(out.findings) != 1 || out.findings[0].Field != field || out.findings[0].Kind != "defect" {
			t.Fatalf("%s 未发布缺章字段及其证据", kind)
		}
		refs := out.findings[0].Evidence
		if len(refs) != 1 || refs[0].FileName != ref.FileName || refs[0].Location != ref.Location || refs[0].Quote != ref.Quote {
			t.Fatalf("%s 缺章引文未独立定位", kind)
		}
	}
}
