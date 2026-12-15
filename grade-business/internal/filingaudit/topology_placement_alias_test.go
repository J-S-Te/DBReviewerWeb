package filingaudit

import (
	"strings"
	"testing"
)

// TestTopologyPlacementAliases 用途 验证同一网络及设备别名的归属保留原文，拒绝换区、换号和否定语境。
// 参数 t 为图文核对上下文。
// 返回值 无。
func TestTopologyPlacementAliases(t *testing.T) {
	job := topologyReceiptFixture("维护人员经由堡垒机接入。业务网络中部署堡垒机、应用服务器02、漏洞防护设备。")
	ref, ok := targetAliasReport(topologyReceiptFixture("运维人员经堡垒机接入。"), "运维堡垒机")
	if !ok || ref.Quote != "堡垒机" {
		t.Error("未识别经设备接入的直接引文")
	}
	for _, row := range []struct {
		parent, name string
		want         bool
	}{
		{"业务网", "运维堡垒机", true}, {"业务网", "应用服务器2", true}, {"业务网", "应用服务器03", false},
		{"业务网", "应用服务器", false}, {"业务网", "WAF", false}, {"生产网", "运维堡垒机", false}, {"业务网（异地）", "运维堡垒机", false},
	} {
		check := topologyContainment(job, row.parent, row.name)
		if (check.Status == "checked") != row.want {
			t.Errorf("%s %s 状态 %s", row.parent, row.name, check.Status)
		}
	}
	for _, text := range []string{"未部署堡垒机。", "人员未经堡垒机接入。", "经堡垒机备份节点接入。"} {
		if _, ok := targetAliasReport(topologyReceiptFixture(text), "运维堡垒机"); ok {
			t.Errorf("误认 %s", text)
		}
	}
}

// TestTopologyGapPreservesOrigin 用途 确认同图名称归并后保留原始核验回执，未读及其他图片仍记技术缺口。
// 参数 t 为原图职责和终审卡片的回归上下文。
// 返回值 无。
func TestTopologyGapPreservesOrigin(t *testing.T) {
	job := topologyReceiptFixture("办公区部署日志审计。")
	var rows []AuditSubcheck
	var findings []reviewFinding
	for _, label := range []string{"日志审计系统", "核心路由器", "接入交换机"} {
		items := compareTargetTopologyAsset(job, topologyVisionAsset{DiagramName: label, DiagramQuote: label}, nil)
		rows = append(rows, items...)
	}
	rows = consolidateTargetAssetReviews(job.doc, rows, job.doc.evidenceAt(job.image.Location, ""))
	for _, row := range rows {
		findings = append(findings, row.finding)
	}
	cov := &Coverage{Status: "complete", Subchecks: rows}
	recordRequiredFieldGaps(cov)
	check := Result{RuleID: "assets", Status: "manual", findings: findings}
	settleTopologyVisualWarnings(&check, cov)
	if len(cov.Gaps) != 1 || cov.classifyReviewGaps() || cov.Gaps[0].ReviewKind != "material" {
		t.Fatalf("有原图观察的待核不应变成缺回执 %d %v", len(cov.Subchecks), cov.Gaps)
	}
	if !strings.Contains(cov.Gaps[0].Reason, "核心路由器") || len(check.TopologyComparisons) != 3 {
		t.Error("丢失具体名称或待核设备")
	}
	gap := cov.Gaps[0]
	gap.Location = "第 18 段 · 内嵌图像 image3.png"
	if gap.reviewKind(cov.Subchecks) != "technical" {
		t.Error("其他图片误核销")
	}
	if cov.Gaps[0].reviewKind(nil) != "technical" {
		t.Error("无回执误核销")
	}
}
