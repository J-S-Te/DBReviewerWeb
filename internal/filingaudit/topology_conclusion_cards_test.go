package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestPublishTopologyCardsFoldsOnlySameImage 用途 验证已互证原图只留下逐设备主卡片。
// 参数 t 为两个原图、同图独立数量缺陷及待核占位的测试上下文。
// 返回值 无。
func TestPublishTopologyCardsFoldsOnlySameImage(t *testing.T) {
	doc := Document{AttachmentID: "report", ScopeID: "object-a", FileName: "报告.docx", Kind: report}
	image := doc.evidenceAt("第 11 段 · 内嵌图像 image1.png", "边界防火墙")
	image.Kind, image.VisualRegionID = "image", "region-1"
	other := image
	other.Location, other.VisualRegionID = "第 11 段 · 内嵌图像 image2.png", "region-2"
	crop := image
	crop.VisualRegionID = "alternate-crop"
	imageLocation := image
	imageLocation.Kind, imageLocation.VisualRegionID, imageLocation.Quote = "image_location", "", ""
	prose := doc.evidenceAt("第 10 段", "互联网接入区部署边界防火墙")
	items := []AuditConclusion{
		{ID: "wording", Conclusion: "pending", CheckKey: topologyVisualWordingField,
			Reason: "结构边界需核实", RuleIDs: []string{"assets"}, Evidence: []Evidence{image, prose}},
		{ID: "scope", Conclusion: "pending", CheckKey: topologyAssetCountField,
			Title: "拓扑资产数量的核验范围", Reason: "部分设备数量缺少正文说明",
			RuleIDs: []string{"assets"}, Evidence: []Evidence{imageLocation}},
		{ID: "identity", Conclusion: "pending", CheckKey: topologyAssetIdentityField,
			Reason: topologyUnmatchedReviewText("核心交换机"), RuleIDs: []string{"assets"}, Evidence: []Evidence{image}},
		{ID: "other", Conclusion: "pending", CheckKey: topologyVisualWordingField,
			RuleIDs: []string{"assets"}, Evidence: []Evidence{other}},
		{ID: "crop", Conclusion: "pending", CheckKey: topologyVisualWordingField,
			RuleIDs: []string{"assets"}, Evidence: []Evidence{crop}},
		{ID: "confirmed", Conclusion: "defect", CheckKey: topologyAssetCountField,
			RuleIDs: []string{"assets"}, Evidence: []Evidence{image, prose}},
	}
	checks := []Result{{RuleID: "assets", TopologyComparisons: []TopologyComparison{
		{Status: "matched", Field: topologyAssetIdentityField, Subject: "边界防火墙", Evidence: []Evidence{image, prose}},
	}}}
	got := consolidateTopologyConclusionCards(items, checks)
	var ids []string
	for _, item := range got {
		ids = append(ids, item.ID)
	}
	if !slices.Equal(ids, []string{"scope", "other", "crop", "confirmed"}) ||
		!strings.Contains(got[0].Reason, "结构边界需核实") {
		t.Fatalf("应只折叠同图待核并保留原因，实际：%+v", got)
	}
}

// TestPublishTopologyCardsRequiresImagePair 用途 验证仅 OCR、图像定位及无报告引文时保留待核。
// 参数 t 为没有读出图文互证的测试上下文。
// 返回值 无。
func TestPublishTopologyCardsRequiresImagePair(t *testing.T) {
	ref := Evidence{AttachmentID: "report", FileName: "报告.docx",
		Location: "第 11 段 · 内嵌图像 image1.png", Kind: "image", VisualRegionID: "region-1", Quote: "边界防火墙"}
	items := []AuditConclusion{
		{ID: "scope", Conclusion: "pending", CheckKey: topologyAssetCountField,
			Title: "拓扑资产数量的核验范围", RuleIDs: []string{"assets"}, Evidence: []Evidence{ref}},
		{ID: "wording", Conclusion: "pending", CheckKey: topologyVisualWordingField,
			RuleIDs: []string{"assets"}, Evidence: []Evidence{ref}},
	}
	checks := []Result{{RuleID: "assets", TopologyComparisons: []TopologyComparison{
		{Status: "pending", Subject: "边界防火墙", Evidence: []Evidence{ref}},
	}}}
	if got := consolidateTopologyConclusionCards(items, checks); len(got) != 2 {
		t.Fatalf("缺少正文实证时仍需保留图文待核，实际：%+v", got)
	}
}

// TestPublishTopologyCardsPromotesOnlyVerifiedImage 用途 验证缺少原范围卡时沿用有原图的待核标识。
// 参数 t 为两次裁切和一个未携带裁切标识的复核卡测试上下文。
// 返回值 无。
func TestPublishTopologyCardsPromotesOnlyVerifiedImage(t *testing.T) {
	image := Evidence{AttachmentID: "report", FileName: "报告.docx",
		Location: "第 11 段 · 内嵌图像 image1.png", Kind: "image", VisualRegionID: "a", Quote: "核心交换机"}
	text := Evidence{AttachmentID: "report", FileName: "报告.docx",
		Location: "第 10 段", Quote: "业务区部署核心交换机"}
	unknown := image
	unknown.Kind, unknown.Quote, unknown.VisualRegionID = "image_location", "", ""
	crop := image
	crop.VisualRegionID = "b"
	checks := []Result{{RuleID: "assets", TopologyComparisons: []TopologyComparison{
		{Status: "matched", Subject: "核心交换机", Evidence: []Evidence{image, text}},
		{Status: "matched", Subject: "核心交换机", Evidence: []Evidence{crop, text}},
	}}}
	items := []AuditConclusion{
		{ID: "verified", Conclusion: "pending", CheckKey: topologyVisualWordingField,
			RuleIDs: []string{"assets"}, Evidence: []Evidence{image}},
		{ID: "unknown", Conclusion: "pending", CheckKey: topologyVisualWordingField,
			RuleIDs: []string{"assets"}, Evidence: []Evidence{unknown}},
	}
	got := consolidateTopologyConclusionCards(items, checks)
	if len(got) != 2 || got[0].ID != "verified" || got[0].Title != topologyScopeCardTitle ||
		got[0].CheckKey != topologyAssetCountField || got[1].CheckKey != topologyVisualWordingField {
		t.Fatalf("应只升级能够唯一定位的原图卡，实际：%+v", got)
	}
}

// TestBuildAuditConclusionsWithResultsPublishesTopologyScope 用途 验证预审入口发布同图主卡片。
// 参数 t 为覆盖账本、逐条问题与同一张已核拓扑图的测试上下文。
// 返回值 无。
func TestBuildAuditConclusionsWithResultsPublishesTopologyScope(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report}
	image := doc.evidenceAt("第 11 段 · 内嵌图像 image1.png", "边界防火墙")
	image.Kind, image.VisualRegionID = "image", "region-1"
	text := doc.evidenceAt("第 10 段", "互联网接入区部署边界防火墙")
	coverage := &Coverage{Subchecks: []AuditSubcheck{{
		RuleID: "assets", Key: topologyAssetCountField, Title: topologyScopeCardTitle,
		ScopeKey: "diagram-scope", Status: "insufficient_evidence",
		Message: "部分设备数量缺少正文说明", Evidence: []Evidence{image},
	}}}
	issues := []Issue{{ID: "wording", RuleID: "assets", CheckKey: topologyVisualWordingField,
		Status: "pending", Message: "结构边界需核实", Evidence: []Evidence{image, text}}}
	checks := []Result{{RuleID: "assets", TopologyComparisons: []TopologyComparison{
		{Field: topologyAssetIdentityField, Subject: "边界防火墙", Status: "matched", Evidence: []Evidence{image, text}},
	}}}
	got := BuildAuditConclusionsWithResults(coverage, issues, checks, doc)
	if len(got) != 1 || got[0].Title != topologyScopeCardTitle ||
		!strings.Contains(got[0].Reason, issues[0].Message) || len(got[0].Evidence) != 2 {
		t.Fatalf("预审应发布同图主卡并保留双边依据：%+v", got)
	}
	if len(coverage.Subchecks) != 1 || len(checks[0].TopologyComparisons) != 1 {
		t.Fatal("发布归并不应移除逐项核验回执")
	}
}

// TestFailedImageAbsorbsOnlyDependentCount 用途 同图失败收拢数量占位，保留独立证据及其他图。
// 参数 t 为合成批次的测试上下文。
// 返回值 无，丢失失败原因、跨图合并或吞掉业务差异时失败。
func TestFailedImageAbsorbsOnlyDependentCount(t *testing.T) {
	ref := Evidence{AttachmentID: "a", Kind: "image_location", Location: "第 5 段 · 内嵌图像 a.png"}
	failure := AuditConclusion{ID: "vision", Conclusion: "pending", CheckKey: "report_topology_scope", RuleIDs: []string{"assets"}, Evidence: []Evidence{ref}, Reason: "视觉模型调用失败，输出截断"}
	count := AuditConclusion{ID: "count", Conclusion: "pending", CheckKey: topologyAssetCountField, Title: topologyScopeCardTitle, RuleIDs: []string{"assets"}, Evidence: []Evidence{ref}, Reason: "暂无可复核的同设备、同范围图文数量证据"}
	count.Evidence = slices.Clone(count.Evidence)
	count.Evidence[0].VisualRegionID = "unique-crop"
	other := count
	ref.AttachmentID = "b"
	other.ID, other.Evidence = "other", []Evidence{ref}
	got := consolidateTopologyConclusionCards([]AuditConclusion{count, other, failure}, nil)
	if len(got) != 2 || got[0].ID != "other" || got[1].ID != "vision" || !strings.Contains(got[1].Reason, "截断") || !strings.Contains(got[1].Reason, "数量") {
		t.Fatalf("同图失败与缺证应合并 %+v", got)
	}
	count.Conclusion = "defect"
	if len(consolidateTopologyConclusionCards([]AuditConclusion{count, failure}, nil)) != 2 {
		t.Fatal("独立缺陷被合并")
	}
}

// TestCombinedOperationDatesKeepBothSides 用途 同对象投运待核只发一张卡且不能覆盖定级日期或其他对象。
// 参数 t 为测试上下文。
// 返回值 无，丢失定位、跨对象误并或仍有重复时失败。
func TestCombinedOperationDatesKeepBothSides(t *testing.T) {
	a := AuditConclusion{owner: "A", Conclusion: "pending", RuleIDs: []string{"classification_date"},
		ID: "a", CheckKey: "core_commission_date", Reason: "待核实定级报告的实填投入运行日期及原件坐标",
		Evidence: []Evidence{{AttachmentID: "form", Location: "第 12 段", Quote: "2024年1月1日"}}}
	b := a
	b.ID, b.CheckKey = "b", "report_commission_date"
	b.Reason = "定级报告中的实际投入运行日期尚未核实"
	b.Evidence = []Evidence{{AttachmentID: "report", Location: "第 5 段", Quote: "本年完成建设"}}
	other := b
	other.ID, other.owner = "c", "B"
	defect := a
	defect.ID, defect.Conclusion, defect.CheckKey = "d", "defect", "core_classification_date"
	got := deduplicateConclusionsByFact([]AuditConclusion{a, b, other, defect})
	if len(got) != 3 || len(got[0].Evidence) != 2 || got[1].owner != "B" || got[2].Conclusion != "defect" {
		t.Fatalf("同对象双边投运日期未正确归并 %+v", got)
	}
}
