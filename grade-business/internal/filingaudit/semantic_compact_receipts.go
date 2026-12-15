package filingaudit

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// semanticJobCitation 用途 在已送审的同对象原文中定位连续引文。
// 参数 job、rule、citation、index 为章节计划、规则、模型引文和服务端出处。
// 返回值 出处、实际原文和匹配状态。签章证据限定在 PDF 原件。
func semanticJobCitation(job semanticJob, rule string, citation aiCitation,
	index map[string]preparedSource,
) (preparedSource, string, bool) {
	src := index[citation.SourceID]
	if rule == "seals" && !IsPDFSealMaterial(src.Ref.FileName) {
		return preparedSource{}, "", false
	}
	quote := citation.Quote
	if job.compact && !strings.Contains(src.Prompt.Text, quote) {
		var found bool
		quote, found = semanticQuoteSpan(src.Prompt.Text, quote)
		if !found {
			return preparedSource{}, "", false
		}
	}
	src, ok := semanticFindSource(job.owner, rule, aiCitation{SourceID: citation.SourceID, Quote: quote}, index)
	return src, quote, ok
}

// semanticQuoteSpan 用途 将排版归一后的子串映射回原输入中的连续字符。
// 参数 text、quote 为已送审原文及模型引文。
// 返回值 可回查的原句；归一结果为空或内容不同则返回假。
func semanticQuoteSpan(text, quote string) (string, bool) {
	return semanticQuoteSpanWith(text, quote, normalizedEvidenceText)
}

// semanticQuoteSpanWith 用途 按指定比对口径定位原文中的真实连续片段。
// 参数 text、quote 为原文和待定位片段，normalize 为按字符及全文一致的归一方法。
// 返回值 原文字面片段与是否定位成功。
func semanticQuoteSpanWith(text, quote string, normalize func(string) string) (string, bool) {
	target := []rune(normalize(quote))
	if len(target) == 0 {
		return "", false
	}
	var key []rune
	var offsets []int
	for index, char := range text {
		for _, folded := range normalize(string(char)) {
			key = append(key, folded)
			offsets = append(offsets, index)
		}
	}
	start := citationKeyIndex(key, target)
	if start < 0 {
		return "", false
	}
	end := offsets[start+len(target)-1]
	_, size := utf8.DecodeRuneInString(text[end:])
	return text[offsets[start] : end+size], true
}

// compactSemanticPass 用途 将已明确回复的语义通过编号绑定到本轮真实送审范围。
// 参数 spec、job、index 为检查点声明、对象章节包和送审出处。
// 返回值 可定位的已核回执；专用字段证据不足时仍待核。
func compactSemanticPass(spec checkpointRegistration, job semanticJob, index map[string]preparedSource) Result {
	item := aiItem{RuleID: spec.RuleID, CheckKey: spec.CheckpointID, Status: "pass"}
	if pairedSemanticBusinessSummary(spec, job) || spec.CheckpointID == filingReportDataPair {
		// 通过码只表示模型自报通过，双边联读须提供实际引用。
		return semanticJudgment(spec, item, job, index)
	}
	used := make(map[string]bool)
	for _, src := range job.sources {
		meta := src.Prompt.Metadata
		if meta == nil || used[meta.DocType] || src.Ref.Kind == "image_location" ||
			(meta.DocType == report && spec.ReportCheck != "" && !semanticTargetSource(spec, src, job.sources) &&
				!semanticCrossSectionSource(spec, src)) ||
			(meta.DocType == form && spec.Trigger != onPairedObject && spec.ReportCheck != "") ||
			(meta.DocType == report && (spec.Trigger == onForm || spec.Trigger == onBoundUnit)) ||
			strings.TrimSpace(src.Prompt.Text) == "" ||
			(meta.DocType == report && semanticReportHeading(src.Prompt.Text) != "") {
			continue
		}
		if reportAssetTextCheck(spec) && !reportAssetBody(spec, src, job.sources, src.Prompt.Text) {
			continue
		}
		if semanticLinkedProofRequired(spec.CheckpointID) && !semanticCrossSectionSource(spec, src) {
			continue
		}
		if spec.RuleID == "seals" && src.Ref.Kind != "image" {
			continue
		}
		ref := aiCitation{SourceID: src.Prompt.ID, Quote: src.Prompt.Text}
		if _, quote, ok := semanticJobCitation(job, spec.RuleID, ref, index); !ok ||
			!semanticEvidenceSupports(spec, src, quote) {
			continue
		}
		item.Evidence = append(item.Evidence, ref)
		used[meta.DocType] = true
	}
	if spec.CheckpointID == "filing_industry_identity" || spec.CheckpointID == "report_topology_scope" {
		item.Evidence = nil // 此两项需专门提取或图像证据，不能由通用通过码代为证明。
	}
	return semanticJudgment(spec, item, job, index)
}

// compactSubsystemReceipt 用途 将模型返回的实填子系统格位配对恢复为逐行原文证据。
// 参数 spec、job、index、rows 为检查点声明、对象章节包、出处及模型读到的行。
// 返回值 使用原文双栏校验的 R03 回执，未成对的行保留核验缺口。
func compactSubsystemReceipt(spec checkpointRegistration, job semanticJob,
	index map[string]preparedSource, rows [][]string,
) semanticReceipt {
	result := Result{RuleID: spec.RuleID, Status: "pass", CheckKeys: []string{spec.CheckpointID},
		Message: "已逐行核对实填子系统名称与功能"}
	var facts []value
	for _, pair := range rows {
		if len(pair) != 2 || pair[0] == pair[1] {
			continue
		}
		var refs []value
		for _, id := range pair {
			src := index[id]
			citation := aiCitation{SourceID: id, Quote: src.Prompt.Text}
			src, quote, ok := semanticJobCitation(job, spec.RuleID, citation, index)
			if !ok || src.Prompt.Category != report || src.Prompt.Metadata.SectionCode != "R03" {
				break
			}
			ref := src.Ref
			ref.Quote = evidenceQuote(quote)
			refs = append(refs, value{text: quote, source: ref})
		}
		if len(refs) != 2 {
			continue
		}
		if _, valid := verifiedSubsystemRow(reviewFinding{Kind: "checked", Evidence: []Evidence{refs[0].source, refs[1].source}}, index); !valid {
			continue
		}
		for _, fact := range refs {
			if !slices.Contains(result.Evidence, fact.source) {
				result.Evidence = append(result.Evidence, fact.source)
				facts = append(facts, fact)
			}
		}
	}
	return semanticReceipt{spec: spec, result: semanticSubsystemReceipt(spec, result, facts, index)}
}

const compactSubsystemPrompt = `
R03 子系统续表独立使用 subsystem_candidates。每对 ID 分别指向同一物理行的名称和功能。读到两格实填后，把该对原样放进 subsystem_rows，包含每一个已核对的续表行。只输出 ID，禁止输出 report_subsystem_row 检查点、抄写功能段落或生成事实数组。不确定的行省略。`

const compactBusinessSummaryPrompt = `
filing_business_description 同时联读备案表表二 04 实填业务描述、报告 R06 业务信息和 R10 系统服务。核对摘要是否覆盖主要业务、服务用途和对象，允许措辞和详略不同。三处实填相符时用 checks 返回 pass，并分别引用表二 04、R06、R10 的支撑原句；只报通过码无效。发现摘要偏离或事实相互矛盾时返回 manual，写明具体差异并引用相应双边原文。没有原文的一侧保留待核。`

const compactImpactPrompt = `
R08-01 和 R08-03 联读 R06 的实际业务数据、R07 客体和客观表现、R08 所选侵害程度与具体后果，再对照 R09 矩阵实选等级格。R11-02 和 R12-02 联读 R10 的实际系统服务、R11 客体和客观表现、R12 所选侵害程度与具体后果，再对照 R13 同分项矩阵。两条依据独立审核。核对受损数据或服务、真实受影响主体、影响范围和程度是否对应；写明可定位的档案泄露、查档功能中断等具体表现即可。仅列候选项、抽象套话、或只有程度词时保留待核，有明确证据时在 checks 附实际论证。矩阵与跨表字段由 Go 复算和比对。`

const compactTopologyTextPrompt = `
R02-02 至 R02-06 只核正文。核对通过时在 checks 逐项附实际原句，按不同事实分别引用，同段可以引用多次。核实区域和设备名称是否前后一致。应用名称不能证明设备台数。资产数量、图中部署和连线另由视觉及本地规则核验，勿根据图题推断图中事实或缺图。
R02-02 用 R02 实填正文核实实际部署地点，另核对负责网络管理的单位或部门。可直接引用明确的管理分工，也可联读同一对象 R01 的网络安全责任单位、主管部门和实际运维分工，以及 R05 落实日常网络安全工作的部门。各处职责相互印证、能明确管理归属时，分别引用原句即可通过，无需重复写出“网络管理”四字。仅有一般安全责任、主管头衔或单一运维说明，分工冲突、否定或缺证时保留待核，说明已知职责与具体疑点。其他对象的分工不可代用。表四角色及必填项由本地规则单独核验。`

const cloudCustomerScopePrompt = `
本对象表四已核实仅为云服务客户。云平台基础设施地点和平台运维地点属于服务商分支，不适用。客户运维地点不等于实际物理部署地点。`

const compactDataScopePrompt = `
R04-01 按 R04 的实填数据类别与处理对象核对报告所指系统，R01/R05 明确关联本系统的数据范围也可作为依据。已说清数据归属时在 checks 返回 pass 和原文。R04-04 只能引用当前对象定级报告 R04、R01 或 R05，按 AI_EXTRACT 在 facts 提取实际承担数据管理或安全职责的部门，附明确职责的报告原句。备案表表六及其他材料不得用来证明报告已经载明该字段。只有定级责任单位的保护责任或一般网络安全分工时，缺少实际数据管理部门及分工，报告提取保留待核。表六能否补充证明责任部门及负责人由本地按同对象、同表分别核实。`

// compactSubsystemCandidates 用途 为每个原件实填续表行定位已发送的两栏候选 ID。
// 参数 job 为同一对象范围的语义包，只使用本轮已经发出的来源索引。
// 返回值 按原件顺序的名称与功能坐标对，原件只有一侧内容时留待核查。
func compactSubsystemCandidates(job semanticJob) [][2]string {
	locations := make(map[materialKey]map[string]string)
	for _, src := range job.sources {
		meta := src.Prompt.Metadata
		if meta == nil || meta.DocType != report || meta.ObjectID != job.owner || src.Prompt.Structure == nil {
			continue
		}
		key := src.Ref.materialKey()
		if locations[key] == nil {
			locations[key] = make(map[string]string)
		}
		locations[key][src.Ref.Location] = src.Prompt.ID
	}
	var candidates [][2]string
	for _, doc := range job.docs {
		if doc.Kind != report {
			continue
		}
		ids := locations[doc.materialKey()]
		_, rows := subsystemTableRows(doc.Lines)
		for _, row := range rows {
			if len(row.name) > 0 && len(row.function) > 0 {
				pair := [2]string{ids[doc.Lines[row.name[0]].Location], ids[doc.Lines[row.function[0]].Location]}
				if pair[0] != "" && pair[1] != "" {
					candidates = append(candidates, pair)
				}
			}
		}
	}
	return candidates
}

const compactLocalSubsystemMessage = "按原件格位核对本行名称与功能均已填写"

// compactOriginalSubsystemReceipt 用途 在模型坐标缺失时独立核验续表的实填完整性。
// 参数 spec、job 为子系统检查点和同批已完整送审的原文。
// 返回值 带物理格位的本地回执。任一行缺栏、截断或定位不明时不能整体通过。
func compactOriginalSubsystemReceipt(spec checkpointRegistration, job semanticJob) semanticReceipt {
	candidates := compactSubsystemCandidates(job)
	rows := make([][]string, 0, len(candidates))
	for _, pair := range candidates {
		rows = append(rows, []string{pair[0], pair[1]})
	}
	receipt := compactSubsystemReceipt(spec, job, indexPreparedSources(job.sources), rows)
	receipt.result.structuredOnly = true
	if receipt.result.Status == "pass" {
		receipt.result.Message = "已按原件格位逐行核对 R03 子系统名称与功能实填"
		for i := range receipt.result.findings {
			receipt.result.findings[i].Text = compactLocalSubsystemMessage
		}
	}
	return receipt
}

// compactReviewMessage 用途 在原件确实未能证实时标明具体复核内容。
// 参数 checkpoint、fallback 为检查点及其他检查点沿用的通用业务说明。
// 返回值 可直接提交人工复核的具体提示。
func compactReviewMessage(checkpoint, fallback string) string {
	switch checkpoint {
	case "report_commission_date":
		return "定级报告中的实际投入运行日期尚未核实，请核对本系统正式上线或投运的原文。"
	case "business_impact_subject":
		return "请核对报告 R07/R08 中业务信息受损时影响的对象和后果。"
	case "service_impact_subject":
		return "请核对报告 R11/R12 中系统服务中断时影响的对象和后果。"
	case "report_data_system_scope":
		return "请核对报告 R04 所列数据由哪个系统承载或处理。"
	case "report_data_responsibility":
		return "请核对原件中承担本系统数据安全管理职责的部门及分工。"
	default:
		return fallback
	}
}
