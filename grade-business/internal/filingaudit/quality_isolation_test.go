package filingaudit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestQualityWindowObjectIsolation 用途 确认不同对象既不共享请求正文，也不会互借证据。
// 参数 t 为本机回环审核测试上下文。
// 返回值 无。
func TestQualityWindowObjectIsolation(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "甲业务") == strings.Contains(string(body), "乙业务") {
			t.Error("单个窗口必须只含对应报告")
		}
		io.WriteString(w, visualCompletionFixture(`{"findings":[{"category":"text","type":"spelling_error","message":"错词","wrong":"挡案","correct":"档案","evidence":[{"fileName":"报告.docx","location":"正文段落","quote":"挡案甲业务"}]}]}`))
	}))
	defer server.Close()
	config := defaultDeepSeekConfig()
	config.SemanticQuality = true
	model := newDeepSeek(config, "fake")
	model.endpoint = server.URL
	docs := []Document{auditFixture(report, "报告.docx", "挡案甲业务"), auditFixture(report, "报告.docx", "乙业务")}
	docs[0].ScopeID, docs[1].ScopeID = "a", "b"
	review, err := model.ReviewQuality(t.Context(), docs)
	if err != nil || calls.Load() != 2 || review.Dropped != 1 || len(review.Findings) != 1 || review.Findings[0].Evidence[0].ScopeID != "a" {
		t.Fatalf("不同报告必须独立验收，调用 %d 次，结果 %+v，错误 %v", calls.Load(), review, err)
	}
}

// TestQualityLocationAndIdentity 用途 验证同文案不同原件独立审批且顺序不影响问题身份。
// 参数 t 为合成质量意见上下文。
// 返回值 无。
func TestQualityLocationAndIdentity(t *testing.T) {
	a := Evidence{AttachmentID: "a", ScopeID: "one", FileName: "报告.docx", Location: "第 1 段", Quote: "挡案"}
	b, c, d := a, a, a
	b.ScopeID = "two"
	c.AttachmentID = "b"
	d.Location = "第 2 段"
	var findings []QualityFinding
	for _, ref := range []Evidence{a, b, c, d, a} {
		findings = append(findings, QualityFinding{Category: "text", Type: "spelling_error", Severity: "advisory", Message: "错词", Wrong: "挡案", Correct: "档案", Evidence: []Evidence{ref}})
	}
	got := mergeQualityFindings(findings)
	if len(got) != 4 {
		t.Errorf("四处实填应保留，仅同一原件同位置的重复结果合并，得到 %d 条", len(got))
	}
	items := BuildAuditConclusions(&Coverage{Quality: &QualityReview{Findings: findings[:4]}}, nil)
	ids := map[string]bool{}
	for _, item := range items {
		ids[item.ID] = true
	}
	if len(ids) != 4 {
		t.Errorf("不同出处共用了审批身份，共有 %d 个 ID", len(ids))
	}
	another := findings[0]
	another.Wrong, another.Correct = "存诸", "存储"
	another.Evidence = []Evidence{a}
	another.Evidence[0].Quote = another.Wrong
	review := &QualityReview{Findings: []QualityFinding{findings[0], another}}
	if got := BuildAuditConclusions(&Coverage{Quality: review}, nil); len(got) != 2 {
		t.Errorf("同段不同错词不能被合并，得到 %d 条", len(got))
	}
	x := QualityFinding{Category: "classification", Type: "fact_conflict", Message: "等级矛盾", Evidence: []Evidence{a, b}}
	y := x
	y.Evidence = []Evidence{b, a}
	y.Message = "保护级别相互矛盾"
	if x.ConclusionID() != y.ConclusionID() {
		t.Error("证据顺序及意见措辞不应改变事实身份")
	}
}

// TestQualityStrictCitationAnchor 用途 阻止质量引文回退到其他附件、歧义位置或伪段号。
// 参数 t 为脱敏合成引用测试上下文。
// 返回值 无。
func TestQualityStrictCitationAnchor(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "a", FileName: "甲.docx", Lines: wordLines([]string{"唯一前段", "术语错误", "术语错误", "某标准编号", "版本不匹配"})}
	other := auditFixture(report, "乙.docx", "另一处专有引用")
	docs := []Document{doc, other}
	for _, quote := range []string{"唯一前段", "某标准编号版本不匹配"} {
		ref := Evidence{FileName: doc.FileName, AttachmentID: "other", Quote: quote}
		if _, ok := bindQualityEvidence(ref, docs, "citation_error", ""); ok {
			t.Errorf("不可借用另一附件的证据 %s", quote)
		}
	}
	for _, quote := range []string{"术语错误", "另一处专有引用"} {
		if _, ok := bindQualityEvidence(Evidence{FileName: doc.FileName, Location: "第 90 段", Quote: quote}, docs, "citation_error", ""); ok {
			t.Errorf("不应采信 %s", quote)
		}
	}
	ref := Evidence{FileName: doc.FileName, Location: "第 90 段", Quote: "某标准编号版本不匹配"}
	got, ok := bindQualityEvidence(ref, docs, "citation_error", "")
	if !ok || got.Location != doc.Lines[3].Location {
		t.Errorf("连续跨行引用应定位真实起始行，得到 %+v", got)
	}
}

// TestQualityResumeOnlyUnfinishedWindows 用途 核对失败窗口续审、成功空回执持久化及内容失效。
// 参数 t 为合成回执及本机假供应商测试上下文。
// 返回值 无。
func TestQualityResumeOnlyUnfinishedWindows(t *testing.T) {
	config := defaultDeepSeekConfig()
	config.SemanticQuality = true
	model := newDeepSeek(config, "fake")
	var calls atomic.Int32
	var recovered atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if !recovered.Load() && strings.Contains(string(body), "待重试") {
			io.WriteString(w, visualCompletionFixture("invalid"))
			return
		}
		io.WriteString(w, visualCompletionFixture(`{"findings":[]}`))
	}))
	defer server.Close()
	model.endpoint = server.URL
	docs := []Document{auditFixture(report, "报告.docx", strings.Repeat("审核内容", 550), strings.Repeat("待重试", 700))}
	first, err := model.ReviewQuality(t.Context(), docs)
	if err == nil || first.Status != "partial" {
		t.Fatal("模拟错误未生效")
	}
	raw, _ := json.Marshal(first)
	if strings.Contains(string(raw), "审核内容") {
		t.Fatal("回执泄漏窗口原文")
	}
	var prior QualityReview
	if err := json.Unmarshal(raw, &prior); err != nil {
		t.Fatal(err)
	}
	if len(prior.CompletedWindows) != 1 {
		t.Fatal("空结果的已完成窗口必须可续用")
	}
	recovered.Store(true)
	calls.Store(0)
	done, err := model.ReviewQualityResuming(t.Context(), docs, &prior)
	encoded, _ := json.Marshal(done)
	if err != nil || done.Status != "complete" || calls.Load() != 1 || strings.Contains(string(encoded), "completedWindows") {
		t.Fatalf("仅应补审失败窗口，得到 %d 次，%v", calls.Load(), err)
	}
	docs[0].Lines[0].Text = strings.Repeat("另一文本", 550)
	calls.Store(0)
	_, err = model.ReviewQualityResuming(t.Context(), docs, &prior)
	if err != nil || calls.Load() != 2 {
		t.Fatalf("窗口正文变化后不可复用，得到 %d 次，%v", calls.Load(), err)
	}
}
