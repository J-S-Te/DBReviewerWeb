package filingaudit

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
)

type conclusionSourceIndex struct {
	materials  map[string][]materialKey
	word       wordEvidenceIndex
	pdf        pdfEvidenceIndex
	dataSheets map[materialKey]conclusionDataSheets
}

// conclusionMaterials 用途 统一按附件和原件成员索引来源，供回执合并及终审定位复用。
// 参数 docs 为本批材料。
// 返回值 每个附件下可区分的材料身份列表。
func conclusionMaterials(docs []Document) map[string][]materialKey {
	materials := make(map[string][]materialKey)
	for _, doc := range docs {
		keys := materials[doc.AttachmentID]
		if !slices.Contains(keys, doc.materialKey()) {
			materials[doc.AttachmentID] = append(keys, doc.materialKey())
		}
	}
	return materials
}

// newConclusionSourceIndex 用途 索引终审快照中可独立打开的原件。
// 参数 docs 为当批所有真实材料及来源坐标。
// 返回值 按原件归属和物理位置读取的索引。
func newConclusionSourceIndex(docs []Document) conclusionSourceIndex {
	index := conclusionSourceIndex{materials: conclusionMaterials(docs),
		word: newWordEvidenceIndex(docs), pdf: newPDFEvidenceIndex(docs),
		dataSheets: make(map[materialKey]conclusionDataSheets)}
	for _, doc := range docs {
		if sheets := conclusionDataSheetLocations(doc); len(sheets.positions) > 0 {
			index.dataSheets[redactEvidence(doc.evidenceAt("", "")).materialKey()] = sheets
		}
	}
	return index
}

type conclusionDataSheets struct {
	positions map[string]int
	cells     map[WordEvidenceAnchor]int
}

// conclusionDataSheetLocations 用途 按解析器识别的物理表六顺序标记各张表的实填段格。
// 参数 doc 为原始备案表，包含按各表格行绑定的实际坐标。
// 返回值 同一原件存在多张表六时，返回实际段格与张次索引。
func conclusionDataSheetLocations(doc Document) conclusionDataSheets {
	if doc.Kind != form {
		return conclusionDataSheets{}
	}
	sheets := filingSubcheckTables(doc, 6)
	if len(sheets) < 2 || hasAmbiguousObjectNumbers([]Document{doc}) {
		return conclusionDataSheets{}
	}
	index := conclusionDataSheets{positions: make(map[string]int), cells: make(map[WordEvidenceAnchor]int)}
	add := func(location string, sheet int) {
		if prior := index.positions[location]; prior != 0 && prior != sheet {
			sheet = -1
		}
		index.positions[location] = sheet
	}
	for i, sheet := range sheets {
		for _, row := range sheet.rows {
			for _, cell := range row.Cells {
				if cell.Location == "" {
					continue
				}
				add(cell.Location, i+1)
				if cell.Line >= 0 && cell.Line < len(doc.Lines) &&
					doc.Lines[cell.Line].Location == cell.Location {
					for line := cell.Line + 1; line < cell.End && line < len(doc.Lines); line++ {
						add(doc.Lines[line].Location, i+1)
					}
				}
			}
		}
	}
	for _, line := range doc.Lines {
		sheet, anchor := index.positions[line.Location], originalWordAnchor(line)
		if sheet == 0 || anchor.Table == 0 || anchor.Row == 0 || anchor.Column == 0 {
			continue
		}
		anchor.Paragraph = 0
		if prior := index.cells[anchor]; prior != 0 && prior != sheet {
			sheet = -1
		}
		index.cells[anchor] = sheet
	}
	return index
}

// dataSheetAt 用途 按原件实填段落或格位读取表六顺序，并拦截坐标歧义。
// 参数 ref 为权威原件出处。
// 返回值 已绑定的物理表六；顺序为负数时表示同出处属于多个候选。
func (index conclusionSourceIndex) dataSheetAt(ref Evidence) physicalDataSheet {
	key := ref.materialKey()
	sheets := index.dataSheets[key]
	number := sheets.positions[ref.Location]
	anchor := ref.WordAnchor
	if number == 0 && anchor.Paragraph > 0 {
		number = sheets.positions[fmt.Sprintf("第 %d 段", anchor.Paragraph)]
	}
	if number == 0 {
		number = sheets.cells[WordEvidenceAnchor{Table: anchor.Table, Row: anchor.Row, Column: anchor.Column}]
	}
	return physicalDataSheet{key, number}
}

// physicalDataSheet 用途 确定这一条事实的唯一实际表六，拒绝跨张或有歧义的组合。
// 参数 refs 为证据，locations 为人工已登记的范围。
// 返回值 唯一归属的已定位表六。无法唯一按原件定位时返回零值。
func (index conclusionSourceIndex) physicalDataSheet(refs []Evidence, locations []IssueReviewLocation) physicalDataSheet {
	var found physicalDataSheet
	add := func(ref Evidence) bool {
		sheet := index.dataSheetAt(ref)
		if sheet.number == 0 {
			return true
		}
		if sheet.number < 0 || found.number > 0 && found != sheet {
			return false
		}
		found = sheet
		return true
	}
	for _, ref := range refs {
		if !add(ref) {
			return physicalDataSheet{}
		}
	}
	if found.number > 0 {
		return found
	}
	for _, ref := range locations {
		if !add(ref.Evidence) {
			return physicalDataSheet{}
		}
	}
	return found
}

// dataSheetLabel 用途 让仍独立显示的单张表六问题可按物理张次直接区分。
// 参数 refs 为这一条结论的全部真实出处。
// 返回值 唯一对应一张表时的显示标记。
func (index conclusionSourceIndex) dataSheetLabel(refs []Evidence) string {
	if sheet := index.physicalDataSheet(refs, nil); sheet.number > 0 {
		return fmt.Sprintf("[表六第%d张] ", sheet.number)
	}
	return ""
}

// bind 用途 在比较结论前统一原件身份并补齐可复现的段格与页坐标。
// 参数 refs 为规则、模型、本地计算或覆盖来源的原件引用。
// 返回值 独立的定位副本，查阅摘录不会写入正式引文。
func (index conclusionSourceIndex) bind(refs []Evidence) []Evidence {
	canonical := slices.Clone(refs)
	for i, ref := range canonical {
		if ref.FileName == "" || ref.FileName == ref.AttachmentID {
			for _, key := range index.materials[ref.AttachmentID] {
				if ref.ScopeID == key.scopeID && ref.FileName != key.fileName {
					if canonical[i].FileName != ref.FileName {
						canonical[i].FileName = ref.FileName
						break
					}
					canonical[i].FileName = key.fileName
				}
			}
		}
		if ref.Kind == "math" && canonical[i].FileName != ref.AttachmentID {
			canonical[i].Kind = ""
		}
	}
	canonical = index.pdf.anchor(index.word.anchor(canonical))
	for i, ref := range canonical {
		if ref.Quote == "" && ref.PreviewText == "" && (ref.Kind == "" || ref.Kind == "text") {
			line := index.word[ref.materialKey()][ref.Location]
			canonical[i].PreviewText = boundedEvidenceQuote(line.text, 120)
		}
		canonical[i] = redactEvidence(canonical[i])
	}
	return canonical
}

// bindEvidence 用途 过滤缺少可打开位置也没有原文的字段标签。
// 参数 refs 为各来源声称的原件引用。
// 返回值 保留可定位的证据及真实引文，避免无效引用参与同位置判断。
func (index conclusionSourceIndex) bindEvidence(refs []Evidence) []Evidence {
	return slices.DeleteFunc(index.bind(refs), func(ref Evidence) bool {
		if ref.AttachmentID == "" || ref.HasDirectQuote() || ref.VisualRegionID != "" {
			return false
		}
		word := ref.WordAnchor
		return !hasPhysicalReviewLocation(ref) && word.Table == 0 && word.TableIndex == 0 &&
			ref.PDFAnchor.Normalized.Page == 0
	})
}

// bindLocations 用途 给人工查阅范围补齐坐标和原件上下文。
// 参数 locations 为经服务确认的查阅入口。
// 返回值 保留原有标签的查阅位置，引文仍为空。
func (index conclusionSourceIndex) bindLocations(locations []IssueReviewLocation) []IssueReviewLocation {
	refs := make([]Evidence, 0, len(locations))
	for _, location := range locations {
		ref := location.Evidence
		ref.Quote, ref.HighlightSnippet = "", ""
		refs = append(refs, ref)
	}
	locations = slices.Clone(locations)
	for i, ref := range index.bind(refs) {
		locations[i].Evidence = ref
	}
	return locations
}

// addConclusionNavigation 用途 通过现有原件查阅器恢复缺少证据的检查点入口。
// 参数 result、docs 为收口后的结论与真实原件，index 为已绑定的原件坐标。
// 返回值 无。章节标题仅作为查阅线索，不当作实填原文验收。
func addConclusionNavigation(result []AuditConclusion, docs []Document, index conclusionSourceIndex) {
	review := make([]Issue, len(result))
	for i, item := range result {
		if item.Conclusion != "pending" || len(item.ReviewLocations) != 0 ||
			slices.ContainsFunc(item.Evidence, hasPhysicalReviewLocation) {
			continue
		}
		issue := Issue{Status: "pending", Field: item.CheckKey, Message: item.Reason}
		registered := slices.IndexFunc(checkpointRegistry, func(check checkpointRegistration) bool {
			return check.CheckpointID == item.CheckKey && check.RuleID == auditConclusionRule(item)
		})
		if registered >= 0 {
			issue.Code = checkpointRegistry[registered].ReportCheck
		}
		review[i] = issue
	}
	AttachIssueReviewLocations(docs, review, nil)
	for i, issue := range review {
		if len(issue.ReviewLocations) != 0 {
			result[i].ReviewLocations = index.bindLocations(issue.ReviewLocations)
		}
	}
}

// auditGapConclusionID 用途 给同字段的不同对象或原件缺口分配独立复核标识。
// 参数 gap 为当前批次待核范围。
// 返回值 与归属及位置绑定的稳定结论标识。
func auditGapConclusionID(gap CoverageGap) string {
	key := strings.Join([]string{gap.SubcheckScopeKey, gap.AttachmentID, gap.FileName, gap.ScopeID, gap.Location}, "\x00")
	fingerprint := sha256.Sum256([]byte(key))
	return fmt.Sprintf("gap:%s:%s:%x", gap.SubcheckRuleID, gap.SubcheckKey, fingerprint[:12])
}

// mergeConclusionSources 用途 合并正式引用和人工查阅范围，保持二者原有语义。
// 参数 prior 为合并后的结论，item 为同一事实的另一条记录。
// 返回值 无。
func mergeConclusionSources(prior *AuditConclusion, item AuditConclusion) {
	prior.checkpointScope = firstNonEmpty(prior.checkpointScope, item.checkpointScope)
	prior.owner = firstNonEmpty(prior.owner, item.owner)
	prior.qualityFactConflict = prior.qualityFactConflict || item.qualityFactConflict
	if prior.tableFact == (conclusionTableFact{}) {
		prior.tableFact = item.tableFact
	}
	prior.Evidence = appendUniqueEvidence(prior.Evidence, item.Evidence...)
	prior.ReviewLocations = mergeIssueReviewLocations(prior.ReviewLocations, item.ReviewLocations)
}
