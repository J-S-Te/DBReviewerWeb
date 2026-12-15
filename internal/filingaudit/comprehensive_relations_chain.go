package filingaudit

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

type relationReceipt struct {
	Key, Result, Basis         string
	Left, Right, Scope, Effect aiCitation
}

// relationFormAudience 用途 仅取已核实补证身份的表二唯一实填服务对象，模型不可将它充当报告引文。
// 参数 object 为按材料身份划分的同一定级对象。
// 返回值 有界脱敏实填来源及是否可用。
func (d *ModelClient) relationFormAudience(object semanticObject) (relationSource, bool) {
	if object.unresolved || len(object.documents) != 2 || !supplementalPair(object.documents[0], object.documents[1]) {
		return relationSource{}, false
	}
	doc := object.documents[0]
	check := filingServicePresenceOutcome(doc, nil, filingServiceAudienceField)
	if len(check.Evidence) != 1 || len(check.Manual)+len(check.Failed) != 0 {
		return relationSource{}, false
	}
	for _, src := range d.semanticSources(doc, object.id) {
		p := src.Prompt
		if p.Metadata != nil && p.Metadata.ObjectID == object.id && p.Metadata.SectionCode == "F02" &&
			src.Ref.Location == check.Evidence[0].Location && hasPhysicalReviewLocation(src.Ref) &&
			check.Evidence[0].Quote != "" && strings.Contains(p.Text, check.Evidence[0].Quote) &&
			filingServiceCellStatus(p.Text) == "checked" && utf8.RuneCountInString(p.Text) <= 150 {
			return relationSource{p.ID, "F02", p.Text, src.Ref}, true
		}
	}
	return relationSource{}, false
}

// consequence 用途 指定同一分项的前因及具体后果取证范围。
// 参数 无。
// 返回值 对应分项的前因后果关系，非因果项返回零值。
func (pair reviewRelation) consequence() reviewRelation {
	switch pair.Key {
	case "business_consequence", "business_interest":
		return businessConsequence
	case "service_consequence", "service_interest":
		return serviceConsequence
	}
	return reviewRelation{}
}

// sources 用途 以完整分项而非孤立的两节组窗，避免先入窗的长段挤掉中间论证。
// 参数 sections 为本对象原文，out 记录未覆盖范围。
// 返回值 单项有界原文，以及是否有该项上下文因长度被裁掉。
func (pair reviewRelation) sources(sections map[string][]relationSource, out *ComprehensiveReview) ([]relationSource, bool) {
	impact := pair.consequence()
	if impact.Key == "" {
		left := pair.sideSources(pair.Left, sections, out)
		right := pair.sideSources(pair.Right, sections, out)
		if len(left) == 0 || len(right) == 0 {
			return nil, false
		}
		return append(left, right...), len(left) < len(sections[pair.Left]) || len(right) < len(sections[pair.Right])
	}
	chapters := []string{"R06", "R07", "R08"}
	if impact == serviceConsequence {
		chapters = []string{"R10", "R03", "R11", "R12", "F02"}
	}
	var all, primary, other []relationSource
	for _, code := range chapters {
		for _, src := range sections[code] {
			all = append(all, src)
			// R03 仅为补充背景，不能挤掉本分项中断后果与表二实填。
			if code == "F02" || code == "R10" || code != "R03" &&
				(relationEffect(src.Text) || degreePhrase.MatchString(src.Text) || relationSubject.MatchString(src.Text)) {
				primary = append(primary, src)
			} else {
				other = append(other, src)
			}
		}
	}
	selected := make(map[string]bool)
	left, right, partial := false, false, false
	remaining := maxQualityWindowChars
	for _, src := range append(primary, other...) {
		size := utf8.RuneCountInString(src.Text)
		if size > remaining {
			partial = true
			out.limit(pair.Subject + "的" + src.Section + "有正文超出窗口，该部分未复核。")
			continue
		}
		remaining -= size
		selected[src.SourceID] = true
		left = left || pair.rejection(pair.Left, src.Section, src.Text) == ""
		right = right || pair.rejection(pair.Right, src.Section, src.Text) == ""
	}
	if !left || !right {
		out.limit(pair.Subject + "缺少可定位的实填依据（" + strings.Join(pair.sections(pair.Left), "或") + "与" + strings.Join(pair.sections(pair.Right), "或") + "）。")
		return nil, partial
	}
	return slices.DeleteFunc(all, func(src relationSource) bool {
		return !selected[src.SourceID]
	}), partial
}

var internalServiceOnly = regexp.MustCompile(
	`(?:本系统|本平台|整个系统|该系统|系统服务对象)(?:仅供|仅限|只供|仅面向|仅为)[^。；，,]{0,12}(?:内部人员|工作人员|员工|内部使用)`)
var publicOnlineUse = regexp.MustCompile(
	`(?:公众|群众|市民|居民|客户|学生|患者)[^。；，,]{0,12}(?:在线|网上|线上|自助|直接登录)[^。；，,]{0,8}(?:查询|办理|提交|申报|登录|访问|预约|申请|缴费)`)

var relationSubject = regexp.MustCompile(`合法权益|社会秩序|公[共众]利益|国家安全|地区安全|国计民生`)
var relationOperationalLoss = regexp.MustCompile(`[^，,。；：:]{2,}(?:失真|延误|受阻|停滞|中断|停办|错付|误判|错办|泄露|丢失|错误|延迟|被冒用|被篡改)`)

// 履职损失和争议需要正向因果动词，单独出现的业务名词或损害程度不足以证明后果。
const relationLossVerb = `(?:导致|引起|引发|造成|致使|使得)`

var relationDerivedLoss = regexp.MustCompile(
	relationLossVerb + `[^，,；;。！？]{0,16}(?:` +
		`(?:业务|服务|办理|管理|处理|运营|履职|工作)(?:处理|办理|响应)?(?:能力|效率|质量|水平)(?:显著|明显|大幅)?(?:下降|降低|减弱|受损)|` +
		`(?:法律|合同|经济|民事|劳动|行政|业务|交易|权益)(?:纠纷|争议|诉讼))`)
var relationDeniedLoss = regexp.MustCompile(
	`(?:不|未|无|避免|防止|预防|杜绝)(?:会|能|曾|必然|可能|一定会|至于|再)?` +
		relationLossVerb + `[^，,；;。！？]*`)

// relationEffect 用途 区分实际损害后果与受损条件、客体和程度，排除明确否定的因果表述。
// 参数 text 为分项内待核验的原句。
// 返回值 原文含可辨认的业务或服务后果时为真。
func relationEffect(text string) bool {
	text = relationDamageCondition.ReplaceAllString(text, "$1")
	text = relationDeniedLoss.ReplaceAllString(text, "")
	return concreteCausalQuote(text) || relationOperationalLoss.MatchString(text) || relationDerivedLoss.MatchString(text)
}

var relationAccess = regexp.MustCompile(`(?:禁止|允许|限制|只允许|仅限|不允许|不得|开放|关闭|提供|通过|可从|可经).{0,16}(?:访问|接入|登录|互联|连接)|(?:访问|接入|登录|互联|连接).{0,12}(?:互联网|公网|外网|内网|专网)`)
var relationPerimeter = regexp.MustCompile(`(?:纳入|属于|划入|列入|不在|排除|包含|不含).{0,15}(?:定级范围|系统边界|系统范围)|(?:定级范围|系统边界|系统范围).{0,10}(?:包括|包含|排除|不含|限定)`)

// comparableBoundary 用途 比较两侧实填的服务对象、网络接入方式或定级范围。
// 参数 left 和 right 分别为 R02、R03 的原文。
// 返回值 至少存在一种共同的比较口径时为真。
func comparableBoundary(left, right string) bool {
	return relationDeclaredAudience(left) && relationDeclaredAudience(right) ||
		relationAccess.MatchString(left) && relationAccess.MatchString(right) ||
		relationPerimeter.MatchString(left) && relationPerimeter.MatchString(right)
}

// 仅识别在当前系统内直接操作的用户，排除设备互联和维护入口。
var relationAccessClause = regexp.MustCompile(`[^；;。！？\n]+`)
var relationUserAccess = regexp.MustCompile(
	`(?:^|[，,])([^，,]{0,10}(?:用户|员工|工作人员|公众|群众|居民|客户|师生|患者)[，,]?` +
		`(?:通过|经由|从|使用|凭)[^，,]{1,24}[，,]?(?:访问|登录|接入|使用)(?:本|该)?(?:系统|平台|应用|门户))(?:$|[，,])`)

// boundaryAccess 用途 在回执误引网络范围时，从本窗同报告补取当前服务用户的访问依据。
// 参数 pair 为边界关系，audience 为已验收的业务服务对象原句。
// 返回值 同一段的接入原文与不同接入描述数量，未找到时数量为零，不继承原判。
func (w relationWindow) boundaryAccess(pair reviewRelation, audience relationSource) (relationSource, int) {
	if w.incomplete[pair.Key] || !relationDeclaredAudience(audience.ref.Quote) {
		return relationSource{}, 0
	}
	for _, src := range w.Sources {
		if src.Section != pair.Left || src.ref.materialKey() != audience.ref.materialKey() ||
			!hasPhysicalReviewLocation(src.ref) || sameCausalLocation(src.ref, audience.ref) {
			continue
		}
		first, last := -1, 0
		accesses := make(map[string]struct{})
		for _, pos := range relationAccessClause.FindAllStringIndex(src.Text, -1) {
			clause := src.Text[pos[0]:pos[1]]
			hit := relationUserAccess.FindStringSubmatchIndex(clause)
			if hit == nil || containsOne(clause, []string{
				"运维", "维护", "管理人员", "拟", "计划", "规划", "禁止", "不允许", "未开放", "此前", "原先",
			}) {
				continue
			}
			accesses[clause[hit[2]:hit[3]]] = struct{}{}
			if first < 0 {
				first = pos[0] + hit[2]
			}
			last = pos[0] + hit[3]
		}
		if first >= 0 {
			ref, reason := w.quote(pair, pair.Left, aiCitation{src.SourceID, src.Text[first:last]})
			if reason == "" {
				return ref, len(accesses)
			}
		}
	}
	return relationSource{}, 0
}

var declaredNetworkScope = regexp.MustCompile(
	`(?:网络|网关|防火墙|网段|子网|安全域|内网|外网)[^；;。！？]{0,36}(?:属于|纳入|划入|为|是)(?:本次|本|该)?(?:系统|定级对象)?的?(?:定级范围|范围|系统边界)`)
var audienceFunction = regexp.MustCompile(
	`(?:为|向)[^，,；;。！？]{1,24}(?:用户|人员|员工|公众|群众|居民|客户|师生|学生|教师|单位)提供[^，,；;。！？]{1,60}(?:服务|功能|操作)`)

// boundaryScopeReview 用途 区分已定位的范围口径差异与缺失回执，必要时附上同报告的直接使用者。
// 参数 pair 为边界核验项，r 为模型回执，chain 为已回查的 R02 和 R03 连续原文。
// 返回值 可交人工核实的入口问题及原文，依据不足时返回空。
func (w relationWindow) boundaryScopeReview(pair reviewRelation, r relationReceipt, chain []relationSource) (string, []relationSource) {
	if w.incomplete[pair.Key] || r.Basis != "comparison" || len(chain) != 2 {
		return "", nil
	}
	left, right := chain[0].ref, chain[1].ref
	if !hasPhysicalReviewLocation(left) || !hasPhysicalReviewLocation(right) || left.AttachmentID == "" ||
		!(relationPerimeter.MatchString(left.Quote) || declaredNetworkScope.MatchString(left.Quote)) ||
		!relationDeclaredAudience(right.Quote) || containsOne(left.Quote+right.Quote, []string{"拟建", "计划", "示例", "待定", "原先", "拟向", "不向", "不再提供"}) {
		return "", nil
	}
	if user, ok := w.serviceUserSource(left, right); ok {
		return "R02 划定网络边界，R03 和 R10 分别描述服务对象和使用者，请核实各类用户通过哪个入口访问系统。", append(chain, user)
	}
	if r.Result == "scope_difference" {
		return "R02 划定网络边界，R03 说明服务对象，请核实这些用户通过哪个入口访问系统。", chain
	}
	return "", nil
}

// serviceUserSource 用途 补取同一原件中唯一明确的用户功能陈述，不用相邻报告或推测中的入口。
// 参数 left、right 为边界与人群的已验收出处。
// 返回值 可定位的 R10 原句及是否唯一，来源重复或窗口不全时不补证。
func (w relationWindow) serviceUserSource(left, right Evidence) (relationSource, bool) {
	var found relationSource
	if w.incomplete[serviceConsequence.Key] {
		return found, false
	}
	for _, src := range w.Sources {
		if src.Section != "R10" || src.ref.materialKey() != left.materialKey() || !hasPhysicalReviewLocation(src.ref) ||
			sameCausalLocation(src.ref, left) || sameCausalLocation(src.ref, right) {
			continue
		}
		for _, clause := range relationAccessClause.FindAllString(src.Text, -1) {
			if !audienceFunction.MatchString(clause) || containsOne(clause, []string{"拟", "计划", "规划", "原先", "此前", "未", "不", "示例", "待定", "其他系统"}) {
				continue
			}
			ref, reason := w.quote(serviceConsequence, serviceConsequence.Left, aiCitation{src.SourceID, clause})
			if reason != "" || found.SourceID != "" || ref.ref.materialKey() != left.materialKey() {
				return relationSource{}, false
			}
			found = ref
		}
	}
	return found, found.SourceID != ""
}

// evidenceChain 用途 核实前因、后果、客体及程度的章节、角色和原件归属，边界比较在双边出处验证后处理。
// 参数 pair 为计划关系，r 为对应的唯一回执，accepted 为同窗同分项已验收的前因后果。
// 返回值 按论证顺序排列的可回查原文，失败时仅返回限制原因。
func (w relationWindow) evidenceChain(pair reviewRelation, r relationReceipt,
	accepted []relationSource,
) ([]relationSource, string) {
	if !validRelationResult(r.Result) {
		return nil, "复核结论类型无效"
	}
	left, reason := w.quote(pair, pair.Left, r.Left)
	if reason != "" {
		return nil, "左侧" + reason
	}
	right, reason := w.quote(pair, pair.Right, r.Right)
	if reason != "" {
		return nil, "右侧" + reason
	}
	chain := []relationSource{left, right}
	if impact := pair.consequence(); impact.Key != "" && impact != pair {
		effect, reason := w.quote(impact, impact.Right, r.Effect)
		if reason != "" {
			return nil, "具体后果" + reason
		}
		scope, reason := w.quote(impact, impact.Left, r.Scope)
		if reason != "" {
			if w.incomplete[pair.Key] || !scopeMatchesEffect(accepted, effect, r.Scope) {
				return nil, "业务或服务范围" + reason
			}
			scope = accepted[0]
		}
		if r.Basis != "interest" && r.Basis != "severity" {
			return nil, "未区分客体与损害程度的论证依据"
		}
		left = w.isolateInterest(pair, r, left, effect)
		chain = []relationSource{scope, effect, left, right}
	}
	for i, src := range chain {
		if src.ref.Location == "" {
			return nil, "原件位置无法确认"
		}
		if src.ref.materialKey() != left.ref.materialKey() {
			return nil, "引文来自不同材料"
		}
		for _, prior := range chain[:i] {
			if sameCausalLocation(src.ref, prior.ref) && (strings.Contains(src.ref.Quote, prior.ref.Quote) ||
				strings.Contains(prior.ref.Quote, src.ref.Quote)) {
				return nil, "不同事实重复引用同一原句"
			}
		}
	}
	if w.incomplete[pair.Key] && (r.Result == "consistent" || r.Result == "unsupported" || r.Result == "uncertain") {
		return nil, "上下文超出窗口，无法核实完整关系"
	}
	return chain, ""
}

// guidance 用途 根据已核实的原文角色指出核对步骤，避免发布模型自行补写的事实。
// 参数 r 为通过引文验收的关系回执。
// 返回值 与该项实引配套的核对说明。
func (pair reviewRelation) guidance(r relationReceipt) string {
	if r.Result == "consistent" {
		return pair.Subject + "的原文相互支持。"
	}
	reason := "两处原文能否相互印证仍不明确。"
	switch r.Result {
	case "unsupported":
		reason = "现有引文之间的推导依据不足。"
	case "scope_difference":
		reason = "两处原文描述的适用范围可能不同。"
	case "conflict":
		reason = "两处原文可能存在相互矛盾的表述。"
	}
	switch pair.Key {
	case "business_consequence":
		return reason + "请核对受损的是哪项业务信息，以及信息受损如何导致所述业务后果。"
	case "service_consequence":
		return reason + "请核对中断影响的具体服务，区分直接使用者与因业务停办间接受影响的人，并核实两者之间的办理环节。"
	case "business_interest", "service_interest":
		if r.Basis == "severity" {
			return reason + "请核对实际后果的影响范围和受损情况能否支持所列损害程度。"
		}
		return reason + "请核实具体后果影响了谁、损害了哪些权益，以及这些影响如何对应所列侵害客体。"
	case "service_boundary":
		return reason + "请对照同一服务的用户范围和接入限制，核实两处规定是否互相排斥。"
	case "business_data":
		return reason + "请核对所列数据用于哪项业务，确认两处描述是否覆盖同一功能和用户。"
	case "deployment_storage":
		return reason + "请区分系统部署、主数据存储和备份位置，核实所列地点各自承担的用途。"
	case "responsibility":
		return reason + "请对照运营单位和运维单位的职责，核实两处是否将同一职责归给不同主体。"
	default:
		return reason + "请核对本分项原定等级与 R14 中对应的分项等级，再核对最终定级依据。"
	}
}

// internalAudienceSelection 用途 只认表二服务对象格中唯一实勾的内部人员选项。
// 参数 text 为服务对象值格的脱敏正文或已定位的实勾片段。
// 返回值 可在原文中连续查找的内部选项，未选、多选或类别不明时为空。
func internalAudienceSelection(text string) string {
	return singleAudienceSelection(text, "单位内部人员", "本单位内部人员", "内部人员")
}

// singleAudienceSelection 用途 仅接受唯一实勾且含义完整匹配的表二服务对象。
// 参数 text 为原件选项，labels 为同一口径下允许的标签。
// 返回值 可回引的实勾原文，未选、多选或含未确认说明时为空。
func singleAudienceSelection(text string, labels ...string) string {
	marks := markedFilingOption.FindAllString(text, 2)
	if len(marks) != 1 {
		return ""
	}
	choice := strings.TrimSpace(marks[0])
	label := strings.TrimLeft(choice, "☑☒✓✔√ 　\t0123456789０１２３４５６７８９")
	if !slices.Contains(labels, comparable(label)) {
		return ""
	}
	return choice
}

var relationStaffService = regexp.MustCompile(
	`(?:服务于|服务对象|面向|为|供)[^。；！？]{0,55}(?:工作人员|内部人员|职工|员工)`)

// publicAccessEvidence 用途 独立定位内部服务限制与公众直接操作，避免模型漏读中间段或截断其他章节时漏报。
// 参数 无。
// 返回值 同对象报告的服务范围、公众操作及必要时的表二实勾依据，证据不足时为空。
func (w relationWindow) publicAccessEvidence() []relationSource {
	var staff, public, formChoice relationSource
	var exclusive bool
	for _, src := range w.Sources {
		switch src.Section {
		case "F02":
			if choice := internalAudienceSelection(src.Text); choice != "" && src.ref.Location != "" {
				src.ref.Quote = choice
				src.ref.HighlightSnippet = boundedEvidenceQuote(choice, 25)
				src.Section = "表二 05"
				formChoice = src
			}
		case "R10", "R03":
			if exclusive || staff.Section == "R10" && src.Section == "R03" {
				continue
			}
			found, ok := w.accessQuote(src, serviceConsequence.Left, relationStaffService)
			if ok {
				staff = found
				exclusive = internalServiceOnly.MatchString(found.ref.Quote)
			}
		case "R11", "R12":
			if found, ok := w.accessQuote(src, serviceConsequence.Right, publicOnlineUse); ok {
				public = found
			}
		}
	}
	if staff.SourceID == "" || public.SourceID == "" || staff.ref.materialKey() != public.ref.materialKey() {
		return nil
	}
	if formChoice.SourceID != "" && separateMaterialSources(staff.ref, formChoice.ref) {
		return []relationSource{staff, public, formChoice}
	}
	if exclusive {
		return []relationSource{staff, public}
	}
	return nil
}

// accessQuote 用途 对整段中的服务对象或在线操作截取连续原句，复用报告引文校验。
// 参数 src 为已送审的原段，primary 为取证章节，pattern 为直接操作或服务对象模式。
// 返回值 原件可定位的连续实引及是否通过验收。
func (w relationWindow) accessQuote(src relationSource, primary string, pattern *regexp.Regexp) (relationSource, bool) {
	for _, sentence := range strings.FieldsFunc(src.Text, func(r rune) bool { return strings.ContainsRune("。；！？\n", r) }) {
		hit := pattern.FindString(sentence)
		if hit == "" || containsOne(sentence, []string{"并非", "并不", "不面向", "不提供", "未提供"}) {
			continue
		}
		if utf8.RuneCountInString(sentence) > 100 {
			sentence = hit
		}
		ref, reason := w.quote(serviceConsequence, primary, aiCitation{src.SourceID, sentence})
		if reason == "" && ref.ref.Location != "" {
			return ref, true
		}
	}
	return relationSource{}, false
}
