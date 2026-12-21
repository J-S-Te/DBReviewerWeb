package filingassistant

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func mustContent(raw string) any {
	parsed, err := parseJSONObject([]byte(raw))
	if err != nil {
		panic(err)
	}
	return parsed
}

func TestNormalizeContentCanonicalAndOpaqueValues(t *testing.T) {
	first := `{"schemaVersion":1,"selected":0,"objects":[{"sheets":[{"form_t6_01_name":"图书系统","_pendingChecks":"a,b"}],"values":{"form_t2_01_system_name":"教务系统","_wordDetails":"{\"note\":\"原文\"}"}}],"shared":{"form_cover_unit_name":"示例大学","_riskScope":"{}"}}`
	second := `{ "shared": {"_riskScope":"{}", "form_cover_unit_name":"示例大学"}, "objects": [{"values":{"_wordDetails":"{\"note\":\"原文\"}","form_t2_01_system_name":"教务系统"},"sheets":[{"_pendingChecks":"a,b","form_t6_01_name":"图书系统"}]}], "selected":0, "schemaVersion":1 }`
	one, bytesOne, digestOne, err := normalizeContent(mustContent(first))
	if err != nil {
		t.Fatal(err)
	}
	_, bytesTwo, digestTwo, err := normalizeContent(mustContent(second))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytesOne, bytesTwo) || digestOne != digestTwo {
		t.Fatal("键顺序不同的同一内容应产生同一规范字节和摘要")
	}
	if one.Shared["_riskScope"] != "{}" || one.Objects[0].Values["_wordDetails"] == "" || one.Objects[0].Sheets[0]["_pendingChecks"] != "a,b" {
		t.Fatal("合法下划线保留键应作为普通字符串原样保存")
	}
	var decoded Content
	if err := json.Unmarshal(bytesOne, &decoded); err != nil || decoded.Objects[0].Sheets[0]["form_t6_01_name"] != "图书系统" {
		t.Fatalf("规范内容无法还原: %v", err)
	}
}

func TestNormalizeContentRejectsInvalidStructures(t *testing.T) {
	base := `{"schemaVersion":1,"shared":{},"objects":[{"values":{},"sheets":[{}]}],"selected":0}`
	cases := map[string]string{
		"缺少共享":   `{"schemaVersion":1,"objects":[{"values":{},"sheets":[{}]}],"selected":0}`,
		"未知顶层字段": `{"schemaVersion":1,"shared":{},"objects":[{"values":{},"sheets":[{}]}],"selected":0,"owner":"x"}`,
		"错误版本":   `{"schemaVersion":2,"shared":{},"objects":[{"values":{},"sheets":[{}]}],"selected":0}`,
		"浮点版本":   `{"schemaVersion":1.0,"shared":{},"objects":[{"values":{},"sheets":[{}]}],"selected":0}`,
		"共享非对象":  `{"schemaVersion":1,"shared":[],"objects":[{"values":{},"sheets":[{}]}],"selected":0}`,
		"值为数字":   `{"schemaVersion":1,"shared":{"a":1},"objects":[{"values":{},"sheets":[{}]}],"selected":0}`,
		"值为空":    `{"schemaVersion":1,"shared":{"a":null},"objects":[{"values":{},"sheets":[{}]}],"selected":0}`,
		"值为对象":   `{"schemaVersion":1,"shared":{"a":{}},"objects":[{"values":{},"sheets":[{}]}],"selected":0}`,
		"非法字段键":  `{"schemaVersion":1,"shared":{"a-b":"x"},"objects":[{"values":{},"sheets":[{}]}],"selected":0}`,
		"对象为空":   `{"schemaVersion":1,"shared":{},"objects":[],"selected":0}`,
		"对象未知字段": `{"schemaVersion":1,"shared":{},"objects":[{"values":{},"sheets":[{}],"current":0}],"selected":0}`,
		"缺少对象值":  `{"schemaVersion":1,"shared":{},"objects":[{"sheets":[{}]}],"selected":0}`,
		"缺少对象表六": `{"schemaVersion":1,"shared":{},"objects":[{"values":{}}],"selected":0}`,
		"表六为空":   `{"schemaVersion":1,"shared":{},"objects":[{"values":{},"sheets":[]}],"selected":0}`,
		"表六非对象":  `{"schemaVersion":1,"shared":{},"objects":[{"values":{},"sheets":[[]]}],"selected":0}`,
		"选中负数":   `{"schemaVersion":1,"shared":{},"objects":[{"values":{},"sheets":[{}]}],"selected":-1}`,
		"选中越界":   `{"schemaVersion":1,"shared":{},"objects":[{"values":{},"sheets":[{}]}],"selected":1}`,
		"选中非整数":  `{"schemaVersion":1,"shared":{},"objects":[{"values":{},"sheets":[{}]}],"selected":"0"}`,
		"值含NUL":  `{"schemaVersion":1,"shared":{"a":"x\u0000y"},"objects":[{"values":{},"sheets":[{}]}],"selected":0}`,
		"值超长":    `{"schemaVersion":1,"shared":{"a":"` + strings.Repeat("字", maxValueRunes+1) + `"},"objects":[{"values":{},"sheets":[{}]}],"selected":0}`,
	}
	if _, _, _, err := normalizeContent(mustContent(base)); err != nil {
		t.Fatalf("基础样例应有效: %v", err)
	}
	if _, _, _, err := normalizeContent([]any{}); !errors.Is(err, errInvalidInput) {
		t.Fatal("根内容必须是对象")
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := normalizeContent(mustContent(raw)); !errors.Is(err, errInvalidInput) {
				t.Fatalf("应拒绝，实际 %v", err)
			}
		})
	}
}

func TestNormalizeContentBounds(t *testing.T) {
	object := map[string]any{"values": map[string]any{}, "sheets": []any{map[string]any{}}}
	makeObjects := func(count int) []any {
		items := make([]any, count)
		for index := range items {
			items[index] = object
		}
		return items
	}
	if _, _, _, err := normalizeContent(map[string]any{"schemaVersion": json.Number("1"), "shared": map[string]any{}, "objects": makeObjects(maxObjects), "selected": json.Number("0")}); err != nil {
		t.Fatalf("上限 100 个对象应允许: %v", err)
	}
	if _, _, _, err := normalizeContent(map[string]any{"schemaVersion": json.Number("1"), "shared": map[string]any{}, "objects": makeObjects(maxObjects + 1), "selected": json.Number("0")}); !errors.Is(err, errInvalidInput) {
		t.Fatal("应拒绝超过 100 个对象")
	}
	sheets := make([]any, maxSheets+1)
	for index := range sheets {
		sheets[index] = map[string]any{}
	}
	if _, _, _, err := normalizeContent(map[string]any{"schemaVersion": json.Number("1"), "shared": map[string]any{}, "objects": []any{map[string]any{"values": map[string]any{}, "sheets": sheets}}, "selected": json.Number("0")}); !errors.Is(err, errInvalidInput) {
		t.Fatal("应拒绝超过 100 张表六")
	}
	shared := make(map[string]any)
	for index := range 100 {
		shared[fmt.Sprintf("field_%03d", index)] = strings.Repeat("数", maxValueRunes)
	}
	if _, _, _, err := normalizeContent(map[string]any{"schemaVersion": json.Number("1"), "shared": shared, "objects": []any{object}, "selected": json.Number("0")}); !errors.Is(err, errInvalidInput) {
		t.Fatal("应拒绝规范序列化后超过 2 MiB 的内容")
	}
}

func TestStrictJSONParserRejectsAmbiguousInput(t *testing.T) {
	invalid := []string{
		`{"schemaVersion":1,"schemaVersion":1}`,
		`{"a":1,"a":{"b":1}}`,
		`{"a":1} {"b":2}`,
		`{"a":[1,2]`,
		`{"a":NaN}`,
		`{"a":"unterminated}`,
	}
	for _, raw := range invalid {
		if _, err := parseJSONObject([]byte(raw)); !errors.Is(err, errInvalidInput) {
			t.Errorf("应拒绝歧义 JSON %q，实际 %v", raw, err)
		}
	}
	invalidUTF8 := []byte{0x7b, 0x22, 0x61, 0x22, 0x3a, 0x22, 0xff, 0x22, 0x7d}
	if _, err := parseJSONObject(invalidUTF8); !errors.Is(err, errInvalidInput) {
		t.Fatal("应拒绝非 UTF-8 输入")
	}
}

func TestRequestDigestSeparatesFields(t *testing.T) {
	one := requestFingerprint{Action: actionSave, TaskID: "task", ExpectedRevision: 1, Source: "manual", ChangeSummary: "a", ResourceVersion: "v1", ContentDigest: "0123"}
	oneDigest, err := requestDigest(one)
	if err != nil {
		t.Fatal(err)
	}
	two := one
	two.ExpectedRevision = 2
	twoDigest, _ := requestDigest(two)
	if oneDigest == twoDigest {
		t.Fatal("修订或动作等语义字段不同必须得到不同请求摘要")
	}
	repeat, _ := requestDigest(one)
	if repeat != oneDigest {
		t.Fatal("相同请求摘要必须稳定")
	}
}
