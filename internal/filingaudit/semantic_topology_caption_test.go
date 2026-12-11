package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestTopologyCaptionReceiptYieldsToSameImageProof 用途 验证拓扑图题待核只能由本轮同图实证纠正。
// 参数 t 为合成文字回执、视觉回执和终审发布测试上下文。
// 返回值 无。
func TestTopologyCaptionReceiptYieldsToSameImageProof(t *testing.T) {
	doc := Document{Kind: report, AttachmentID: "report", ScopeID: "one", FileName: "报告.docx",
		Lines: wordLines([]string{"合成系统在业务区部署防火墙", "", "合成系统网络拓扑图"})}
	doc.Lines[1].TopologyImages = []string{"diagram.png"}
	image := Image{RuleID: "assets", Topology: true, Location: "第 2 段 · 内嵌图像 diagram.png", Data: []byte("image")}
	doc.TargetImages = []Image{image}
	spec := checkpointRegistration{RuleID: "assets", CheckpointID: "report_equipment_deployment", Mode: aiSemantic,
		Bundle: bundleB, Trigger: onReport, ReportCheck: "R02-06"}
	job := semanticJob{docs: []Document{doc}, checks: []checkpointRegistration{spec}, compact: true}
	visionJob := targetVisionJob{doc: doc, image: image}
	text := anchoredFilingLine(doc, doc.Lines[0])
	caption := anchoredFilingLine(doc, doc.Lines[2])
	proof := doc.evidenceAt(image.Location, "防火墙")
	proof.Kind, proof.VisualRegionID = "image", visualRegionID(image)
	const old = "模型提示（待人工核对）：拓扑图仅有图题，无法核验设备数量与分区对应关系。"
	for _, tc := range []struct {
		name, evidenceScope   string
		unreadable, ambiguous bool
		wantCorrected         bool
	}{
		{name: "同图已核", evidenceScope: "one", wantCorrected: true},
		{name: "其他对象的回执", evidenceScope: "two"},
		{name: "视觉未核验", evidenceScope: "one", unreadable: true},
		{name: "两个可能的配图", evidenceScope: "one", ambiguous: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actualVisionJob := visionJob
			if tc.ambiguous {
				actualVisionJob.doc.Lines = slices.Clone(doc.Lines)
				actualVisionJob.doc.Lines[1].TopologyImages = []string{"diagram.png", "other.png"}
			}
			status := "checked"
			if tc.unreadable {
				status = "insufficient_evidence"
			}
			observed := proof
			observed.ScopeID = tc.evidenceScope
			visuals := []AuditSubcheck{{RuleID: "assets", Key: topologyAssetIdentityField, Status: status,
				Evidence: []Evidence{observed, text}}}
			outcomes := []semanticOutcome{{receipts: []semanticReceipt{{spec: spec, result: Result{
				RuleID: spec.RuleID, Status: "manual", CheckKeys: []string{spec.CheckpointID},
				Message: old, Evidence: []Evidence{text, caption},
			}}}}}
			reconcileTopologyCaptionReceipts(outcomes, []targetVisionJob{actualVisionJob}, visuals)
			result := outcomes[0].receipts[0].result
			if !tc.wantCorrected {
				if result.Message != old || result.Evidence[1] != caption {
					t.Fatalf("不能消去尚未取证的图题说明：%+v", result)
				}
				return
			}
			if result.Status != "manual" || strings.Contains(result.Message, "仅有图题") ||
				!strings.Contains(result.Message, "设备数量与分区对应关系") || !slices.Equal(result.Evidence, []Evidence{proof, text}) {
				t.Fatalf("应保留真实未决项并提供原图和正文：%+v", result)
			}
			coverage := &Coverage{}
			checks, err := reconcileSemanticJobs([]semanticJob{job}, outcomes, coverage, true)
			if err != nil {
				t.Fatal(err)
			}
			checks = mergeTargetVisionReceipts(checks, coverage, visuals)
			settleTargetVisionCoverage(coverage, doc)
			issues := PublishTerminalAuditIssues(checks, coverage, []Document{doc})
			cards := BuildAuditConclusionsWithResults(coverage, issues, checks, doc)
			if !slices.ContainsFunc(cards, func(card AuditConclusion) bool {
				return card.CheckKey == spec.CheckpointID && card.Conclusion == "pending" &&
					slices.ContainsFunc(card.Evidence, func(ref Evidence) bool { return ref.Location == image.Location })
			}) || slices.ContainsFunc(cards, func(card AuditConclusion) bool {
				return strings.Contains(card.Reason, "仅有图题")
			}) {
				t.Fatalf("终审必须使用实际原图且不能重新发布图题占位：%+v", cards)
			}
		})
	}
}
