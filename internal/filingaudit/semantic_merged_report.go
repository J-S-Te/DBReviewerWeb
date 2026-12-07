package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var mergedReportFacts = map[string]*regexp.Regexp{
	"report_data_categories": regexp.MustCompile(
		`(?:承载的数据|处理的数据|业务数据)(?:主要)?(?:包括|包含|分为)[：:]?[^。；;\n]{2,120}`),
	"report_data_classification": regexp.MustCompile(
		`[^。；;\n，,]{2,100}(?:均为|均属于|均划分为)(?:一般数据|重要数据|核心数据)`),
	"report_data_exchange": regexp.MustCompile(
		`(?:所有数据|全部数据|上述数据)仅[^。；;\n]{2,28}(?:自身|本身)使用[，,](?:与|同)(?:其他|其它)系统(?:不存在|无)数据(?:交换|流转)(?:情况)?`),
}

// mergedReportReceipt 用途 补齐通过原句可确定、但被模型漏掉的合写报告字段回执。
// 参数 spec、job 为当前检查点和本轮已冻结的同对象来源。
// 返回值 精确可定位的报告自身事实。独立的跨文件或证书判断不参与复用。
func mergedReportReceipt(spec checkpointRegistration, job semanticJob) (Result, bool) {
	pattern := mergedReportFacts[spec.CheckpointID]
	var ref Evidence
	switch {
	case pattern != nil:
		for _, source := range job.sources {
			if !semanticTargetSource(spec, source, job.sources) || source.Ref.Kind != "" ||
				source.Prompt.Metadata.ObjectID != job.owner || nonActualProtectionText.MatchString(source.Prompt.Text) {
				continue
			}
			for _, quote := range pattern.FindAllString(source.Prompt.Text, -1) {
				if ref.Quote != "" && comparable(ref.Quote) != comparable(quote) {
					return Result{}, false
				}
				ref = source.Ref
				ref.Quote = quote
			}
		}
	case spec.CheckpointID == "report_interconnection":
		for _, doc := range job.docs {
			if doc.Kind == report {
				ref = mergedReportInterconnection(spec, job, doc)
				break
			}
		}
	}
	if ref.Quote == "" {
		return Result{}, false
	}
	return Result{RuleID: spec.RuleID, Status: "pass", Message: "已核对报告原文所载实填事实",
		CheckKeys: []string{spec.CheckpointID}, Evidence: []Evidence{ref}}, true
}

// mergedReportInterconnection 用途 复用已有实际互联识别，锁定当前报告同章中的明确陈述。
// 参数 spec、job、doc 为互联子项、已送审出处和同对象原件。
// 返回值 唯一事实方向下可定位的原文，正反冲突或只有旁证时返回空值。
func mergedReportInterconnection(spec checkpointRegistration, job semanticJob, doc Document) Evidence {
	claims := reportInterconnectionClaims(doc)
	if (len(claims.present) == 0) == (len(claims.absent) == 0) {
		return Evidence{}
	}
	for _, ref := range slices.Concat(claims.present, claims.absent) {
		for _, src := range job.sources {
			if src.Ref.materialKey() != ref.materialKey() || src.Ref.Location != ref.Location ||
				!strings.Contains(src.Prompt.Text, ref.Quote) || !semanticTargetSource(spec, src, job.sources) {
				continue
			}
			anchored := src.Ref
			anchored.Quote = ref.Quote
			return anchored
		}
	}
	return Evidence{}
}
