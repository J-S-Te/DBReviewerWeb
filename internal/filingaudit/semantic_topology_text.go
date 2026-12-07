package filingaudit

import (
	"slices"
	"strings"
)

// semanticTopologyTextReceipt 用途 核对模型所指的同报告 OCR 与正文名称，原文可直接比对时由本机补全。
// 参数 spec、job、item、index 为检查点、同对象语义包、模型回执和实际送审出处。
// 返回值 用原图位置和 R02 原句支撑的标签核验，猜测的图形关系不进入本项。
func semanticTopologyTextReceipt(spec checkpointRegistration, job semanticJob, item semanticModelItem,
	index map[string]preparedSource,
) semanticReceipt {
	result := Result{RuleID: spec.RuleID, Status: "manual", CheckKeys: []string{spec.CheckpointID},
		Message: "拓扑图 OCR 标签与报告正文暂未找到同名对应，需核对原件"}
	var preferred []preparedSource
	for _, ref := range item.Evidence {
		cite := aiCitation{SourceID: ref.BlockID, Quote: ref.ExactQuote}
		if source, _, ok := semanticJobCitation(job, spec.RuleID, cite, index); ok {
			preferred = append(preferred, source)
		}
	}
	for _, picture := range job.sources {
		if !isTopologyOCRHint(picture.Ref) || picture.Prompt.Metadata.ObjectID != job.owner {
			continue
		}
		labels, refs := matchedTopologyText(job, picture, slices.Concat(preferred, job.sources))
		if len(labels) > 0 {
			result.Status = "pass"
			result.Message = "已核对拓扑图与报告正文共同出现的名称：" + strings.Join(labels, "、")
			result.Evidence = refs
			break
		}
		result.Evidence = append(result.Evidence, picture.Ref)
	}
	return semanticReceipt{spec: spec, result: result, absent: len(result.Evidence) == 0}
}

// matchedTopologyText 用途 在同一报告 R02 的真实正文中逐字核对当前图像上的具体名称。
// 参数 job、picture、sources 为同对象计划、一个本机转写出处、可选原文和模型优先指出的原文。
// 返回值 核对命中的标签、图像位置及原件正文，未核对的名称不参与结论。
func matchedTopologyText(job semanticJob, picture preparedSource, sources []preparedSource) ([]string, []Evidence) {
	labels := strings.Split(strings.TrimPrefix(picture.Prompt.Text, topologyOCRLabelPrefix), " · ")
	var matched []string
	refs := []Evidence{picture.Ref}
	for _, label := range labels {
		if slices.Contains([]string{"服务器", "分区", "机房", "网络拓扑图", "网段", "区域"}, label) {
			continue
		}
		for _, source := range sources {
			meta := source.Prompt.Metadata
			if meta == nil || meta.ObjectID != job.owner || meta.DocType != report || meta.SectionCode != "R02" ||
				source.Ref.materialKey() != picture.Ref.materialKey() || source.Ref.Kind != "" ||
				!topologyAssetNarrative(source.Prompt.Text) || !containsTopologyAssetSubject(source.Prompt.Text, label) {
				continue
			}
			ref := source.Ref
			quote, found := semanticQuoteSpan(source.Prompt.Text, label)
			if !found {
				continue
			}
			ref.Quote = quote
			if !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
			matched = append(matched, label)
			break
		}
	}
	return matched, refs
}
