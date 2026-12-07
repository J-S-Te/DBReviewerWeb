package filingaudit

import (
	"fmt"
	"slices"
	"strings"
)

const topologyAssetLocationField = "topology_asset_location"

type topologyVisionAsset struct {
	DeviceID     string     `json:"device_id"`
	DiagramName  string     `json:"diagram_name"`
	DiagramQuote string     `json:"diagram_quote"`
	DiagramZone  string     `json:"diagram_zone"`
	ReportName   string     `json:"report_name"`
	ReportZone   string     `json:"report_zone"`
	Report       aiCitation `json:"report"`
}

// targetTopologyAssets 用途 对视觉转录中的具体设备逐项执行名称、数量和部署区域比对。
// 参数 job、assets 为同一物理拓扑图、当前 R02 原文索引及模型转录。
// 返回值 独立的设备结论。待核的一项不影响同设备或同包的其他已核项。
func targetTopologyAssets(job targetVisionJob, assets []topologyVisionAsset) []AuditSubcheck {
	if len(assets) > 40 {
		return nil
	}
	index := indexPreparedSources(job.sources)
	var checks []AuditSubcheck
	for _, asset := range assets {
		for _, check := range compareTargetTopologyAsset(job, asset, index) {
			if !slices.ContainsFunc(checks, func(old AuditSubcheck) bool {
				return old.Key == check.Key && old.ScopeKey == check.ScopeKey && old.Message == check.Message
			}) {
				checks = append(checks, check)
			}
		}
	}
	return checks
}

// compareTargetTopologyAsset 用途 从图像转录与真实正文建立一对同设备原件依据。
// 参数 job、asset、index 为当前图像、读出的设备及同报告可引用正文。
// 返回值 有证据的设备子项，证据不能建立对应关系时保留原有人工复核。
func compareTargetTopologyAsset(job targetVisionJob, asset topologyVisionAsset,
	index map[string]preparedSource,
) []AuditSubcheck {
	diagramName := strings.TrimSpace(asset.DiagramName)
	if !specificTargetAssetName(diagramName) || len([]rune(asset.DiagramQuote)) > 200 ||
		!containsTopologyAssetSubject(asset.DiagramQuote, diagramName) {
		return nil
	}
	image := job.doc.evidenceAt(job.image.Location, evidenceQuote(asset.DiagramQuote))
	image.Kind, image.VisualRegionID = "image", visualRegionID(job.image)
	source, ok := index[asset.Report.SourceID]
	quote, exact := semanticQuoteSpan(source.Prompt.Text, asset.Report.Quote)
	subject, sameID := targetAssetIdentity(asset, quote)
	if (!ok || !exact || subject == "") && asset.DeviceID == "" {
		if seat, found := targetSeatReport(job, asset.DiagramName); found {
			asset.ReportName, quote = seat.Quote, seat.Quote
			source.Ref, ok, exact = seat, true, true
			subject = seat.Quote
		}
	}
	if !ok || !exact || source.Ref.Kind != "" || source.Ref.materialKey() != job.doc.materialKey() || subject == "" {
		pending := reviewFinding{Kind: "pending", Source: "local_rules", Field: topologyAssetIdentityField,
			Subject: diagramName, DiagramAssetName: diagramName, Evidence: []Evidence{image},
			Text: "图中设备「" + diagramName + "」未能与 R02 中的同一设备可靠对应，请核对原图和正文。"}
		return []AuditSubcheck{targetAssetSubcheck(job.doc, "设备名称 · "+diagramName, pending)}
	}

	prose := source.Ref
	prose.Quote = evidenceQuote(quote)
	refs := []Evidence{image, prose}
	if len(pairedTopologyAssetEvidence(refs, subject)) != 2 &&
		targetAssetNameKey(asset.DiagramName) != targetAssetNameKey(asset.ReportName) {
		return nil
	}
	return targetAssetChecks(job.doc, asset, subject, sameID, refs)
}

// targetAssetIdentity 用途 确认设备在双方具有同一型号编号或可核对的同类名称。
// 参数 asset、quote 为原图读取和已经校验到 R02 的连续引文。
// 返回值 设备标识及是否有同一明确编号，缺少绑定时标识为空。
func targetAssetIdentity(asset topologyVisionAsset, quote string) (string, bool) {
	diagramName, reportName := strings.TrimSpace(asset.DiagramName), strings.TrimSpace(asset.ReportName)
	if !specificTargetAssetName(reportName) || !containsTopologyAssetSubject(quote, reportName) {
		return "", false
	}
	id := strings.TrimSpace(asset.DeviceID)
	if topologyAssetIdentifier.MatchString(strings.ToLower(id)) && len([]rune(id)) <= 40 &&
		containsTopologyAssetSubject(asset.DiagramQuote, id) && containsTopologyAssetSubject(quote, id) {
		return id, true
	}
	if targetAssetNameKey(diagramName) == targetAssetNameKey(reportName) {
		return reportName, false
	}
	return "", false
}

// targetAssetNameKey 用途 统一已知设备简称与表述差异。
// 参数 name 为图像的实际标签或报告中的设备名称。
// 返回值 保留设备型号的比较键，坐席设备采用同一业务名。
func targetAssetNameKey(name string) string {
	key := topologyLabelKey(topologyLabelText(name))
	if key == "坐席设备" {
		return "坐席"
	}
	return key
}

// targetSeatReport 用途 在模型省略坐席出处时，从同一报告 R02 取得唯一实际设备原句。
// 参数 job、label 为同原件视觉任务和图中的短标签。
// 返回值 精确匹配的坐席设备引用。不同原文段落均出现时留待核对。
func targetSeatReport(job targetVisionJob, label string) (Evidence, bool) {
	var ref Evidence
	if targetAssetNameKey(label) != "坐席" {
		return ref, false
	}
	for _, source := range job.sources {
		if source.Ref.materialKey() != job.doc.materialKey() || source.Ref.Kind != "" ||
			source.Ref.Location == "" {
			continue
		}
		quote, found := topologyLabelQuote(source.Prompt.Text, "坐席设备")
		if !found {
			continue
		}
		if ref.Location != "" && ref.Location != source.Ref.Location {
			return Evidence{}, false
		}
		ref, ref.Quote = source.Ref, quote
	}
	return ref, ref.Location != ""
}

// specificTargetAssetName 用途 拒绝使用空名称、通用图例或过长叙述作为具体设备。
// 参数 name 为图像转录或 R02 检查项中声明的设备名称。
// 返回值 可用作设备资产的具体名称时为真。
func specificTargetAssetName(name string) bool {
	return len([]rune(name)) >= 2 && len([]rune(name)) <= 48 &&
		!slices.Contains([]string{"设备", "设备组", "网络设备", "服务器", "节点", "网络", "资产", "拓扑"}, comparable(name))
}

// targetAssetChecks 用途 分别对同一设备的名称、台数及部署位置作出独立结论。
// 参数 doc、asset、subject、sameID、refs 为原件、转录、设备标识、编号是否同一及双边出处。
// 返回值 每项独立的已核值、差异或部分范围待核。
func targetAssetChecks(doc Document, asset topologyVisionAsset, subject string, sameID bool,
	refs []Evidence,
) []AuditSubcheck {
	name := reviewFinding{Kind: "checked", Source: "local_rules", Field: topologyAssetIdentityField,
		Subject: subject, DiagramAssetName: asset.DiagramName, DescriptionAssetName: asset.ReportName, Evidence: refs,
		Text: "拓扑图和 R02 均记载设备「" + asset.ReportName + "」。"}
	if targetAssetNameKey(asset.DiagramName) != targetAssetNameKey(asset.ReportName) {
		name = verifyTopologyAssetName(name, pairedTopologyAssetEvidence(refs, subject))
	}
	checks := []AuditSubcheck{targetAssetSubcheck(doc, "设备名称 · "+subject, name)}
	count := reviewFinding{Field: topologyAssetCountField, Subject: asset.ReportName, Evidence: refs}
	if diagramOK, reportOK := targetAssetHasNumber(refs[0], asset.ReportName), targetAssetHasNumber(refs[1], asset.ReportName); diagramOK || reportOK {
		count = verifyTopologyAssetCount(count, refs)
		checks = append(checks, targetAssetSubcheck(doc, "设备数量 · "+subject, count))
	}
	if position, ok := targetAssetLocation(asset, subject, sameID, refs); ok {
		checks = append(checks, targetAssetSubcheck(doc, "设备部署位置 · "+subject, position))
	}
	return checks
}

// targetAssetHasNumber 用途 识别确有一侧原文写明设备数量的资产。
// 参数 ref、subject 为当前一侧的原件摘录与设备名称。
// 返回值 能读取带单位和对象归属的单一数量时为真。
func targetAssetHasNumber(ref Evidence, subject string) bool {
	_, ok := topologyAmountFromQuote(ref.Quote, subject)
	return ok
}

// targetAssetLocation 用途 比较同一设备在双方明确记载的部署范围。
// 参数 asset、subject、sameID、refs 为设备转录、标识、编号对应状态与图文各侧出处。
// 返回值 有证据的部署结论，设备编号不清时不把不同区域中的同名设备判成冲突。
func targetAssetLocation(asset topologyVisionAsset, subject string, sameID bool,
	refs []Evidence,
) (reviewFinding, bool) {
	if !targetAssetZoneInQuote(refs[0].Quote, asset.DiagramName, asset.DiagramZone) ||
		!targetAssetZoneInQuote(refs[1].Quote, asset.ReportName, asset.ReportZone) {
		return reviewFinding{}, false
	}
	same := comparable(asset.DiagramZone) == comparable(asset.ReportZone)
	if !same && !sameID {
		return reviewFinding{}, false
	}
	finding := reviewFinding{Kind: "checked", Source: "local_rules", Field: topologyAssetLocationField, Subject: subject, Evidence: refs}
	if same {
		finding.Text = fmt.Sprintf("设备「%s」在拓扑图和 R02 均部署于%s。", subject, asset.ReportZone)
	} else {
		finding.Kind = "defect"
		finding.Text = fmt.Sprintf("同一设备「%s」部署位置不一致，图中为%s，R02 为%s。", subject, asset.DiagramZone, asset.ReportZone)
	}
	return finding, true
}

// targetAssetZoneInQuote 用途 确认设备和部署区域位于同一连续语句。
// 参数 quote、device、zone 为具体引文、设备名称和区域实际名称。
// 返回值 可定位且未跨其他语句借用区域名时为真。
func targetAssetZoneInQuote(quote, device, zone string) bool {
	return topologyObservedZoneName.MatchString(zone) &&
		slices.ContainsFunc(topologyQuantityClauses(quote), func(clause string) bool {
			return containsTopologyAssetSubject(clause, device) && containsTopologyAssetSubject(clause, zone)
		})
}

// targetAssetSubcheck 用途 为各设备值保留稳定的物理范围和双方出处。
// 参数 doc、title、finding 为报告、业务子项标题和已核发现。
// 返回值 可在不同设备、不同字段间保持独立的终审回执。
func targetAssetSubcheck(doc Document, title string, finding reviewFinding) AuditSubcheck {
	finding.CheckKey, finding.Code = finding.Field, "R02"
	out := AuditSubcheck{RuleID: "assets", Key: finding.Field, Title: title, Message: finding.Text,
		Status: subcheckFindingStatus(finding.Kind), Evidence: finding.Evidence, finding: finding}
	setFieldOccurrence(&out, doc, finding.Evidence[0].Location+"\x00"+comparable(finding.Subject)+"\x00"+
		finding.Evidence[len(finding.Evidence)-1].Location)
	out.target = finding.Evidence[0]
	return out
}
