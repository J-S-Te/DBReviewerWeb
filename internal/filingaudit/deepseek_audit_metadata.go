package filingaudit

import (
	"context"
	"encoding/json"
	"slices"
)

const (
	visionExtraction = "vision_extraction"
	visionDimension  = "vision_dimension"
	visionValidation = "vision_validation"
	jsonRootRecovery = "json_root_recovery"
)

// withTargetVisionReceipt 用途 在本次整图请求结束后记录实际验收结果，不重新核验或保存原文。
// 参数 ctx 为单图调用上下文，receipt 为该请求同步校验生成的回执。
// 返回值 带原计量观察器的上下文，无观察器时原样返回。
func withTargetVisionReceipt(ctx context.Context, receipt *targetVisionOutcome) context.Context {
	observe, _ := ctx.Value(usageObserverKey).(func(context.Context, Usage))
	if observe == nil {
		return ctx
	}
	return WithUsageObserver(ctx, func(call context.Context, usage Usage) {
		if usage.Trace != nil && usage.Trace.RuleGroup == targetVisionGroup &&
			(usage.Validation == "valid" || usage.Validation == "evidence_needs_review") {
			usage.Trace.captureVisionValidation(receipt)
		}
		observe(call, usage)
	})
}

// captureVisionExtraction 用途 记录原始拓扑数组条数及四个维度的模型声明，分离识别和验收。
// 参数 raw 为本次供应商正文，不摘抄任何标签、引文或扩展字段。
// 返回值 无，证明图不读取实填内容，无法解析时不臆造零条。
func (trace *ModelCallTrace) captureVisionExtraction(raw []byte) {
	if len(trace.RuleIDs) != 1 || trace.RuleIDs[0] != "assets" {
		return
	}
	var fields topologyVisionReceipt
	if json.Unmarshal(compactReplyJSON(raw), &fields) != nil {
		return
	}
	if fields.Devices == nil {
		fields.Devices = fields.Assets
	}
	for _, pair := range []struct {
		array json.RawMessage
		key   string
	}{
		{fields.Devices, topologyAssetIdentityField},
		{fields.Nodes, "topology_visual_nodes"},
		{fields.Zones, topologyDimensionKey("zones")},
		{fields.Boundaries, topologyDimensionKey("boundary")},
		{fields.Connections, topologyDimensionKey("links")},
		{fields.ExternalLinks, topologyDimensionKey("links")},
	} {
		var entries []json.RawMessage
		if json.Unmarshal(pair.array, &entries) == nil && entries != nil {
			trace.recordVisionCount(visionExtraction, pair.key, "observed", "", len(entries))
		}
	}
	for _, item := range decodeVisionItems[topologyVisionItem](fields.Items) {
		if topologyVisionDimension(item.Dimension) != "" {
			trace.recordVisionCount(visionDimension, topologyDimensionKey(item.Dimension), "returned", item.Status, 1)
		}
	}
}

// captureVisionValidation 用途 汇总同一物理调用的有效、待核和差异检查，忽略失败说明原文。
// 参数 receipt 为本机已核验的整图及逐项回执。
// 返回值 无，未生成任何有效检查时仅标记整图未核实。
func (trace *ModelCallTrace) captureVisionValidation(receipt *targetVisionOutcome) {
	if len(trace.RuleIDs) != 1 {
		return
	}
	before := len(trace.Returned)
	if receipt.Status != "" {
		trace.recordVisionCount(visionValidation, receipt.Key, receipt.Status, "", 1)
	}
	for _, detail := range receipt.details {
		trace.recordVisionCount(visionValidation, detail.Key, detail.Status, "", 1)
	}
	if before == len(trace.Returned) {
		trace.recordVisionCount(visionValidation, "", "unresolved", "", 1)
	}
}

// recordVisionCount 用途 按固定回执种类、检查点和状态归并计数，限制台账大小。
// 参数 category、field、status、reported 为回执种类、字段、本机状态及模型自报，count 为条数。
// 返回值 无，未知标识不进入计量台账。
func (trace *ModelCallTrace) recordVisionCount(category, field, status, reported string, count int) {
	row := ModelReviewReceipt{
		RuleID: trace.RuleIDs[0], Field: field, Status: status, ReceiptType: category,
		ReportedStatus: reported, FindingCount: &count,
	}
	if !validVisionMetadata(row) {
		return
	}
	for _, prior := range trace.Returned {
		if prior.ReceiptType == category && prior.Field == field && prior.Status == status &&
			prior.ReportedStatus == reported && prior.FindingCount != nil {
			*prior.FindingCount += count
			return
		}
	}
	if len(trace.Returned) >= maxModelTraceChecks {
		trace.DetailTruncated = true
		return
	}
	trace.Returned = append(trace.Returned, row)
}

// validVisionMetadata 用途 只允许本机定义的视觉分类和状态越过审计边界。
// 参数 row 为候选汇总项。
// 返回值 标识、业务范围和计数符合公开约束时为真。
func validVisionMetadata(row ModelReviewReceipt) bool {
	if row.FindingCount == nil || *row.FindingCount < 0 {
		return false
	}
	switch row.RuleID {
	case "assets":
		switch row.Field {
		case "report_topology_scope", "topology_visual_nodes", "topology_visual_containment",
			"topology_visual_zones", "topology_visual_boundary", "topology_visual_links",
			"topology_visual_deployment",
			topologyAssetIdentityField, topologyAssetLocationField, topologyAssetCountField, "":
		default:
			return false
		}
	case "filing_certificate":
		if !slices.Contains([]string{"cloud_certificate_content", "bigdata_certificate_content", ""}, row.Field) {
			return false
		}
	default:
		return false
	}
	switch row.ReceiptType {
	case visionExtraction:
		return row.RuleID == "assets" && row.Status == "observed" && row.ReportedStatus == ""
	case visionDimension:
		return row.RuleID == "assets" && row.Status == "returned" &&
			slices.Contains([]string{"match", "conflict", "unreadable"}, row.ReportedStatus)
	case visionValidation:
		return row.ReportedStatus == "" &&
			slices.Contains([]string{"checked", "insufficient_evidence", "issue_found", "unresolved"}, row.Status)
	}
	return false
}

// PublicReviewMetadata 用途 为独立审核服务投影安全计数和协议恢复标记，隔离内部来源及原文。
// 参数 无。
// 返回值 只含固定枚举和数量的副本，无可公开回执时返回空列表。
func (trace *ModelCallTrace) PublicReviewMetadata() []ModelReviewReceipt {
	var out []ModelReviewReceipt
	for _, row := range trace.Returned {
		if row.ReceiptType == jsonRootRecovery && row.Status == "recovered" {
			out = append(out, ModelReviewReceipt{ReceiptType: jsonRootRecovery, Status: "recovered"})
		} else if validVisionMetadata(row) {
			out = append(out, ModelReviewReceipt{
				RuleID: row.RuleID, Field: row.Field, ReceiptType: row.ReceiptType,
				Status: row.Status, ReportedStatus: row.ReportedStatus, FindingCount: new(*row.FindingCount),
			})
		}
	}
	return out
}
