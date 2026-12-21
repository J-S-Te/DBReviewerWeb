package dataset

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"strings"
	"testing"

	"grade-business/internal/privacy"
)

// TestOriginalText 验证原文逐字保存，静态加密不会改变原文，未选证据和内部字段不出库。
func TestOriginalText(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p, err := privacy.NewProtector(key, bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx := privacy.WithProtector(t.Context(), p)
	raw := "合成单位 A <原文>\n第二行  001"
	c := candidate{Kind: "issue", Title: "内部标题", Outcome: "ISSUE", Evidence: []evidence{
		{Quote: "未选证据", Pages: []int{2}}, {Quote: raw, Pages: []int{3}, Status: "OK"},
	}}
	value, err := sealCandidate(ctx, c)
	if err != nil || strings.Contains(value, "合成单位") {
		t.Fatalf("原文静态保护失效 %v", err)
	}
	var back candidate
	if openCandidate(t.Context(), value, &back) == nil {
		t.Fatal("缺密钥却读取成功")
	}
	if err = openCandidate(ctx, value, &back); err != nil {
		t.Fatal(err)
	}
	l := label{Approved: true, Verdict: "clear", Reason: "事实相容", Selected: []int{1}}
	m, err := example("report", "sft", back, l)
	if err != nil || strings.Contains(m.line, "内部标题") || strings.Contains(m.line, "未选证据") {
		t.Fatalf("导出字段错误 %v", err)
	}
	var result struct{ Messages []message }
	var quotes []struct{ ID, Quote string }
	if json.Unmarshal([]byte(m.line), &result) != nil || len(result.Messages) != 3 || json.Unmarshal([]byte(result.Messages[1].Content), &quotes) != nil || len(quotes) != 1 || quotes[0].Quote != raw || quotes[0].ID != "E1" {
		t.Fatal("训练原文或引用未对齐")
	}
	if pair, err := example("report", "dpo", back, l); err != nil || pair.line != "" {
		t.Fatal("单侧证据不应生成偏好对")
	}
}

// TestEvidenceRouting 覆盖四态、定位、显式历史意见、执行缺口、盲审和矛盾证据的约束。
func TestEvidenceRouting(t *testing.T) {
	for _, e := range []evidence{
		{Quote: "内容", Pages: []int{1}, Status: "CONFLICT"}, {Quote: "内容", Pages: []int{1}, Status: "UNRESOLVED"},
		{Quote: "内容", Pages: []int{0}}, {Quote: "内容", Pages: []int{1}, Status: "unverifiable"},
		{Quote: "内容", Location: "表一"}, {Pages: []int{1}},
	} {
		if usable(e) {
			t.Fatal("接受无效引文")
		}
	}
	ev := evidence{Quote: "事实甲", Pages: []int{1}}
	c := candidate{Kind: "issue", Prior: "CONFIRMED", Evidence: []evidence{ev, ev}}
	if c.lane("blind") != "blind" || c.lane("train") != "verify" {
		t.Fatal("复核队列错误")
	}
	l := label{Verdict: "issue", Selected: []int{0, 1}, Reason: "同一事实直接矛盾"}
	if validateLabel(task{Item: c, CanLabel: true}, &l) == nil {
		t.Fatal("重复引文被视作矛盾")
	}
	c.Prior = "checked"
	if c.lane("train") != "coverage" {
		t.Fatal("已核验被视为业务意见")
	}
	c.Prior = ""
	c.Kind = "gap"
	if c.lane("dev") != "supplement" {
		t.Fatal("缺口进入裁决队列")
	}
}
