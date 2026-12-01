package filingaudit

import (
	"slices"
	"strings"
	"testing"
	"time"

	"grade-business/internal/wordtext"
)

// TestWordCertificateImageStaysInItsRow 用途 验证图片只从相应证明栏取证。
// 参数 t 为包含相邻栏和无关图片的 Word 原件段落。
// 返回值 无。
func TestWordCertificateImageStaysInItsRow(t *testing.T) {
	for _, lines := range [][]Line{
		{{"第 1 段", "03云平台的备案证明"}, {"第 2 段", "附件___"}, {"第 3 段", "移动互联应用场景"}},
		{{"表 5 · 行 12 · 列 2 · 第 1 段", "03云平台的备案证明"},
			{"表 5 · 行 12 · 列 3 · 第 2 段", ""}, {"表 5 · 行 13 · 列 3 · 第 3 段", ""}},
	} {
		images := locatedWordImages(lines, []wordtext.EmbeddedPicture{{Paragraph: 2}, {Paragraph: 3}})
		if len(images) != 1 || images[0].CertificateTechnology != "cloud" ||
			images[0].Location != lines[1].Location || images[0].CertificateSlot != lines[0].Location {
			t.Fatalf("证明只能关联所在栏内的图片：%+v", images)
		}
	}
}

// TestFilingAdoptionUsesCheckedAnswer 用途 核对表四按实际勾选识别两项技术。
// 参数 t 为测试上下文及带勾选标记的合成备案表。
// 返回值 无。
func TestFilingAdoptionUsesCheckedAnswer(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "01 是否采用云计算技术", "□是 ☑否",
		"01 是否采用大数据技术", "□是 ✓否")
	results := EvaluateForReview([]Document{doc}, Unit{}, time.Now())
	if result := results[10]; result.Status != "not_applicable" || len(result.Evidence) != 2 {
		t.Fatalf("两个技术均明确勾选否，应保留两项原文并判不适用：%+v", result)
	}
	doc.Lines[1].Text = "(是 否"
	if result := EvaluateForReview([]Document{doc}, Unit{}, time.Now())[10]; result.Status != "manual" {
		t.Fatalf("读不到选定记号时应待核实：%+v", result)
	}
}

// TestFilingCertificateEmbeddedPicture 用途 防止空白附件名称覆盖原件的内嵌图片。
// 参数 t 为文字可读但未启用模型图像的合成备案表。
// 返回值 无。
func TestFilingCertificateEmbeddedPicture(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "是否采用云计算技术", "☑是 □否",
		"云平台的备案证明", "附件________", "是否采用大数据技术", "□是 ☑否")
	doc.Images = []Image{{Location: "第 4 段", CertificateTechnology: "cloud"}}
	result := EvaluateForReview([]Document{doc}, Unit{}, time.Now())[10]
	if result.Status != "manual" || !strings.Contains(result.Message, "已附内嵌图片") ||
		!slices.ContainsFunc(result.Evidence, func(ref Evidence) bool { return ref.Location == "第 4 段" }) {
		t.Fatalf("已附图片，须定位原件并待核对内容：%+v", result)
	}
	sources, _ := prepareAISources(doc, false)
	_, summary := summarySources([]reviewedDocument{{doc: doc}})
	for _, request := range [][]preparedSource{sources, summary} {
		if !slices.ContainsFunc(request, func(source preparedSource) bool {
			return source.Ref.Location == "第 4 段" && source.Prompt.CertificateTechnology == "cloud" &&
				strings.Contains(source.Prompt.Text, "已附内嵌图片")
		}) {
			t.Fatalf("逐件及汇总都应携带可定位的内嵌图片事实：%+v", request)
		}
	}
}

// TestStructuredCertificatePresenceUsesInlineProof 用途 核对模型误报缺件时复用原件结构证据。
// 参数 t 为表四旧 Word 原件及带缺件误报的结构化输出。
// 返回值 无。
func TestStructuredCertificatePresenceUsesInlineProof(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "云平台的备案证明", "附件________")
	doc.Images = []Image{
		{Location: "第 3 段", CertificateTechnology: "cloud", CertificateSlot: "第 1 段"},
		{Location: "第 4 段", CertificateTechnology: "cloud", CertificateSlot: "第 1 段"},
	}
	sources, _ := prepareAISources(doc, false)
	result := structuredFixture(t, "filing_certificate", "fail", `[
		{"kind":"defect","field":"cloud_certificate_presence","text":"附件名未填，缺少备案证明。",
		"evidence":[{"sourceId":"S1","quote":"云平台的备案证明"}]}
	]`, sources)
	if result.Status == "fail" || len(result.findings) != 1 ||
		result.findings[0].Kind != findingChecked || !strings.Contains(result.Message, "已附内嵌图片") {
		t.Fatalf("原件已有图片，应校正缺件判定：%+v", result)
	}
}

// TestLegacyCertificateResultUsesInlineProof 用途 修正旧式缺件说明并保留真实的内容疑点。
// 参数 t 为本地文字审核及已证实附图的备案表。
// 返回值 无。
func TestLegacyCertificateResultUsesInlineProof(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "云平台的备案证明", "附件________")
	doc.Images = []Image{{Location: "第 3 段", CertificateTechnology: "cloud"}}
	sources, _ := prepareAISources(doc, false)
	index := make(map[string]preparedSource)
	for _, source := range sources {
		index[source.Prompt.ID] = source
	}
	checked := verifiedAIItem(aiItem{RuleID: "filing_certificate", Status: "fail",
		Message:  "【明确缺陷】云平台的备案证明栏附件名称未填。\n【待核实】图片内容与平台归属待核对。",
		Evidence: []aiCitation{{SourceID: "S1", Quote: "云平台的备案证明"}}}, index)
	if checked.Status != "manual" || !strings.Contains(checked.Message, "已附内嵌图片") ||
		!strings.Contains(checked.Message, "图片内容与平台归属待核对") ||
		strings.Contains(checked.Message, "附件名称未填") {
		t.Fatalf("应校正缺件且保留内容核对：%+v", checked)
	}
}

// TestCertificatePresenceAloneCannotVerifyImageContent 用途 区分图片已附与内容已通过。
// 参数 t 为已定位图片但没有送审内容的备案原件。
// 返回值 无。
func TestCertificatePresenceAloneCannotVerifyImageContent(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "云平台的备案证明")
	doc.Images = []Image{{Location: "第 3 段", CertificateTechnology: "cloud"}}
	sources, _ := prepareAISources(doc, false)
	got := structuredFixture(t, "filing_certificate", "pass", `[
		{"kind":"checked","field":"cloud_certificate_content","text":"图片内容一致。",
		"evidence":[{"sourceId":"S2","quote":"云平台的备案证明栏已附内嵌图片。"}]}
	]`, sources)
	if got.Status != "manual" || !strings.Contains(got.Message, "图片内容") {
		t.Fatalf("只有结构证据时应核对图片内容：%+v", got)
	}
}

// TestInlineCertificateDoesNotStandInForAnotherForm 用途 防止一张表的附图抹掉另一张表的缺件。
// 参数 t 为合成的两张表和只引用定级报告的发现。
// 返回值 无。
func TestInlineCertificateDoesNotStandInForAnotherForm(t *testing.T) {
	withImage := auditFixture(form, "甲备案表.doc", "云平台的备案证明")
	withImage.Images = []Image{{Location: "第 3 段", CertificateTechnology: "cloud"}}
	without := auditFixture(form, "乙备案表.doc", "云平台的备案证明")
	reportDoc := auditFixture(report, "定级报告.doc", "未核验另一份证明")
	_, sources := summarySources([]reviewedDocument{{doc: withImage}, {doc: without}})
	for _, doc := range []Document{without, reportDoc} {
		source := aiSource(len(sources)+1, doc, doc.Lines[0].Location)
		source.Prompt.Text = doc.Lines[0].Text
		sources = append(sources, source)
	}
	last := sources[len(sources)-1]
	index := make(map[string]preparedSource)
	for _, source := range sources {
		index[source.Prompt.ID] = source
	}
	last.Ref.Quote = last.Prompt.Text
	finding := reviewFinding{Field: "cloud_certificate_presence", Kind: findingDefect,
		Text: "缺少备案证明", Evidence: []Evidence{last.Ref}}
	if _, ok := verifyCertificateFinding(finding, index); ok {
		t.Fatal("多张备案表时不能用未归属本条发现的图片抵消缺件")
	}
}

// TestCheckedCloudCannotBeNotApplicable 用途 保留明确勾选是的技术及证明适用性。
// 参数 t 为明确采用云计算的备案表及模拟模型输出。
// 返回值 无。
func TestCheckedCloudCannotBeNotApplicable(t *testing.T) {
	doc := auditFixture(form, "备案表.doc", "是否采用云计算技术：☑是 □否", "是否采用大数据技术：□是 ☑否")
	sources, _ := prepareAISources(doc, false)
	check := structuredFixture(t, "filing_certificate", "not_applicable", `[
		{"kind":"checked","field":"cloud_adoption","text":"未采用云计算。",
		"evidence":[{"sourceId":"S1","quote":"是否采用云计算技术：☑是 □否"}]}
	]`, sources)
	if check.Status == "not_applicable" || !strings.Contains(check.Message, "☑是") {
		t.Fatalf("云计算已勾选是，不能判不适用：%+v", check)
	}
}
