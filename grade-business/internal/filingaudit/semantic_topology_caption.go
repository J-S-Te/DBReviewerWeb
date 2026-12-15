package filingaudit

import (
	"regexp"
	"slices"
	"strings"
)

var textOnlyTopologyCaption = regexp.MustCompile(
	`(?:拓扑图|架构图)[\s（(]*(?:本次|目前|在本包中)?(?:仅|只)(?:有|见到|见|提供|给出|显示)(?:了)?(?:文字)?(?:图题|标题)[\s）)]*`)

// reconcileTopologyCaptionReceipts 用途 用真的原图观察纠正文字包基于图题误写的缺图提示。
// 参数 outcomes、jobs、visuals 为同一对象的文本回执、本轮图像任务及已验收回执。
// 返回值 无。只有原图可唯一归属时替换图题引用，保留正文的未决事项和状态。
func reconcileTopologyCaptionReceipts(outcomes []semanticOutcome, jobs []targetVisionJob, visuals []AuditSubcheck) {
	for _, outcome := range outcomes {
		for i := range outcome.receipts {
			receipt := &outcome.receipts[i]
			result := &receipt.result
			key := receipt.spec.CheckpointID
			if receipt.spec.RuleID != "assets" || (key != "report_equipment_deployment" && !sameTopologyTextTask(key)) ||
				result.Status != "manual" || !strings.HasPrefix(result.Message, "模型提示（待人工核对）：") ||
				len(result.findings) != 0 || !textOnlyTopologyCaption.MatchString(result.Message) {
				continue
			}
			ref, caption := verifiedTopologyCaptionImage(result.Evidence, jobs, visuals)
			if ref.AttachmentID == "" {
				continue
			}
			result.Message = textOnlyTopologyCaption.ReplaceAllString(result.Message, "视觉阶段已读取拓扑原图")
			refs := slices.DeleteFunc(slices.Clone(result.Evidence), func(old Evidence) bool {
				return old.materialKey() == ref.materialKey() && old.Location == caption
			})
			result.Evidence = append([]Evidence{ref}, refs...)
		}
	}
}

// verifiedTopologyCaptionImage 用途 为文字回执寻找唯一同材料且有图文实证的原图。
// 参数 refs、jobs、visuals 为原文字引用、已授权视觉任务和验收回执。
// 返回值 可复查的原图及其对应图题位置，归属不明确时返回空值。
func verifiedTopologyCaptionImage(refs []Evidence, jobs []targetVisionJob, visuals []AuditSubcheck) (Evidence, string) {
	var image Evidence
	var caption string
	for _, job := range jobs {
		if !job.image.Topology || job.doc.Kind != report {
			continue
		}
		for _, ref := range refs {
			if ref.materialKey() != job.doc.materialKey() || !topologyCaptionForImage(job.doc, ref.Location, job.image) {
				continue
			}
			// 先判物理图源，再判是否已取得视觉证据。避免另一候选图未返回时误配。
			if caption != "" || slices.ContainsFunc(refs, func(other Evidence) bool {
				return other.materialKey() != ref.materialKey()
			}) {
				return Evidence{}, ""
			}
			caption = ref.Location
			if index := slices.IndexFunc(visuals, func(item AuditSubcheck) bool {
				return isTargetImageReceipt(item, job.doc, job.image)
			}); index >= 0 {
				image = visuals[index].Evidence[0]
			}
		}
	}
	return image, caption
}

// topologyCaptionForImage 用途 确认 Word 图题附近的唯一内嵌拓扑图就是本轮原图。
// 参数 doc、location、image 为当前报告、文字引用位置和已授权图像。
// 返回值 位置及媒体关系同时相符时为真；两个图占据同一区域时不作推断。
func topologyCaptionForImage(doc Document, location string, image Image) bool {
	caption := slices.IndexFunc(doc.Lines, func(line Line) bool { return line.Location == location })
	if caption < 0 {
		return false
	}
	label := comparable(doc.Lines[caption].Text)
	if !wordTopologyCaption(doc.Lines[caption].Text) &&
		(len([]rune(label)) > 120 || !strings.HasSuffix(label, "拓扑图") && !strings.HasSuffix(label, "架构图")) {
		return false
	}
	candidates := 0
	var matched bool
	for _, offset := range []int{0, -1, 1, -2, 2} {
		index := caption + offset
		if index < 0 || index >= len(doc.Lines) {
			continue
		}
		if offset == -2 || offset == 2 {
			middle := doc.Lines[caption+offset/2]
			if strings.TrimSpace(middle.Text) != "" || len(middle.WordImages) != 0 {
				continue
			}
		}
		line := doc.Lines[index]
		for _, media := range line.TopologyImages {
			candidates++
			matched = matched || visualLocationIncludes(image.Location, line.Location+" · 内嵌图像 "+media)
		}
	}
	return candidates == 1 && matched
}
