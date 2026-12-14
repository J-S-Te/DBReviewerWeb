package filingaudit

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// SealObservation 保存本机识别的红印印文、页坐标和物理页。
type SealObservation struct {
	Page       int        `json:"page"`
	BBox       [4]float64 `json:"bbox"`
	Text       string     `json:"text,omitempty"`
	DurationMS int64      `json:"durationMs,omitempty"`
}

// sealScopePrompt 让旧版完整目录协议保留规则 ID，同时跳过非 PDF 的签章业务核验。
const sealScopePrompt = "实体印章、盖章及签章只核查原始文件或归档成员格式为 PDF 的材料。Word 等电子稿不检查实体印章，不生成缺章或查验印章待核事项。协议要求为非 PDF 返回 seals 时使用 manual 和【本件无对应内容】，由服务端按文件格式登记不适用。"

const electronicSealMessage = "当前材料为非 PDF 电子稿，实体印章在提交盖章 PDF 扫描件时核验。"

// IsPDFSealMaterial 用途 按实际原件或归档成员格式判断实体印章是否适用。
// 参数 fileName 为原始材料名称或归档成员路径。
// 返回值 原件扩展名为 PDF 时为真。
func IsPDFSealMaterial(fileName string) bool {
	return strings.EqualFold(path.Ext(fileName), ".pdf")
}

// sealFormatResult 用途 从材料格式生成确定的不适用规则回执。
// 参数 docs 为同批备案材料。
// 返回值 没有可核章的 PDF 且已识别到电子稿时返回不适用回执。
func sealFormatResult(docs []Document) (Result, bool) {
	result := Result{RuleID: "seals", Status: "not_applicable", Message: electronicSealMessage}
	for _, doc := range docs {
		if doc.Kind != form && doc.Kind != report {
			continue
		}
		if IsPDFSealMaterial(doc.FileName) {
			return Result{}, false
		}
		if doc.FileName != "" {
			result.Evidence = append(result.Evidence, doc.evidenceAt("", ""))
		}
	}
	return result, len(result.Evidence) > 0
}

// HasSealFormatProof 用途 验收由材料格式本身证明的不适用结论。
// 参数 result 为带有已识别原件的签章规则回执。
// 返回值 所有依据均为已知非 PDF 原件时为真。
func HasSealFormatProof(result Result) bool {
	return result.RuleID == "seals" && result.Status == "not_applicable" &&
		result.Message == electronicSealMessage && len(result.Evidence) > 0 &&
		!slices.ContainsFunc(result.Evidence, func(ref Evidence) bool {
			return ref.FileName == "" || IsPDFSealMaterial(ref.FileName)
		})
}

// sealEvidenceApplies 用途 按原件归属核对签章回执、缺口或问题的适用性。
// 参数 docs、refs 为本批实际材料及当前记录指向的依据。
// 返回值 有 PDF 依据时为真；没有具体归属时按整批材料判断。
func sealEvidenceApplies(docs []Document, refs []Evidence) bool {
	if len(docs) == 0 {
		return true
	}
	known := false
	for _, ref := range refs {
		if ref.FileName != "" {
			known = true
			if IsPDFSealMaterial(ref.FileName) {
				return true
			}
		}
	}
	return !known && slices.ContainsFunc(docs, func(doc Document) bool {
		return (doc.Kind == form || doc.Kind == report) && IsPDFSealMaterial(doc.FileName)
	})
}

// SealTargetPage 用途 优先选取备案表封面或报告结论中的实际署名页，排除附件印章。
// 参数 doc 为原始材料，只有 PDF 参与印章查验。
// 返回值 从 1 起的物理页；无法定位时返回 0，由报告末页策略处理。
func SealTargetPage(doc Document) int {
	if !IsPDFSealMaterial(doc.FileName) {
		return 0
	}
	if doc.Kind == form {
		return 1
	}
	ref, _ := semanticSealTextAnchor(doc, "report_seal")
	if ref.PDFAnchor.Normalized.Page > 0 {
		return ref.PDFAnchor.Normalized.Page
	}
	if ref.PDFAnchor.Page > 0 {
		return ref.PDFAnchor.Page
	}
	return evidencePageNumber(ref.Location)
}

// PlanLocalSealChecks 用途 在确认证据与单位一致时发布可定位的签章回执。
// 参数 docs、unit 为当前对象的 PDF 原件和可信备案单位。
// 返回值 仅包含获得红章和属名双重依据的确定性回执。
func PlanLocalSealChecks(docs []Document, unit Unit) []AuditSubcheck {
	name := comparable(unit.Name)
	if utf8.RuneCountInString(name) < 4 {
		return nil
	}
	var checks []AuditSubcheck
	for _, doc := range docs {
		if !IsPDFSealMaterial(doc.FileName) || len(doc.SealObservations) == 0 || (doc.Kind != form && doc.Kind != report) {
			continue
		}
		check := initialSealSubcheck(doc)
		if check.Status == "issue_found" {
			continue
		}
		page := SealTargetPage(doc)
		index := slices.IndexFunc(doc.SealObservations, func(stamp SealObservation) bool {
			return stamp.Page > 0 && (page == 0 || stamp.Page == page) && strings.Contains(comparable(stamp.Text), name)
		})
		if index < 0 {
			continue
		}
		stamp := doc.SealObservations[index]
		ref := doc.evidenceAt(fmt.Sprintf("第 %d 页", stamp.Page), unit.Name)
		ref.Kind = "image"
		ref.PDFAnchor.Normalized = PDFNormalizedEvidenceAnchor{Page: stamp.Page, BBox: stamp.BBox}
		check.Status, check.Message = "checked", "已定位红色印章，印文与备案单位一致"
		check.target, check.Evidence = ref, []Evidence{ref}
		checks = append(checks, check)
	}
	return checks
}

// sealFormatGapApplies 用途 判断当前材料是否仍需展示签章覆盖缺口。
// 参数 gap、docs 为记录的签章缺口和同批原件。
// 返回值 非签章缺口及仍有适用 PDF 的缺口返回真。
func sealFormatGapApplies(gap CoverageGap, docs []Document) bool {
	return (gap.SubcheckRuleID != "seals" && gap.visualRule != "seals" && gap.Reason != locatedSealMessage) ||
		sealEvidenceApplies(docs, []Evidence{{FileName: gap.FileName}})
}

// applySealFormatCoverage 用途 清除历史电子稿签章待核，并按原件登记电子稿不适用。
// 参数 coverage、docs 为覆盖账本和同批原件。
// 返回值 无，仍适用的 PDF 签章回执保留。
func applySealFormatCoverage(coverage *Coverage, docs []Document) {
	if coverage == nil || len(docs) == 0 {
		return
	}
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.RuleID == "seals" && (item.Status == "not_applicable" ||
			!sealEvidenceApplies(docs, append(slices.Clone(item.Evidence), item.target)))
	})
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return !sealFormatGapApplies(gap, docs)
	})
	for _, doc := range docs {
		if (doc.Kind == form || doc.Kind == report) && doc.FileName != "" && !IsPDFSealMaterial(doc.FileName) {
			coverage.Subchecks = append(coverage.Subchecks, initialSealSubcheck(doc))
		}
	}
}

// PublishLocalSealChecks 用途 让正式用章结论引用已核实红章，清除同份原件的旧视觉待核。
// 参数 checks、coverage、docs 为终态规则、覆盖账本和同版材料。
// 返回值 无。PDF 的确证缺章或未核实事项独立保留。
func PublishLocalSealChecks(checks []Result, coverage *Coverage, docs []Document) {
	if coverage == nil {
		return
	}
	gapCount := len(coverage.Gaps)
	applySealFormatCoverage(coverage, docs)
	defer func() {
		if gapCount > 0 && len(coverage.Gaps) == 0 && len(coverage.ContractGaps) == 0 && len(coverage.ReadGaps) == 0 &&
			!slices.ContainsFunc(coverage.RuleExecutions, func(execution RuleExecution) bool {
				return execution.Status == "execution_failed"
			}) {
			coverage.Status = "complete"
		}
	}()
	if skipped, ok := sealFormatResult(docs); ok {
		for i := range checks {
			if checks[i].RuleID == "seals" {
				checks[i] = skipped
			}
		}
		for i := range coverage.RuleExecutions {
			if coverage.RuleExecutions[i].RuleID == "seals" {
				coverage.RuleExecutions[i].Status = "not_applicable"
			}
		}
		return
	}
	verified := make(map[materialKey][]Evidence)
	for _, item := range coverage.Subchecks {
		if item.RuleID == "seals" && item.Status == "checked" && item.Message == "已定位红色印章，印文与备案单位一致" {
			verified[item.target.materialKey()] = item.Evidence
		}
	}
	if len(verified) == 0 {
		return
	}
	coverage.Subchecks = slices.DeleteFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.RuleID == "seals" && item.Status == "insufficient_evidence" &&
			(item.Key == "filing_cover_seal" || item.Key == "report_seal") && len(verified[item.target.materialKey()]) != 0
	})
	coverage.Gaps = slices.DeleteFunc(coverage.Gaps, func(gap CoverageGap) bool {
		return len(verified[materialKey{gap.AttachmentID, gap.FileName, gap.ScopeID}]) != 0 &&
			(gap.SubcheckRuleID == "seals" || gap.visualRule == "seals" || gap.Reason == locatedSealMessage)
	})
	if slices.ContainsFunc(docs, func(doc Document) bool {
		return (doc.Kind == form || doc.Kind == report) && IsPDFSealMaterial(doc.FileName) && len(verified[doc.materialKey()]) == 0
	}) {
		return
	}
	if slices.ContainsFunc(coverage.Subchecks, func(item AuditSubcheck) bool {
		return item.RuleID == "seals" && item.Status != "checked" && item.Status != "not_applicable"
	}) {
		return
	}
	for i := range checks {
		check := &checks[i]
		if check.RuleID != "seals" || check.Status == "fail" || slices.ContainsFunc(check.findings, func(item reviewFinding) bool {
			return item.Kind == "defect" || item.Kind == "cross_defect"
		}) {
			continue
		}
		check.Status, check.Message, check.findings = "pass", "已定位红色印章，印文与备案单位一致。", nil
		for _, doc := range docs {
			check.Evidence = appendUniqueTopologyEvidence(check.Evidence, verified[doc.materialKey()]...)
		}
		for i := range coverage.RuleExecutions {
			if coverage.RuleExecutions[i].RuleID == check.RuleID {
				coverage.RuleExecutions[i].Status = "checked"
			}
		}
	}
}
