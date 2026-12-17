package benchmarksample

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"grade-business/internal/wordtext"
)

const testBody = `<w:p><w:r><w:t>单位名称：青岚保密机构</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>定级对象名称</w:t></w:r></w:p></w:tc>
<w:tc><w:tcPr><w:gridSpan w:val="2"/><w:shd w:val="clear" w:fill="000000"/></w:tcPr>
<w:p><w:r><w:t>云帆办</w:t><w:t>理平台</w:t></w:r></w:p>
<w:p><w:r><w:t>☑一般数据 □重要数据</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:p><w:r><w:t>联系人：陈示星</w:t></w:r></w:p>
<w:p><w:r><w:t>手机：13911112222</w:t></w:r></w:p>
<w:p><w:r><w:t>手机：13933332222</w:t></w:r></w:p>
<w:p><w:r><w:t>13899998888，联络 secret@example.invalid；非标准密码@163</w:t></w:r></w:p>
<w:p><w:r><w:t>身份证号：３３０１０２１９９００１０１１２３４</w:t></w:r></w:p>
<w:p><w:r><w:t>安全保护等级为第二级</w:t></w:r></w:p>`

var missed = Assertion{
	Kind: "ai_false_negative", RuleID: "protection_level",
	CheckKey: "final_protection_data_floor", Severity: "defect",
}

// testWord 用途 构造带有元数据、外链和嵌入对象的合成原件。
// 参数 t 为测试上下文，body 为测试正文 XML。
// 返回值 供真实解析器使用的 DOCX 材料。
func testWord(t *testing.T, body string) Document {
	t.Helper()
	var buffer bytes.Buffer
	out := zip.NewWriter(&buffer)
	for name, part := range map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
		<w:body>` + body + `</w:body></w:document>`,
		"word/media/image1.png":        "原图密文",
		"word/_rels/document.xml.rels": "https://private.invalid",
		"docProps/core.xml":            "青岚保密机构",
	} {
		w, err := out.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, part); err != nil {
			t.Fatal(err)
		}
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return Document{Name: "../密件/案件号.DOCX", Data: buffer.Bytes()}
}

// openArchive 用途 解开输出归档，核对成员名、数量与实际内容。
// 参数 t 为测试上下文，data 为待解析的归档。
// 返回值 不重复的归档成员及其明文。
func openArchive(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string][]byte)
	for _, entry := range r.File {
		if _, exists := files[entry.Name]; exists {
			t.Fatal("重复的归档成员")
		}
		files[entry.Name], err = fs.ReadFile(r, entry.Name)
		if err != nil {
			t.Fatal(err)
		}
	}
	return files
}

// TestDirectSample 用途 验证直传原件保留单件结构，拒绝将两种上传形式混为同一回归样本。
// 参数 t 为合成原件测试上下文。
// 返回值 无，样本包含原文、隐藏信息或缺少断言时失败。
func TestDirectSample(t *testing.T) {
	doc := testWord(t, testBody)
	sample, err := BuildDirect(t.Context(), doc, missed)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = WriteZIP(&out, []Sample{sample}); err != nil {
		t.Fatal(err)
	}
	files := openArchive(t, out.Bytes())
	cleaned := openArchive(t, files["case_0001/直传材料.docx"])
	if len(files) != 2 || len(cleaned) != 3 || bytes.Contains(cleaned["word/document.xml"], []byte("云帆")) || !safeExpected(files["case_0001/expected.json"]) {
		t.Fatal("直传样本泄漏或不完整")
	}
	sample.Report = sample.Direct
	if WriteZIP(io.Discard, []Sample{sample}) == nil {
		t.Fatal("混合归档未被拦截")
	}
}

// TestBuildReconstructsWord 用途 验证不带原件信息的两份材料仍保留表格位置、勾选和跨件相等关系。
// 参数 t 为测试上下文。
// 返回值 无，原件内容泄漏或审核所需结构丢失时失败。
func TestBuildReconstructsWord(t *testing.T) {
	form := testWord(t, testBody)
	report := testWord(t, `<w:p><w:r><w:t>云帆办理平台</w:t></w:r></w:p>
		<w:p><w:r><w:t>云帆办理平台二期</w:t></w:r></w:p>`)
	sample, err := Build(t.Context(), form, report, missed)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{sample.Form, sample.Report} {
		files := openArchive(t, data)
		if len(files) != 3 || files["word/document.xml"] == nil ||
			files["[Content_Types].xml"] == nil || files["_rels/.rels"] == nil {
			t.Fatal("样本应仅包含 DOCX 正文和固定的包声明")
		}
		for _, content := range files {
			for _, sensitive := range []string{"青岚", "陈示星", "云帆", "1391", "1393", "1389",
				"secret", "非标准密码", "３３０１０２", "330102", "原图", ".invalid", "案件号"} {
				if bytes.Contains(content, []byte(sensitive)) {
					t.Errorf("泄漏测试原文 %q", sensitive)
				}
			}
		}
	}
	lines, tables, err := wordtext.DOCXWithTables(bytes.NewReader(sample.Form), int64(len(sample.Form)))
	if err != nil || len(tables) != 1 || len(lines) != 10 || len(tables[0].Rows) != 1 {
		t.Fatalf("正文或表格结构无效，解析错误 %v，段落 %q", err, lines)
	}
	row := tables[0].Rows[0]
	if len(row) != 2 || row[0].Text != "定级对象名称" ||
		row[1].ColumnSpan != 2 || row[1].DirectFill != "000000" ||
		!strings.Contains(row[1].Text, "☑一般数据 □重要数据") ||
		!strings.Contains(lines[9], "安全保护等级为第二级") {
		t.Fatalf("结构化取证信息丢失 %v %v", row, lines)
	}
	other, err := wordtext.DOCX(bytes.NewReader(sample.Report), int64(len(sample.Report)))
	if err != nil || len(other) != 2 || other[0] == "" || other[0] != lines[2] ||
		other[0] == other[1] || lines[5] == lines[6] {
		t.Fatalf("跨件同值代称错误 %q %q %v", lines, other, err)
	}
}

// TestBuildExpected 用途 验证误报与漏报仅约束被人工复核的目标结论。
// 参数 t 为测试上下文。
// 返回值 无，断言方向、严重度或模型要求不符时失败。
func TestBuildExpected(t *testing.T) {
	form := testWord(t, testBody)
	falseAlarm := Assertion{Kind: "ai_false_positive", RuleID: "text", Severity: "attention", RequiresModel: true}
	for _, tc := range []struct {
		label Assertion
		want  string
	}{
		{missed, `{"must_hit":[{"id":"ai_false_negative","rule_id":"protection_level",
			"severity":"明确缺陷","check_key":"final_protection_data_floor"}]}`},
		{falseAlarm, `{"must_hit":[],"must_not_hit":[{"id":"ai_false_positive","rule_id":"text",
			"severity":"建议关注","match_rule_only":true,"requires_model":true}]}`},
	} {
		sample, err := Build(t.Context(), form, form, tc.label)
		if err != nil {
			t.Fatal(err)
		}
		var got, want any
		if json.Unmarshal(sample.Expected, &got) != nil || json.Unmarshal([]byte(tc.want), &want) != nil ||
			!reflect.DeepEqual(got, want) {
			t.Fatalf("机器可读断言不符合预期 %s", sample.Expected)
		}
	}
}

// TestBuildFailsClosed 用途 确保未识别的输入、自由文本和取消任务都不会产出部分材料。
// 参数 t 为测试上下文。
// 返回值 无，异常时产出材料、暴露路径或未拒绝错误断言时失败。
func TestBuildFailsClosed(t *testing.T) {
	valid := testWord(t, testBody)
	for _, bad := range []Document{
		{Name: "涉密文件.docx", Data: []byte("broken")},
		{Name: "涉密文件.doc", Data: []byte("broken")},
		{Name: "涉密文件.pdf", Data: []byte("broken")},
		{Name: "涉密文件.jpg", Data: valid.Data},
		testWord(t, "<w:p/>"),
	} {
		sample, err := Build(t.Context(), valid, bad, missed)
		if err == nil || strings.Contains(err.Error(), "涉密") || !reflect.DeepEqual(sample, Sample{}) {
			t.Fatal("不安全输入未完整拒绝")
		}
	}
	for _, field := range []string{"unknown_label", "../原件", "private123456789", "private_name"} {
		bad := missed
		bad.CheckKey = field
		if _, err := Build(t.Context(), valid, valid, bad); err == nil {
			t.Fatalf("不应接受自由文本检查点 %q", field)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Build(ctx, valid, valid, missed); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消未生效 %v", err)
	}
}

// TestWriteZIP 用途 验证多条样本以固定独立目录写出，内容与脱敏快照一致。
// 参数 t 为测试上下文。
// 返回值 无，文件覆盖、目录穿越、缺少成员或空样本被接受时失败。
func TestWriteZIP(t *testing.T) {
	valid := testWord(t, testBody)
	sample, err := Build(t.Context(), valid, valid, missed)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := WriteZIP(&output, []Sample{sample, sample}); err != nil {
		t.Fatal(err)
	}
	files := openArchive(t, output.Bytes())
	if len(files) != 6 {
		t.Fatalf("归档成员数量错误 %d", len(files))
	}
	for _, dir := range []string{"case_0001/", "case_0002/"} {
		if !bytes.Equal(files[dir+"备案表.docx"], sample.Form) ||
			!bytes.Equal(files[dir+"定级报告.docx"], sample.Report) ||
			!bytes.Equal(files[dir+"expected.json"], sample.Expected) {
			t.Fatal("归档成员不符合 benchmark 命名或内容不符")
		}
	}
	if WriteZIP(io.Discard, nil) == nil || WriteZIP(io.Discard, []Sample{{}}) == nil {
		t.Fatal("空样本不可导出")
	}
}

// TestBuildDOCAndPDF 用途 通过公开空模板及 PDF 夹具实测本机转换、文字提取和不可读页拒绝。
// 参数 t 为测试上下文。
// 返回值 无，已安装转换工具但无法转换、丢失表格或泄漏文字时失败。
func TestBuildDOCAndPDF(t *testing.T) {
	for _, tool := range []string{"soffice", "pdftotext"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("缺少本机转换工具 %s", tool)
		}
	}
	load := func(name string) Document {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return Document{Name: name, Data: data}
	}
	form := load("../../templates/filing/附件2 网络安全等级保护备案表（2025版）.doc")
	report := load("../reportextract/testdata/text.pdf")
	sample, err := Build(t.Context(), form, report, missed)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteZIP(io.Discard, []Sample{sample}); err != nil {
		t.Fatal(err)
	}
	_, tables, err := wordtext.DOCXWithTables(bytes.NewReader(sample.Form), int64(len(sample.Form)))
	if err != nil || len(tables) < 6 {
		t.Fatalf("备案表物理表格丢失 %d %v", len(tables), err)
	}
	lines, err := wordtext.DOCX(bytes.NewReader(sample.Report), int64(len(sample.Report)))
	if err != nil || len(lines) < 5 || strings.Contains(strings.Join(lines, ""), "日志留存不足") {
		t.Fatalf("PDF 没有转为脱敏段落 %q %v", lines, err)
	}
	if _, err := Build(t.Context(), report, load("../reportextract/testdata/mixed.pdf"), missed); err == nil {
		t.Fatal("无可读文字的扫描页不应当作已完整提取")
	}
}

// TestQualityPhase 用途 验证同为业务描述的质量与语义断言不会混用模型回执。
// 参数 t 为测试上下文。
// 返回值 无，质量结论错误使用普通语义回执时失败。
func TestQualityPhase(t *testing.T) {
	original := testWord(t, testBody)
	label := Assertion{
		Kind: "ai_false_positive", RuleID: "business_description",
		Severity: "attention", RequiresModel: true, Quality: true,
	}
	sample, err := Build(t.Context(), original, original, label)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(sample.Expected, []byte(`"model_phase":"quality"`)) {
		t.Fatalf("缺少质量阶段 %s", sample.Expected)
	}
	if err := WriteZIP(io.Discard, []Sample{sample}); err != nil {
		t.Fatal(err)
	}
	label.Quality = false
	normal, err := Build(t.Context(), original, original, label)
	if err != nil || bytes.Contains(normal.Expected, []byte(`"quality"`)) {
		t.Fatal("普通语义断言不应使用质量回执")
	}
}

// TestWriteZIPRefusesUnsafeSnapshot 用途 验证误传原件或被污染的断言不能通过导出复验。
// 参数 t 为测试上下文。
// 返回值 无，泄漏原文、附带自由文本或写出部分归档时失败。
func TestWriteZIPRefusesUnsafeSnapshot(t *testing.T) {
	original := testWord(t, testBody)
	valid, err := Build(t.Context(), original, original, missed)
	if err != nil {
		t.Fatal(err)
	}
	badJSON := bytes.Replace(valid.Expected, []byte("{"), []byte(`{"remark":"原始复核意见",`), 1)
	for _, bad := range []Sample{
		{Form: original.Data, Report: valid.Report, Expected: valid.Expected},
		{Form: valid.Form, Report: valid.Report, Expected: badJSON},
		{Form: valid.Form, Report: append(valid.Report, []byte("多余数据")...), Expected: valid.Expected},
	} {
		var out bytes.Buffer
		if WriteZIP(&out, []Sample{valid, bad}) == nil || out.Len() != 0 {
			t.Fatal("未通过复验的批次不得输出任何数据")
		}
	}
}

// TestReportTemplateRoundTrip 用途 验证标准定级报告中的大纲、矩阵和标题均可通过重建复验。
// 参数 t 为测试上下文。
// 返回值 无，标准模板无法生成或丢失审核关键标题时失败。
func TestReportTemplateRoundTrip(t *testing.T) {
	path := "../../templates/filing/附件1 网络安全等级保护定级报告模版（2025版）.docx"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sample, err := Build(t.Context(), testWord(t, testBody), Document{Name: path, Data: data}, missed)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteZIP(io.Discard, []Sample{sample}); err != nil {
		t.Fatal(err)
	}
	lines, tables, err := wordtext.DOCXWithTables(bytes.NewReader(sample.Report), int64(len(sample.Report)))
	if err != nil || len(tables) != 4 || !strings.Contains(strings.Join(lines, ""), "（四）承载数据") {
		t.Fatalf("报告标题或矩阵丢失 %d %v", len(tables), err)
	}
}

// TestOptionNumberBoundary 用途 验证字段编号和勾选保持可读，长编号的末位不会混入白名单。
// 参数 t 为测试上下文。
// 返回值 无，保留真实编号尾部或破坏模板选项时失败。
func TestOptionNumberBoundary(t *testing.T) {
	doc := testWord(t, `<w:p><w:r><w:t>未知编号87654321教育</w:t></w:r></w:p>
	<w:p><w:r><w:t>服务对象：√1单位内部人员 □2社会公众人员</w:t></w:r></w:p>`)
	sample, err := Build(t.Context(), doc, doc, missed)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := wordtext.DOCX(bytes.NewReader(sample.Form), int64(len(sample.Form)))
	if err != nil || len(lines) != 2 || strings.Contains(lines[0], "1教育") ||
		lines[1] != "服务对象：√1单位内部人员 □2社会公众人员" {
		t.Fatalf("模板编号边界错误 %q %v", lines, err)
	}
}

// TestRejectsOversizedGrid 用途 验证 XML 虽小但列跨度异常的输入不能展开成巨型矩阵。
// 参数 t 为测试上下文。
// 返回值 无，异常宽表未在解析前拒绝时失败。
func TestRejectsOversizedGrid(t *testing.T) {
	doc := testWord(t, strings.Replace(testBody, `w:gridSpan w:val="2"`, `w:gridSpan w:val="9000"`, 1))
	if _, err := Build(t.Context(), doc, doc, missed); err == nil {
		t.Fatal("异常列跨度应被拒绝")
	}
}

// TestIdentityFieldsHideTemplateWords 用途 验证实填姓名和机构名中的合法模板词也被整体替换。
// 参数 t 为测试上下文。
// 返回值 无，姓名、地址或单位名片段残留，或相同值在两件中未复用时失败。
func TestIdentityFieldsHideTemplateWords(t *testing.T) {
	form := testWord(t, `<w:p><w:r><w:t>单位名称：青岚互联网教育企业</w:t></w:r></w:p>
	<w:tbl><w:tr><w:tc><w:p><w:r><w:t>姓 名</w:t></w:r></w:p></w:tc>
	<w:tc><w:p><w:r><w:t>陈有为</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
	<w:p><w:r><w:t>单位地址:教育卫生路九号</w:t></w:r></w:p>`)
	report := testWord(t, `<w:p><w:r><w:t>陈有为</w:t></w:r></w:p>
	<w:p><w:r><w:t>青岚互联网教育企业</w:t></w:r></w:p>
	<w:p><w:r><w:t>青岚互联网教育企业负责建设</w:t></w:r></w:p>
	<w:p><w:r><w:t>青岚互联网教育企业是陈有为</w:t></w:r></w:p>`)
	sample, err := Build(t.Context(), form, report, missed)
	if err != nil {
		t.Fatal(err)
	}
	text, err := wordtext.DOCX(bytes.NewReader(sample.Form), int64(len(sample.Form)))
	if err != nil || len(text) != 4 {
		t.Fatal("原有段落丢失")
	}
	other, err := wordtext.DOCX(bytes.NewReader(sample.Report), int64(len(sample.Report)))
	if err != nil || len(other) != 4 || text[2] != other[0] || other[2] != other[1]+"负责建设" ||
		text[0] != "单位名称："+other[1] || !strings.HasPrefix(text[3], "单位地址:") {
		t.Fatalf("同案代称不一致或标签丢失 %q %q", text, other)
	}
	all := strings.Join(text, "") + strings.Join(other, "")
	for _, private := range []string{"教育", "卫生", "有为", "互联网", "企业"} {
		if strings.Contains(all, private) {
			t.Errorf("实填内容残留 %s", private)
		}
	}
	if err := WriteZIP(io.Discard, []Sample{sample}); err != nil {
		t.Fatal(err)
	}
}
