package filingassistant

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckedWordDetailsMatchesFrontendBoundaries(t *testing.T) {
	valid := map[string]string{
		"report_topology":   "data:image/png;base64,aW1n",
		"report_subsystems": `[{"name":"子系统","function":"登记"}]`,
		"form_layout":       "YWJjZA==", "report_layout": "cmVwb3J0",
		"form_record_number": "001234567890", "form_object_number": "00123",
		"form_t2_07_note_1": "（本单位系统）", "form_t2_07_note_3": "(本单位内网)",
	}
	if checked, err := checkedWordDetails(valid); err != nil || len(checked) != len(valid) {
		t.Fatalf("合法附加项应原样通过: %v %v", checked, err)
	}
	tooManyRows := `[` + strings.Repeat(`{"name":"甲","function":"乙"},`, 98) + `{"name":"甲","function":"乙"}]`
	cases := map[string]map[string]string{
		"未知键":      {"receipt": "编号"},
		"版式图片地址":   {"report_layout": "data:image/png;base64,aW1n"},
		"版式超长":     {"form_layout": strings.Repeat("a", 512*1024+4)},
		"版式非法字符":   {"report_layout": "<raw>"},
		"版式长度模4":   {"report_layout": "abcde"},
		"记录编号过短":   {"form_record_number": "1234"},
		"对象编号非数字":  {"form_object_number": "12345a"},
		"拓扑非数据URI": {"report_topology": "https://example.invalid"},
		"拓扑超限":     {"report_topology": "data:image/png;base64," + strings.Repeat("AAAA", 350000)},
		"子系统空数组":   {"report_subsystems": "[]"},
		"子系统超99行":  {"report_subsystems": tooManyRows},
		"子系统多字段":   {"report_subsystems": `[{"name":"甲","function":"乙","extra":"丙"}]`},
		"子系统全空白":   {"report_subsystems": `[{"name":" ","function":""}]`},
		"子系统名称超限":  {"report_subsystems": `[{"name":"` + strings.Repeat("甲", 5334) + `","function":""}]`},
		"备注超200字":  {"form_t2_07_note_1": "（" + strings.Repeat("字", 201) + "）"},
		"备注含选框符号":  {"form_t2_07_note_3": "（□）"},
		"备注嵌套括号":   {"form_t2_07_note_3": "（嵌（套））"},
		"备注全空白":    {"form_t2_07_note_1": "（   ）"},
		"备注编号非法":   {"form_t2_07_note_4": "（合法文字）"},
		"备注半全角不配对": {"form_t2_07_note_1": "（合法文字)"},
	}
	for name, details := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := checkedWordDetails(details); !errors.Is(err, errInvalidWordDetails) {
				t.Fatalf("应拒绝非法附加项，实际 %v", err)
			}
		})
	}
}

func TestDecodeLogicalMapRejectsBrokenChunks(t *testing.T) {
	decoded, err := decodeLogicalMap(map[string]string{"_chunk_note_0": "前半", "_chunk_note_1": "后半", "plain": "值"})
	if err != nil || decoded["note"] != "前半后半" || decoded["plain"] != "值" {
		t.Fatalf("完整分片应还原: %v %v", decoded, err)
	}
	invalid := []map[string]string{
		{"_chunk_note_0": "前", "_chunk_note_2": "后"},
		{"_chunk_note_1": "后"},
		{"_chunk_note_0": "甲", "_chunk_note_00": "乙"},
		{"_chunk_note_99999999999999999999999999999999": "甲"},
	}
	for _, raw := range invalid {
		if _, err := decodeLogicalMap(raw); err == nil {
			t.Fatalf("应拒绝损坏分片: %v", raw)
		}
	}
	if _, err := restorePending("{bad", true); err == nil {
		t.Fatal("损坏核对标记应拒绝")
	}
	if pending, err := restorePending("{}", true); err != nil || len(pending) != 0 {
		t.Fatal("空核对标记应还原为空风险")
	}
}
