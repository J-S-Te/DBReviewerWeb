package filingaudit

import (
	"slices"
	"testing"
	"time"
)

// TestLocalSealPublicationRequiresMatchedStamp 用途 验证本机印文与备案单位一致后带坐标通过。
// 参数 t 为报告结尾、备案表封面和合成 OCR 回执的测试上下文。
// 返回值 无，异名印文误通过或同原件重复待核时失败。
func TestLocalSealPublicationRequiresMatchedStamp(t *testing.T) {
	unit := Unit{Name: "示例市数据中心"}
	docs := []Document{{AttachmentID: "one", FileName: "备案表.pdf", Kind: form},
		{AttachmentID: "two", FileName: "报告.pdf", Kind: report}}
	for i := range docs {
		docs[i].SealObservations = []SealObservation{{Page: 1, Text: unit.Name, BBox: [4]float64{.2, .3, .4, .5}}}
	}
	checks := []Result{{RuleID: "seals", Status: "manual", Message: locatedSealMessage}}
	coverage := &Coverage{Subchecks: PlanLocalSealChecks(docs, unit)}
	PublishLocalSealChecks(checks, coverage, docs)
	if checks[0].Status != "pass" || len(checks[0].Evidence) != 2 || checks[0].Evidence[0].PDFAnchor.Normalized.Page != 1 {
		t.Fatalf("印文核对未发布双侧原件坐标：%+v", checks[0])
	}
	docs[1].SealObservations[0].Text = "其他责任单位"
	checks[0].Status = "manual"
	coverage.Subchecks = PlanLocalSealChecks(docs, unit)
	PublishLocalSealChecks(checks, coverage, docs)
	if checks[0].Status != "manual" {
		t.Fatal("另外一个单位的印章不能使整条用章规则通过")
	}
}

// TestSealApplicabilityByOriginalFormat 用途 验证规则、首版、模型计划和视觉候选使用同一原件格式条件。
// 参数 t 为 PDF、旧 Word、DOCX 与归档成员的合成材料测试上下文。
// 返回值 无，非 PDF 触发签章核验或 PDF 跳过签章核验时失败。
func TestSealApplicabilityByOriginalFormat(t *testing.T) {
	unit := Unit{Name: "示例市数据中心"}
	for _, tc := range []struct {
		kind, key, filename string
		pdf                 bool
	}{
		{form, "filing_cover_seal", "备案表.PDF", true},
		{report, "report_seal", "材料.zip/报告.pdf", true},
		{form, "filing_cover_seal", "备案表.doc", false},
		{report, "report_seal", "报告.docx", false},
		{form, "filing_cover_seal", "备案表.docx", false},
	} {
		t.Run(tc.filename, func(t *testing.T) {
			image := Image{Approved: true, RuleID: "seals", Location: "已定位图像", Data: []byte("synthetic")}
			doc := Document{AttachmentID: "material", Kind: tc.kind, FileName: tc.filename, Images: []Image{image},
				Lines:            []Line{{Location: "第 1 页", Text: "用章状态：未盖章"}},
				SealObservations: []SealObservation{{Page: 1, Text: unit.Name}}}
			docs := []Document{doc}
			want := "not_applicable"
			if tc.pdf {
				want = "insufficient_evidence"
			}
			coverage, _ := InitialPreparedAuditReview(docs, nil)
			if !slices.ContainsFunc(coverage.Subchecks, func(check AuditSubcheck) bool {
				return check.RuleID == "seals" && check.Key == tc.key && check.Status == want
			}) {
				t.Errorf("首版签章回执应为 %s", want)
			}
			expected := "not_applicable"
			if tc.pdf {
				expected = "fail"
			}
			if !slices.ContainsFunc(Evaluate(docs, unit, time.Now()), func(check Result) bool {
				return check.RuleID == "seals" && check.Status == expected
			}) {
				t.Errorf("本地用章结论应为 %s", expected)
			}
			registered := false
			for _, spec := range checkpointRegistry {
				if spec.CheckpointID == tc.key {
					registered = true
					if semanticApplicable(spec, semanticObject{documents: docs}, unit) != tc.pdf {
						t.Errorf("模型检查点 %s 的格式适用性错误", tc.key)
					}
				}
			}
			if !registered {
				t.Fatal("签章检查点未登记")
			}
			file := reviewedDocument{doc: doc, checks: []Result{{RuleID: "seals", Status: "manual"}}}
			if got := len(pendingVisualImages(file)); (got > 0) != tc.pdf {
				t.Errorf("签章视觉候选数为 %d", got)
			}
		})
	}
}

// TestMixedSealPublicationPreservesPDFReview 用途 验证终审删除 Word 旧签章待核，保留同批 PDF 的待核。
// 参数 t 为同一批次一份备案 Word 和一份报告 PDF 的测试上下文。
// 返回值 无，跨格式错误吸收待核或重复展示 Word 待核时失败。
func TestMixedSealPublicationPreservesPDFReview(t *testing.T) {
	word := Document{AttachmentID: "form", Kind: form, FileName: "备案表.docx"}
	pdf := Document{AttachmentID: "report", Kind: report, FileName: "报告.pdf"}
	stale := AuditSubcheck{RuleID: "seals", Key: "filing_cover_seal", Status: "issue_found", Message: "旧回执：未盖章"}
	setFieldOccurrence(&stale, word, "")
	coverage := &Coverage{Subchecks: []AuditSubcheck{stale, initialSealSubcheck(pdf)}}
	for _, doc := range []Document{word, pdf} {
		coverage.addKind(GapKindVisualUnverified, doc, "第 2 页", "签章图像待核", "seals", "")
	}
	checks := []Result{{RuleID: "seals", Status: "manual"}}
	PublishLocalSealChecks(checks, coverage, []Document{word, pdf})
	if len(coverage.Gaps) != 1 || coverage.Gaps[0].AttachmentID != pdf.AttachmentID {
		t.Errorf("PDF 待核应独立保留，签章缺口数 %d", len(coverage.Gaps))
	}
	old := Issue{RuleID: "seals", Status: "confirmed", Message: "旧回执：未盖章", Evidence: []Evidence{word.evidenceAt("第 1 段", "未盖章")}}
	for _, card := range BuildAuditConclusions(coverage, []Issue{old}, word, pdf) {
		if card.Reason == old.Message {
			t.Error("历史 Word 签章结论进入批注")
		}
	}

	docs := []Document{word}
	checks = retainSemanticLocalChecks(docs, Unit{}, nil)
	if !slices.ContainsFunc(checks, func(check Result) bool {
		return check.RuleID == "seals" && check.Status == "not_applicable"
	}) {
		t.Fatal("语义计划跳过后，终态仍须保留签章不适用回执")
	}
	coverage = &Coverage{Status: "partial", RuleExecutions: []RuleExecution{{RuleID: "seals", Status: "execution_failed"}}}
	coverage.addKind(GapKindVisualUnverified, word, "第 1 段", "签章图像待核", "seals", "")
	PublishLocalSealChecks(checks, coverage, docs)
	if coverage.Status != "complete" || len(coverage.Gaps) != 0 || coverage.RuleExecutions[0].Status != "not_applicable" {
		t.Fatal("唯一的电子稿签章缺口核销后应恢复完整覆盖")
	}
}

// TestSealOnOtherPageDoesNotCloseSignature 用途 确认封面与报告落款不会被附件上的同名印章核销。
// 参数 t 为包含落款页和附件页的测试上下文。
// 返回值 无，误通过时失败。
func TestSealOnOtherPageDoesNotCloseSignature(t *testing.T) {
	unit := Unit{Name: "合成市数据中心"}
	doc := Document{AttachmentID: "file", FileName: "材料.pdf", Kind: report, Lines: []Line{
		{Location: "第 4 页", Text: "R14 最终安全保护等级"},
		{Location: "第 5 页", Text: unit.Name + "（盖章）"},
		{Location: "第 8 页", Text: "附录"},
	}, SealObservations: []SealObservation{{Page: 8, Text: unit.Name}}}
	if SealTargetPage(doc) != 5 {
		t.Fatal("应识别中间页的有效署名")
	}
	if len(PlanLocalSealChecks([]Document{doc}, unit)) != 0 {
		t.Error("附件印章核销了报告")
	}
	doc.SealObservations[0].Page = 5
	if len(PlanLocalSealChecks([]Document{doc}, unit)) != 1 {
		t.Error("落款页印文未核销")
	}
	doc.Kind = form
	if len(PlanLocalSealChecks([]Document{doc}, unit)) != 0 {
		t.Error("内页印章核销了封面")
	}
}
