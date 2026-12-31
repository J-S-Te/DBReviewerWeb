package dataset

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAppendixBinding 验证正式解析必须绑定来源、契约版本、闭合字段与有效物理页。
func TestAppendixBinding(t *testing.T) {
	var p publication
	p.Contract = "dbdp-report-v2"
	p.Meta.Source = strings.Repeat("1", 64)
	p.Meta.Total = 3
	p.Meta.Version = "2.3"
	f := fact{"核查原文", "OK", []int{1, 3}}
	base := record{Section: "D.1", Category: "安全计算环境", Requirement: f, Object: f, Control: f, Indicator: f, Result: f, Compliance: fact{"符合", "OK", []int{3}}}
	read := func(r record, sha string) ([]candidate, error) {
		p.Records = []record{r}
		raw, _ := json.Marshal(p)
		return appendixTasks(raw, sha)
	}
	if _, err := read(base, strings.Repeat("2", 64)); err == nil {
		t.Fatal("未拒绝摘要错配")
	}
	p.Meta.Version = "2.2"
	if _, err := read(base, p.Meta.Source); err == nil {
		t.Fatal("未拒绝过低版本")
	}
	p.Meta.Version = "3.0"
	if _, err := read(base, p.Meta.Source); err == nil {
		t.Fatal("未拒绝不兼容主版本")
	}
	p.Meta.Version = "2.9"
	if rows29, err := read(base, p.Meta.Source); err != nil || len(rows29) != 1 || rows29[0].lane("train") != "expert" {
		t.Fatalf("未兼容 2.9 契约版本：%v", err)
	}
	p.Meta.Version = "2.3"
	rows, err := read(base, p.Meta.Source)
	if err != nil || len(rows) != 1 || len(rows[0].Evidence) != 6 || rows[0].lane("train") != "expert" {
		t.Fatal("无法完整映射记录")
	}
	item := task{Item: rows[0], Kind: "appendix", Stage: "open", CanLabel: true}
	l := label{Verdict: "clear", Reason: "事实相容", Selected: []int{0, 1, 2, 3, 4}}
	if validateLabel(item, &l) == nil {
		t.Fatal("未选齐六字段也能裁决")
	}
	l.Selected = append(l.Selected, 5)
	if validateLabel(item, &l) != nil {
		t.Fatal("完整选择未通过")
	}
	for _, bad := range []fact{{"结果", "", []int{1}}, {"结果", "BLANK", []int{1}}, {"结果", "CONFLICT", []int{1}}, {"结果", "UNRESOLVED", []int{1}}, {"", "OK", []int{1}}, {"结果", "OK", []int{0}}, {"结果", "OK", []int{4}}, {"结果", "OK", nil}} {
		r := base
		r.Result = bad
		if got, e := read(r, p.Meta.Source); e != nil || len(got) != 1 || got[0].lane("train") != "supplement" {
			t.Fatal("未隔离不完整记录", bad)
		}
	}
	base.Seam = "UNRESOLVED_SEAM"
	if got, e := read(base, p.Meta.Source); e != nil || got[0].lane("train") != "supplement" {
		t.Fatal("跨页未决")
	}
}

// TestPackProvenance 检查复核包保留原文缺省状态，拒绝冲突、重复分组、缺字段和夹带的标签。
func TestPackProvenance(t *testing.T) {
	z := 0
	r := packRow{CandidateID: "a", Task: "appendix_d_consistency", Source: "S", Category: "安全计算环境", Section: "D.1", RecordIndex: &z, Fields: map[string]fact{}}
	for _, key := range fieldKeys {
		r.Fields[key] = fact{"原文", "", []int{1}}
	}
	idx, _ := json.Marshal(map[string]material{"S": {SHA: strings.Repeat("a", 64), Parsed: strings.Repeat("b", 64), Pages: 1}})
	raw := func() []byte { v, _ := json.Marshal(r); return v }
	g, e := parsePack(raw(), idx)
	if e != nil || len(g) != 1 || len(g[0].tasks) != 1 || g[0].tasks[0].Evidence[0].Status != "" {
		t.Fatal("复核包状态丢失")
	}
	d, _ := groupDigest(g[0])
	g[0].tasks[0].Key = "another-source"
	if other, _ := groupDigest(g[0]); d == other {
		t.Fatal("不同来源键误合并")
	}
	if _, e = parsePack(append(append(raw(), '\n'), raw()...), idx); e == nil {
		t.Fatal("重复分组")
	}
	r.TrainingApproved = true
	if _, e = parsePack(raw(), idx); e == nil {
		t.Fatal("外部许可")
	}
	r.TrainingApproved = false
	r.Fields[fieldKeys[1]] = fact{"原文", "CONFLICT", []int{1}}
	if _, e = parsePack(raw(), idx); e == nil {
		t.Fatal("忽略冲突")
	}
	delete(r.Fields, fieldKeys[1])
	if _, e = parsePack(raw(), idx); e == nil {
		t.Fatal("缺字段")
	}
}

// TestTeacherRejectsUnboundQuote 验证教师开关、非回环明文地址和伪造引文均被拦截。
func TestTeacherRejectsUnboundQuote(t *testing.T) {
	t.Setenv("DATASET_TEACHER_MODEL", "test")
	t.Setenv("DATASET_TEACHER_ENABLED", "false")
	t.Setenv("DATASET_TEACHER_URL", "https://example.invalid")
	if _, ok := configuredTeacher(); ok {
		t.Fatal("默认关闭")
	}
	t.Setenv("DATASET_TEACHER_ENABLED", "true")
	t.Setenv("DATASET_TEACHER_URL", "http://example.invalid")
	if _, ok := configuredTeacher(); ok {
		t.Fatal("非本机明文")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": message{"assistant", `{"verdict":"clear","reason":"事实相容","citations":[{"id":0,"quote":"未出现的引文"}]}`}}}})
	}))
	defer server.Close()
	example := task{CanLabel: true, Stage: "open", Item: candidate{Evidence: []evidence{{Quote: "原文", Pages: []int{1}}}}}
	if _, err := askTeacher(context.Background(), teacherConfig{Endpoint: server.URL}, "test", "核对", teacherInput(example), example); err != teacherFailed {
		t.Fatal("伪造引文未拦截")
	}
}
