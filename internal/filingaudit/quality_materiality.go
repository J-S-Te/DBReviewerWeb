package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// materialQualityKind 用途 识别当前协议定义的实质质量问题。
// 参数 kind 为回包类型。
// 返回值 属于四种实质问题之一时为真。
func materialQualityKind(kind string) bool {
	switch kind {
	case "fact_conflict", "spelling_error", "citation_error", "material_ambiguity":
		return true
	}
	return false
}

var qualityEllipsis = regexp.MustCompile(`…+|\.{3,}|．{3,}`)

// qualityEvidenceSource 用途 限定质量意见可回查的原件，连续行和跨行采用相同归属条件。
// 参数 doc 为候选材料，ref 为待核引文，附件和对象范围可选。
// 返回值 文件名匹配且所有已提供的归属字段都一致时为真。
func qualityEvidenceSource(doc Document, ref Evidence) bool {
	return (doc.Kind == form || doc.Kind == report) && doc.FileName == ref.FileName &&
		(ref.AttachmentID == "" || ref.AttachmentID == doc.AttachmentID) &&
		(ref.ScopeID == "" || ref.ScopeID == doc.ScopeID)
}

// bindQualityEvidence 用途 将实质冲突、错词和省略引文绑定到指明文件内的脱敏原文。
// 参数 ref、docs、kind、wrong 为模型出处、审核材料、问题类型及所称错词。
// 返回值 实际文字及位置。位置有误且无法唯一确定时为假。
func bindQualityEvidence(ref Evidence, docs []Document, kind, wrong string) (Evidence, bool) {
	quote, location := strings.TrimSpace(ref.Quote), strings.TrimSpace(ref.Location)
	fragments := qualityQuoteFragments(quote)
	spelling := kind == "spelling_error" || kind == "typo"
	flexible := kind != "fact_conflict" && !spelling && fragments == nil
	if ref.FileName == "" || quote == "" || (fragments != nil && len(fragments) == 0) {
		return Evidence{}, false
	}
	if paragraph := paragraphNumber(location); paragraph > 0 {
		location = paragraphEvidenceLocation(paragraph)
	}

	var atLocation, unique Evidence
	ambiguous := false
	for _, doc := range docs {
		if !qualityEvidenceSource(doc, ref) {
			continue
		}
		for i, masked := range maskedLinesFor(doc) {
			line, text := doc.Lines[i], fieldText(masked)
			if line.Location == "" || line.Matrix != nil ||
				doc.Kind == form && templateInstructionText(text) {
				continue
			}
			excerpt, ambiguousSpan := qualityMaterialExcerpt(text, quote, wrong, fragments, spelling)
			if flexible && excerpt == "" && qualityQuoteMatches(text, quote) {
				excerpt = quote
			}
			ambiguous = ambiguous || ambiguousSpan
			if line.Location == location && ambiguousSpan {
				return Evidence{}, false
			}
			if excerpt == "" {
				continue
			}
			match := doc.evidenceAt(line.Location, excerpt)
			match.Kind = "text"
			if line.Location == location {
				if atLocation.Location != "" && (fragments != nil ||
					atLocation.materialKey() != match.materialKey()) {
					return Evidence{}, false
				}
				atLocation = match
			}
			ambiguous = ambiguous || unique.Location != "" &&
				(fragments != nil || unique.materialKey() != match.materialKey() ||
					unique.Location != match.Location)
			unique = match
		}
	}
	if atLocation.Location != "" {
		return atLocation, true
	}
	if flexible && !ambiguous && unique.Location == "" {
		return qualitySpanningEvidence(ref, docs)
	}
	return unique, !ambiguous && unique.Location != ""
}

// qualityQuoteFragments 用途 识别省略符并拆出仍需逐字回查的引文片段。
// 参数 quote 为模型引用的脱敏原句或省略式引文。
// 返回值 省略号之外的非空片段。普通引文返回 nil。
func qualityQuoteFragments(quote string) []string {
	fragments := qualityEllipsis.Split(quote, -1)
	if len(fragments) == 1 {
		return nil
	}
	for i, fragment := range fragments {
		fragments[i] = strings.TrimSpace(fragment)
	}
	return slices.DeleteFunc(fragments, func(fragment string) bool { return fragment == "" })
}

// qualityMaterialExcerpt 用途 从候选段落取得可展示的实质质量原文。
// 参数 text、quote、wrong、fragments、spelling 为脱敏段落、模型引文、错词、片段和拼写标志。
// 返回值 核验后的实际原文及是否存在多种省略匹配。
func qualityMaterialExcerpt(text, quote, wrong string, fragments []string, spelling bool) (string, bool) {
	excerpt := quote
	if !strings.Contains(text, quote) {
		switch {
		case fragments != nil:
			var ambiguous bool
			excerpt, ambiguous = qualityEllipticalExcerpt(text, fragments)
			if excerpt == "" {
				return "", ambiguous
			}
		case spelling && wrong != "" && qualityQuoteMatches(text, quote):
			excerpt = wrong
		default:
			return "", false
		}
	}
	if spelling {
		if !strings.Contains(text, wrong) || (fragments != nil && !strings.Contains(excerpt, wrong)) {
			return "", false
		}
		if !strings.Contains(excerpt, wrong) {
			excerpt = wrong
		}
	}
	return excerpt, false
}

// qualityEllipticalExcerpt 用途 把按顺序逐字命中的片段还原为同一段落内的连续原文。
// 参数 text、fragments 为脱敏后的单段文字和省略号之外的非空片段。
// 返回值 唯一匹配时返回实际原文。存在多种片段排列时第二个值为真。
func qualityEllipticalExcerpt(text string, fragments []string) (string, bool) {
	starts := make([]int, len(fragments))
	end := 0
	for i, fragment := range fragments {
		start := strings.Index(text[end:], fragment)
		if start < 0 {
			return "", false
		}
		starts[i] = end + start
		end = starts[i] + len(fragment)
	}

	// 最靠前和最靠后的逐字匹配须重合，避免在重复字句间任意拼接证据。
	limit := len(text)
	for i := len(fragments) - 1; i >= 0; i-- {
		limit = strings.LastIndex(text[:limit], fragments[i])
		if limit != starts[i] {
			return "", true
		}
	}
	return text[starts[0]:end], false
}

// repeatsVerifiedFilingArithmetic 用途 过滤对表一数量验算的重复模型判断。
// 参数 finding、docs、passed 为质量意见、原件和已验收的字段引用。
// 返回值 所有引文及必要数量回执都属于同一张已复算的表一时为真。
func repeatsVerifiedFilingArithmetic(finding QualityFinding, docs []Document, passed map[string][]Evidence) bool {
	messageText := strings.TrimPrefix(finding.Message, "历史审核发现本次未复现，待复查：")
	message := comparable(messageText)
	if finding.Type != "fact_conflict" || strings.ContainsAny(messageText, "；;") ||
		!containsOne(message, []string{"数量", "个数", "总数", "合计", "加总", "之和"}) ||
		containsOne(message, []string{"历史", "台账", "定级报告", "表二", "表三", "定级对象编号"}) ||
		len(finding.Evidence) < 2 {
		return false
	}
	for _, doc := range docs {
		if doc.Kind != form || doc.materialKey() != finding.Evidence[0].materialKey() {
			continue
		}
		blocks := filingCountBlocks(doc)
		field := filingObjectReviewField(messageText)
		for _, table := range filingSubcheckTables(doc, 1) {
			if filingArithmeticProven(finding.Evidence, doc, countBlocksOnPage(blocks, table.table.page), passed, field) {
				return true
			}
		}
	}
	return false
}

// filingArithmeticProven 用途 把质量引文和已通过的实填值定位到同一物理表的数量块。
// 参数 refs、doc、blocks、passed 为争议引文、备案表、当前表的数量栏、已通过引用及说明中明确提到的字段。
// 返回值 所有被引用的栏均已通过，跨栏判断还要求同表总数关系已通过。
func filingArithmeticProven(refs []Evidence, doc Document, blocks []filingCountBlock,
	passed map[string][]Evidence, field string,
) bool {
	locations := make(map[string]string)
	for _, block := range blocks {
		for _, cell := range block.cells {
			// 质量窗口有时只引用栏标题。映射时包含该栏的标题和全部实填段。
			locations[filingCellEvidence(doc, cell).Location] = block.key
			for i := max(cell.Line, 0); i < min(cell.End, len(doc.Lines)); i++ {
				locations[doc.Lines[i].Location] = block.key
			}
		}
	}
	required := make(map[string]bool, 2)
	switch field {
	case filingCurrentCount, filingTotalCount:
		required[field] = true
	case filingCountRelation:
		required[filingCurrentCount], required[filingTotalCount] = true, true
	}
	for _, ref := range refs {
		key := locations[ref.Location]
		if ref.materialKey() != doc.materialKey() || ref.Location == "" || key == "" {
			return false
		}
		required[key] = true
	}
	for key := range required {
		if !slices.ContainsFunc(passed[key], func(ref Evidence) bool {
			return ref.materialKey() == doc.materialKey() && locations[ref.Location] == key &&
				hasPhysicalReviewLocation(ref) && strings.TrimSpace(ref.Quote) != ""
		}) {
			return false
		}
	}
	if len(required) == 1 {
		return true
	}
	confirmed := make(map[string]bool, 2)
	for _, ref := range passed[filingCountRelation] {
		if key := locations[ref.Location]; required[key] && ref.materialKey() == doc.materialKey() &&
			hasPhysicalReviewLocation(ref) && strings.TrimSpace(ref.Quote) != "" {
			confirmed[key] = true
		}
	}
	return len(confirmed) == len(required)
}

var inferredPrivacyFloor = regexp.MustCompile(
	`(?:应当|应(?:至少|为|定|达到|按|不低于|升|属)|必须|需要|需(?:定|升)|至少|最低|不低于|不得低于|直接|自动|属于|即为).{0,9}` +
		`(?:第?[一二三四五1-5]级|重要数据|核心数据)`)

// unsupportedPrivacyGrade 用途 防止用个人信息属性或规模替代等级依据，保留原文明示的相反判断。
// 参数 finding 为已定位引文的语义矛盾候选。
// 返回值 仅在意见推导等级下限或重要性且原件不支持时返回真。
func unsupportedPrivacyGrade(finding QualityFinding) bool {
	if !containsOne(finding.Message, []string{"个人信息", "个人敏感信息"}) || !inferredPrivacyFloor.MatchString(finding.Message) {
		return false
	}
	for _, ref := range finding.Evidence {
		if inferredPrivacyFloor.MatchString(ref.Quote) || containsOne(ref.Quote, []string{"重要数据", "核心数据"}) {
			return false
		}
	}
	return true
}

var qualitySpellingAlternatives = regexp.MustCompile(`^([^（）()]+)[（(]\s*或者?([^（）()]+)[）)]$`)

// keepQualityAtPublication 用途 在发布端排除无依据的个人信息升档、无实质论据的回包和润色建议。
// 参数 finding 为质量意见及其已回查引文。
// 返回值 允许保留该意见时为真，历史已确认项按既有流程复核。
func keepQualityAtPublication(finding QualityFinding) bool {
	if finding.CarriedOver || finding.Severity == "review" {
		return true
	}
	switch finding.Type {
	case "fact_conflict":
		return hasQualityEvidencePair(finding.Evidence) && !privateWirelessOnly(finding) && !unsupportedPrivacyGrade(finding)
	case "spelling_error", "typo":
		wrong, correct := qualitySpellingValue(finding.Wrong), qualitySpellingValue(finding.Correct)
		// 括号内外均与原词等价才排除，避免忽略备选词中的实际改字。
		options := qualitySpellingAlternatives.FindStringSubmatch(strings.TrimSpace(finding.Correct))
		if options != nil && qualitySpellingValue(options[1]) == wrong &&
			qualitySpellingValue(options[2]) == wrong {
			return false
		}
		return wrong != "" && correct != "" && wrong != correct &&
			!qualityPrivacyPlaceholder.MatchString(finding.Wrong) && quotesQualityWrongText(finding)
	case "citation_error":
		return finding.Correct != "" && !strings.EqualFold(finding.Wrong, finding.Correct) &&
			quotesQualityWrongText(finding)
	case "material_ambiguity":
		first, second := comparable(finding.Correct), comparable(finding.Alternative)
		return first != "" && second != "" && first != second && quotesQualityWrongText(finding)
	}
	if finding.Severity != "advisory" {
		return true
	}
	if finding.Type == "inconsistent" || (finding.Type == "" &&
		containsOne(finding.Message, []string{"表述矛盾", "前后矛盾", "不一致"})) {
		return hasQualityEvidencePair(finding.Evidence)
	}
	return finding.Type != "duplicate" && !containsOne(finding.Message, []string{
		"略显笼统", "过于笼统", "建议补充", "建议进一步", "建议细化", "建议列举",
		"建议统一", "搭配不当", "搭配欠妥", "表述冗余", "疑似重复", "重复出现",
		"复选框符号", "括号左右", "规范写法为",
	})
}

// qualitySpellingValue 用途 忽略纯排版和书写形式差别后比较术语。
// 参数 text 为报告的原词或修正词。
// 返回值 只保留字母和数字的比较文本。
func qualitySpellingValue(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return r
		}
		return -1
	}, comparable(text))
}

// quotesQualityWrongText 用途 确认证据中出现报告的错词或歧义原句。
// 参数 finding 为带原词的质量意见。
// 返回值 存在原词且可以在引文中逐字找到时为真。
func quotesQualityWrongText(finding QualityFinding) bool {
	wrong := strings.TrimSpace(finding.Wrong)
	return wrong != "" && slices.ContainsFunc(finding.Evidence, func(ref Evidence) bool {
		return ref.Location != "" && strings.Contains(ref.Quote, wrong)
	})
}

// hasQualityEvidencePair 用途 确认证据能指向两条不同的声明。
// 参数 refs 为冲突两边已经回查的引文。
// 返回值 存在不同的事实引文时为真。同位置的截短复述不计作两边。
func hasQualityEvidencePair(refs []Evidence) bool {
	for i, first := range refs {
		left := comparable(first.Quote)
		if first.Location == "" || left == "" {
			continue
		}
		for _, second := range refs[i+1:] {
			right := comparable(second.Quote)
			if second.Location == "" || right == "" || left == right {
				continue
			}
			sameLocation := first.materialKey() == second.materialKey() && first.Location == second.Location
			if !sameLocation || (!strings.Contains(left, right) && !strings.Contains(right, left)) {
				return true
			}
		}
	}
	return false
}

// privateWirelessOnly 用途 排除把专用无线接入或通用终端直接等同于公网开放的误判。
// 参数 finding 为双边引文经过回查的事实冲突。
// 返回值 同一原件仅陈述专网使用和不开放公网时为真，出现明确公网服务仍保留。
func privateWirelessOnly(finding QualityFinding) bool {
	if len(finding.Evidence) != 2 || !strings.Contains(finding.Message, "互联网") ||
		!containsOne(finding.Message, []string{"移动互联", "通用终端", "无线接入"}) {
		return false
	}
	a, b := finding.Evidence[0], finding.Evidence[1]
	if a.materialKey() != b.materialKey() || a.AttachmentID == "" {
		return false
	}
	local, closed := false, false
	for _, ref := range finding.Evidence {
		phrase := comparable(ref.Quote)
		if containsOne(phrase, []string{"公网", "外网", "公众访问", "对外开放"}) {
			return false
		}
		if strings.Contains(phrase, "互联网") {
			if strings.Count(phrase, "互联网") != 1 || !containsOne(phrase, []string{"不开放互联网访问", "不接入互联网", "未开放互联网访问"}) {
				return false
			}
			closed = true
		} else if containsOne(phrase, []string{"专用wifi", "内部wifi", "专用无线网"}) && containsOne(phrase, []string{"只使用", "仅使用", "仅限"}) {
			local = true
		}
	}
	return local && closed
}
