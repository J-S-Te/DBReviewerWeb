package filingaudit

import (
	"slices"
	"testing"
)

// TestMultipleTopologyImagesIndependent 用途 验证多图按原件位置独立送审，静态裁切不排除其他原图。
// 参数 t 为使用合成段落和图片的测试上下文。
// 返回值 无，授权失效、漏图、重复送图或跨图核销时失败。
func TestMultipleTopologyImagesIndependent(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx"}
	first := Image{RuleID: "assets", Topology: true, Location: "第 10 段 · 内嵌图像 a.png", Data: []byte("a")}
	second := Image{RuleID: "assets", Topology: true, Location: "第 20 段 · 内嵌图像 b.png", Data: []byte("b")}
	doc.TargetImages = []Image{first, second, second}
	source := preparedSource{
		Prompt: promptSource{Text: "系统分为业务区和管理区", Metadata: &sourceMetadata{SectionCode: "R02"}},
		Ref:    doc.evidenceAt("第 8 段", "系统分为业务区和管理区"),
	}
	model := newDeepSeek(DeepSeekConfig{IncludeImages: true, VisionModel: "fixture"}, "fixture")
	model.productionSemantic = true
	ctx := WithTargetImageAuthorization(t.Context())
	object := semanticObject{documents: []Document{doc}}
	if jobs := model.planTargetVision(t.Context(), object, []preparedSource{source}); len(jobs) != 0 {
		t.Fatal("未授权的图片不得外发")
	}
	jobs := model.planTargetVision(ctx, object, []preparedSource{source})
	if len(jobs) != 2 || jobs[0].image.Location != first.Location || jobs[1].image.Location != second.Location {
		t.Errorf("两张图应各有一个任务，实际 %d", len(jobs))
	}
	approved := first
	approved.Approved = true
	approved.Location += " · assets 图像区域 (0,0 50×50)"
	object.documents[0].Images = []Image{approved}
	jobs = model.planTargetVision(ctx, object, []preparedSource{source})
	if len(jobs) != 1 || jobs[0].image.Location != second.Location {
		t.Errorf("静态审批仅覆盖首图，实际剩余 %d", len(jobs))
	}
	doc.TargetImages = doc.TargetImages[:2]
	var receipts []AuditSubcheck
	for _, image := range doc.TargetImages {
		receipts = append(receipts, targetImageReceipt(targetVisionJob{doc: doc, image: image}, "report_topology_scope", "分区", "管理区", "核对一致", "", nil, []Evidence{source.Ref}))
	}
	if receipts[0].ScopeKey == receipts[1].ScopeKey {
		t.Error("两张原图应独立登记回执")
	}
	coverage := &Coverage{Subchecks: receipts[:1]}
	model.recordTargetVisionGaps(coverage, []targetVisionJob{{doc: doc, image: second}}, []targetVisionOutcome{{failure: "图像未读出"}})
	if !settleTargetVisionCoverage(coverage, doc) || len(coverage.Gaps) != 2 ||
		!slices.ContainsFunc(coverage.Gaps, func(g CoverageGap) bool { return g.Location == second.Location && g.Reason == "图像未读出" }) {
		t.Errorf("首图应核销已读维度并保留次图失败原因，实际 %+v", coverage.Gaps)
	}
}

// TestDecorationIsNotTopology 用途 验证正文讨论网络结构时，附近装饰图不被当成待核拓扑。
// 参数 t 为合成封面图的测试上下文。
// 返回值 无，错误推断为目标图时失败。
func TestDecorationIsNotTopology(t *testing.T) {
	doc := Document{Kind: report, Lines: []Line{{Location: "第 1 段", WordImages: []string{"logo.png"}}, {Location: "第 2 段", Text: "网络结构按照分区方式建设。"}}}
	if rule, _ := InferImageRole(doc, doc.Lines[0]); rule != "" {
		t.Fatalf("装饰图不属于 %s", rule)
	}
}

// TestTargetImageExtractionGapIdentity 用途 验证重复登记的图像处理失败按原图去重并保留检查点。
// 参数 t 为合成多图回执测试环境。
// 返回值 无，图像归属丢失或重复登记即失败。
func TestTargetImageExtractionGapIdentity(t *testing.T) {
	gap := CoverageGap{SubcheckRuleID: "assets", SubcheckKey: "image_extraction", Location: "第 3 页", Reason: "未完成脱敏"}
	doc := Document{Kind: report, FileName: "报告.docx", AttachmentID: "file", ScopeID: "part", VisualGaps: []CoverageGap{gap, gap}}
	coverage := &Coverage{}
	ref := doc.evidenceAt(gap.Location, "")
	ref.Kind = "image_location"
	recordMaterialCoverage(coverage, doc, BatchResult{}, []Result{{RuleID: "assets", Evidence: []Evidence{ref}}})
	var found []CoverageGap
	for _, item := range coverage.Gaps {
		if item.Kind == GapKindVisualUnverified {
			found = append(found, item)
		}
	}
	if len(found) != 1 || found[0].SubcheckKey != gap.SubcheckKey || found[0].SubcheckRuleID != gap.SubcheckRuleID ||
		found[0].AttachmentID != doc.AttachmentID || found[0].ScopeID != doc.ScopeID || found[0].Location != gap.Location {
		t.Fatalf("图像缺口归属错误 %+v", found)
	}
}
