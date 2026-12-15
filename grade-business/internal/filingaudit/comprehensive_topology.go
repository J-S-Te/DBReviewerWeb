package filingaudit

import (
	"slices"
	"strings"
)

// comprehensiveTopology 用途 按原图、设备标识和核对维度汇总明细，不向终审重复发卡。
// 参数 checks 为本批次图文对照与原件定位回执。
// 返回值 按首见顺序排列的独立核对明细，同一位置上的不同图像、不同设备分别保留。
func comprehensiveTopology(checks []AuditSubcheck) []ComprehensiveItem {
	type scope struct {
		image          topologyWarningKey
		field, subject string
	}
	seen := map[scope]int{}
	var rows []ComprehensiveItem
	for _, check := range checks {
		if check.RuleID != "assets" || len(check.Evidence) == 0 {
			continue
		}
		for _, finding := range topologyInventoryFindings([]reviewFinding{check.finding}) {
			if finding.Subject != check.finding.Subject {
				check.Evidence, check.Message = finding.Evidence, finding.Text
			}
			row, ok := topologyDetail(check, finding)
			if !ok {
				continue
			}
			img := row.Evidence[0]
			source := topologyWarningKey{img.materialKey(), img.Location, img.VisualRegionID}
			key := scope{source, row.Key, topologyLabelKey(row.Subject)}
			if prior, ok := seen[key]; ok {
				// 同一张图的确定数量冲突不能被后续概括性回执冲掉。
				if row.Status == "defect" || rows[prior].Status == "checked" && row.Status == "pending" {
					rows[prior] = row
				}
				continue
			}
			seen[key] = len(rows)
			rows = append(rows, row)
		}
	}
	return rows
}

// topologyDetail 用途 分离原图设备名称、数量、位置和网络关系，保留各自真实图文证据。
// 参数 check 为本图核验项，finding 为拆分后的单个设备或原始维度发现。
// 返回值 可回查的明细及是否属于本轮拓扑核验，预登记数量范围仅作为待核依据。
func topologyDetail(check AuditSubcheck, finding reviewFinding) (ComprehensiveItem, bool) {
	var row ComprehensiveItem
	image := check.Evidence[0]
	planned := image.Kind == "image_location" && check.Key == topologyAssetCountField && check.Status == "insufficient_evidence"
	if image.Location == "" || image.AttachmentID == "" || !topologyImageObservation(image) && !planned {
		return row, false
	}
	subject := topologyDetailSubject(check, finding, image)
	if subject == "" {
		return row, false
	}
	row = ComprehensiveItem{
		Domain: "topology", Key: check.Key, Subject: subject,
		Status: "pending", Message: check.Message, Evidence: []Evidence{image},
	}
	for _, ref := range check.Evidence[1:] {
		if ref.materialKey() == image.materialKey() && ref.Kind == "" && ref.Location != "" && strings.TrimSpace(ref.Quote) != "" {
			row.Evidence = append(row.Evidence, ref)
		}
	}
	if planned || check.Status == "insufficient_evidence" {
		return row, true
	}
	if len(row.Evidence) < 2 {
		row.Message = "缺少同一份报告可定位的 R02 正文依据。"
	} else if check.Status == "issue_found" && check.Key == topologyAssetCountField {
		row.Status = "defect"
	} else if check.Status == "checked" && !check.partial {
		row.Status = "checked"
		if !topologyDetailBacked(row) {
			row.Status = "pending"
			row.Message = "请核对「" + subject + "」在 R02 中的独立依据，设备类别或清单不能证明具体实例及其连线。"
		}
	}
	return row, true
}

// topologyDetailSubject 用途 优先保留稳定设备编号和图中实例名，关系采用原图的实体名称。
// 参数 check 为原核验项，finding 为独立设备记录，image 为可定位图像证据。
// 返回值 当前实例或关系的标识，不属于拓扑主项和可核验维度时为空。
func topologyDetailSubject(check AuditSubcheck, finding reviewFinding, image Evidence) string {
	subject := check.Title
	switch check.Key {
	case topologyAssetIdentityField, topologyAssetCountField, topologyAssetLocationField:
		if name := finding.Subject; name != "" {
			subject = name
		} else if _, name, ok := strings.Cut(subject, " · "); ok {
			subject = name
		}
		// 设备编号是实例身份，不能被相同的设备种类名覆盖。
		if check.Key == topologyAssetIdentityField && finding.DiagramAssetName != "" &&
			!topologyAssetIdentifier.MatchString(strings.ToLower(finding.Subject)) {
			subject = finding.DiagramAssetName
		}
	case "report_topology_scope":
	case "topology_visual_nodes", "topology_visual_containment":
		subject = image.Quote
	default:
		dimension, ok := strings.CutPrefix(check.Key, "topology_visual_")
		if !ok || topologyVisionDimension(dimension) == "" {
			return ""
		}
		subject = strings.ReplaceAll(image.Quote, "->", "→")
	}
	return subject
}

// topologyDetailBacked 用途 防止同一条笼统说明重复证明多个设备实例或不同连线。
// 参数 row 为图像在首位、同一报告正文在后的独立明细。
// 返回值 实例标识或明确连线在正文中有对应依据时为真，其他维度沿用原验收结论。
func topologyDetailBacked(row ComprehensiveItem) bool {
	switch row.Key {
	case topologyAssetIdentityField:
		if _, ok := topologyExactLabelQuote(row.Evidence[0].Quote, row.Subject); !ok {
			return false
		}
		return slices.ContainsFunc(row.Evidence[1:], func(ref Evidence) bool {
			label, ok := topologyLabelQuote(ref.Quote, row.Subject)
			return ok && positiveDeviceQuote(ref.Quote, label, label)
		})
	case topologyDimensionKey("links"):
		if from, to, ok := strings.Cut(row.Subject, "→"); ok {
			return slices.ContainsFunc(row.Evidence[1:], func(ref Evidence) bool {
				edge := topologyEdge{From: strings.TrimSpace(from), To: strings.TrimSpace(to), Kind: "access"}
				links := parseTopologyLinks(ref.Quote)
				return links.quote(edge.From, edge.To) != "" || edge.reportQuote(links) != ""
			})
		}
	}
	return true
}
