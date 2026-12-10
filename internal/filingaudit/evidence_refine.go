package filingaudit

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
)

type orderedEvidenceLine struct {
	location string
	text     string
}

var sectionHeadingPattern = regexp.MustCompile(`^\s*(?:[（(]([一二三四五六七八九十百]+)[）)]|([一二三四五六七八九十百]+)、|([0-9]+(?:\.[0-9]+)*)[、.．])\s*`)

// SectionHeadingLevel 用途 判断段落是否像章节标题并返回层级；0 表示正文。
// 参数 text 为段落原文。
// 返回值 一级、二级或三级标题层级，正文为 0。
func SectionHeadingLevel(text string) int {
	value := strings.TrimSpace(text)
	if value == "" || len([]rune(value)) >= 25 || strings.ContainsAny(value, "。；;！？?") {
		return 0
	}
	match := sectionHeadingPattern.FindStringSubmatch(value)
	if match == nil {
		return 0
	}
	if match[1] != "" {
		return 2
	}
	if match[2] != "" {
		return 1
	}
	return 1 + strings.Count(match[3], ".")
}

// OrderedEvidence 用途 在证据进入前端序列化前按材料坐标严格去重并排序。
// 参数 refs 为当前问题或子项的引文。
// 返回值 同 DocID+定位只保留一条，不同原件双边证据完整保留。
func DeduplicateAndSortEvidence(refs []Evidence) []Evidence {
	seen := make(map[string]bool, len(refs))
	out := make([]Evidence, 0, len(refs))
	for _, ref := range refs {
		key := ref.materialKey().attachmentID + ":" + ref.Location
		if ref.Location == "" {
			key += ":" + ref.Quote
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ref)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].FileName != out[j].FileName {
			return out[i].FileName < out[j].FileName
		}
		left, right := paragraphNumber(out[i].Location), paragraphNumber(out[j].Location)
		if left != right {
			return left < right
		}
		return out[i].Location < out[j].Location
	})
	return out
}

// RollDownSectionTitle 用途 标题证据自动下钻到同章节正文，空白章节停止不越界。
// 参数 doc 为原件，ref 为可能的标题引文。
// 返回值 精确定位后的引文；空白章节保留标题并标记不可回查。
func RollDownSectionTitle(doc Document, ref Evidence) Evidence {
	level := SectionHeadingLevel(ref.Quote)
	if level == 0 {
		level = SectionHeadingLevel(evidenceLocationText(doc, ref.Location))
	}
	if level == 0 {
		return ref
	}
	index := lineIndexByLocation(doc.Lines, ref.Location)
	if index < 0 {
		return ref
	}
	for i := index + 1; i < len(doc.Lines); i++ {
		text := strings.TrimSpace(fieldText(doc.Lines[i].Text))
		if text == "" {
			continue
		}
		nextLevel := SectionHeadingLevel(text)
		if nextLevel > 0 && nextLevel <= level {
			ref.VerificationStatus = evidenceUnverifiable
			return ref
		}
		if nextLevel == 0 {
			ref.Location, ref.WordAnchor, ref.PDFAnchor = doc.Lines[i].Location, originalWordAnchor(doc.Lines[i]), doc.Lines[i].PDFAnchor
			ref.Quote = evidenceQuote(text)
			ref.VerificationStatus = ""
			return ref
		}
	}
	ref.VerificationStatus = evidenceUnverifiable
	return ref
}

func evidenceLocationText(doc Document, location string) string {
	for _, line := range doc.Lines {
		if line.Location == location {
			return fieldText(line.Text)
		}
	}
	return ""
}

func lineIndexByLocation(lines []Line, location string) int {
	return slices.IndexFunc(lines, func(line Line) bool { return line.Location == location })
}

func (locator *evidenceLocator) rollAndFallback(ref Evidence) (Evidence, bool) {
	doc := locator.documents[ref.materialKey()]
	if doc == nil || doc.pdf || len(doc.ordered) == 0 || ref.Kind != "" || strings.TrimSpace(ref.Quote) == "" {
		return ref, false
	}
	index := -1
	for i, line := range doc.ordered {
		if line.location == ref.Location {
			index = i
			break
		}
	}
	level := SectionHeadingLevel(ref.Quote)
	if level == 0 && index >= 0 {
		level = SectionHeadingLevel(doc.ordered[index].text)
	}
	if level > 0 && index >= 0 {
		for i := index + 1; i < len(doc.ordered); i++ {
			text := strings.TrimSpace(doc.ordered[i].text)
			if text == "" {
				continue
			}
			next := SectionHeadingLevel(text)
			if next > 0 && next <= level {
				ref.VerificationStatus = evidenceUnverifiable
				return ref, true
			}
			if next == 0 {
				ref.Location = doc.ordered[i].location
				ref.Quote = evidenceQuote(fieldText(text))
				if cell, ok := doc.cellAt[ref.Location]; ok {
					ref.WordAnchor = cell
				}
				ref.VerificationStatus = ""
				return ref, true
			}
		}
		return ref, false
	}
	if locator.verificationStatus(ref) == evidenceVerified {
		return ref, false
	}
	quote := normalizedEvidenceText(strings.TrimSuffix(strings.TrimSpace(ref.Quote), "…"))
	best, bestScore := "", 0.0
	for _, line := range doc.ordered {
		score := evidenceSimilarity(quote, normalizedEvidenceText(line.text))
		if score > bestScore {
			best, bestScore = line.location, score
		}
	}
	if best == "" || bestScore < 0.90 || best == ref.Location {
		return ref, false
	}
	ref.Location = best
	if cell, ok := doc.cellAt[best]; ok {
		ref.WordAnchor = cell
	}
	ref.PDFAnchor = PDFEvidenceAnchor{}
	ref.VerificationStatus = ""
	return ref, true
}

// DeduplicateConclusionEvidence 用途 在结论合并完成后只清理自身证据，不跨子项借用。
// 参数 conclusions 为统一结论。
// 返回值 同一子项内严格去重的证据，不同子项和不同原件不受影响。
func DeduplicateConclusionEvidence(conclusions []AuditConclusion) []AuditConclusion {
	for i := range conclusions {
		conclusions[i].Evidence = DeduplicateAndSortEvidence(conclusions[i].Evidence)
	}
	return conclusions
}

func evidenceSimilarity(left, right string) float64 {
	a, b := evidenceRunes(left), evidenceRunes(right)
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	set := make(map[rune]bool, len(a))
	for _, r := range a {
		set[r] = true
	}
	intersection := 0
	for _, r := range b {
		if set[r] {
			intersection++
		}
	}
	return float64(intersection) / float64(len(a)+len(b)-intersection)
}

func evidenceRunes(text string) []rune {
	var out []rune
	for _, r := range strings.ToLower(text) {
		if !unicode.IsSpace(r) && !unicode.IsPunct(r) {
			out = append(out, r)
		}
	}
	return out
}
