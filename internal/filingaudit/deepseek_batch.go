package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
)

const (
	ReviewingMaterials = "deepseek"
	SummarizingReview  = "deepseek_summary"
)

const documentReviewPrompt = `
本轮只审核这一份材料。先完成本材料可独立判断的检查，并保留能用于终审比对的原文出处。
本材料已有可核实的明确问题时标为 fail。本材料未涉及该规则或必要的跨材料比较仍待确认时，在没有明确问题的前提下标为 manual。
单件结论为 manual 时也保留已核对字段的原文。按规则优先引用能识别对象、单位、分项等级、日期、业务、部署或数据关系的实际填写值，
必要时另引显示适用条件或问题的邻近原文。只引用本件实际可读的内容，字段标签本身不能证明已经填写。`

const summaryReviewPrompt = `
本轮终审只汇总定级报告和备案表，按 rules 输出 11 项结论。fileReviews 是单件结果，sources 是本轮可引用的已脱敏摘录及结构证据。
kind=image 是经过批准的图像区域的可见观察，只能用于其 ruleId 对应的核对，图像真实性继续交人工确认。
先用 sources 核对单件摘要中的事实，再判断跨材料是否一致。摘要、模板说明、选项标签和文件名不能替代实际填报值。
只引用本轮 sources 的标识。unit 是系统名录，可用于已知值对照，在 message 说明其来源，不当作材料原文引用。

【先关联对象，再比较字段】
按同一定级对象关联表二、表三和定级报告。优先使用实际对象全称和同口径编号，结合责任单位、表次和明确上下文确认对象。
同一法人可能申报多个系统。附件同名不能证明是同一个对象，名称近似、同一模板或表格顺序也不能单独作为关联依据。
按已确认的对象关联适用的表四、表五，并按数据类别关联表六。对象、角色、时间、版本或统计范围不一致时，先核实是否可比。
关联不清时写明涉及的表、报告和缺少的关联字段，标为 manual。仍可核对各自已提供内容及其他已确认对象。

【逐项核对】
object_number。区分封面备案表编号和表二 02 的五位对象编号。前两位是编号年份的后两位，后三位是该系统在本单位定级对象中的顺序号。
定级报告已有同口径对象编号时，按同一对象与表二 02 比对。分格不清、年份口径不明或没有记录支持顺序号时列待核验，公安编号交人工复核。
表一 14 仅统计本次定级材料中的不同对象，与表二、表三及报告关联后核对总数和二至五级分项。表一 15 统计同一单位已备案通过的历史对象及本次对象，同一对象只计一次。
核对 15 的一至五级分项合计，且总数不得小于 14。历史记录缺少时保留已核对的合计与口径，标明累计实际值待核验。
本次对象数、历史累计数和数据表张数分别核对。不可根据编号后三位推算数量，或根据数量推算顺序号。
system_and_unit。比较封面、表一 01、表二 01 与报告名称。代码、区划只核对已知名录值，名称简称须有可核实的同一主体依据。
classification_date。比较表三 04 和报告定级时间，另核对表二 08 与报告投入运行时间。区分建设、运行、定级、填表、备案日期。
seals。分别保留两件材料已有的用章说明及人工复核点。文字提示、印章占位及对方材料用章不能证明本件已实际盖章。
responsible_person。分别核对 R05 主管人员及备案表已填写人员，只比较同一职责。
responsible_entity。对 R01 保留各责任主体子项及定级责任单位与 unit.Name 的核对结果。报告写下属部门时，先证实上级法人全称再比较。
表一网络安全、数据安全部门与 R01、R05 按同一角色比对。建设、运维、安全主管、定级责任分别核对，不能因单位不同直接判冲突。
assets。对 R02 保留图文一致性、设备数量差异及待复核的拓扑事项。以表二 06、07 及表四对照实际部署、互联、边界及采用技术。
表二 03、表四与 R02 比较适用技术，不能依据报告反推表内勾选。平台等级、平台运维地点和本对象等级、客户运维地点分别比较。图未送检或不可读时保留文字结论及图像核验限制。
business_description。对 R03 保留业务独立性的判断依据、正文与子系统表的差异，以及独立的互联与数据调用结果。
重点把表二 04 的业务描述当作可能较简短的摘要，按同一定级对象逐项对照报告 R03 承载业务。再核对报告 R10 系统服务描述和表二 05 中明确的服务对象、用途和覆盖范围。
摘要概括、同义表述和例举详略可视为一致。报告写了更多功能、服务对象或支撑细节时，不因表二少列举就判不一致。R10 用服务场景解释主要用途即可，不要求重复 R03 的功能清单。
明确不同的业务用途、已声明的排除项、同口径服务对象或范围矛盾才判 fail。找不到支持时用 manual，指出哪项功能或范围、缺哪处原文。释明能对应的核心功能及各方补充信息，尽量引用 businessSection 标记的三个出处。
carried_data。对 R04 保留数据类别、存储位置、数据责任、级别及使用和流转范围的核对结果，并结合 R06 核对规模。
以同一对象及数据类别比对表六的个人信息标记、级别、存储和职责。“重要及以上”可对应报告中的重要或核心数据，不能借此推断具体级别。
表六（10）单位间数据流转按外部单位及方向比对，区别同单位系统调用。第 11 项的数据处理关系分别核对，两字段不能互相代填。
protection_level。按表三 01、02、03 对照报告 R07 至 R09、R11 至 R14，分别比较客体、程度、正文等级与结论表分项及最终等级。
先按同一分项明确的正文客体和对应程度取模板交叉值，再比对报告分项结论、矩阵底纹行列和 R14，并核对备案表的实际选项及等级。即使其中一份材料缺少可比字段也保留可完成的复算和已证实的内部矛盾。
注明缺的是备案表表三的哪一项，还是报告的客体、程度、正文等级、矩阵底纹或最终结论。分别写清模板计算值、材料明示值和标记坐标。
仅据已引用的结构证据保留两张报告矩阵的坐标、底纹和固定文字差异。缺少底纹时不从文字反推标记，缺少勾选证据时不从等级反推选项。
两分项可核实时核对最终等级是否取较高者，同时保留单件中已证实的分项矛盾和待复核事项。
filing_certificate。按表二 03、表四和报告所述技术核对适用场景，检查表内平台名称、等级、编号和证明填写。仅当云计算与大数据均明确未采用时可选 not_applicable。
表五各行保留有／无状态和附件名称问题的实际位置。上级部门存在、是否审核及有无指导文件各自核对。不判断单独上传的附件内容。

【结论与修改建议】
保留备案表的模板依据定位、表号、字段、对象、补填或改选建议及勾选待核验事项。
保留定级报告的章节定位、缺项和可替换句、R 编号和模板依据。建议完善不得升级为缺陷，条件不明不得判为不适用。
同一规则存在已证实缺陷时使用 fail，即使仍有别的字段待核对。证实跨材料矛盾必须引用两份材料的原文依据，说明各自值及比较口径。
可信的单件缺项或内部矛盾可单独形成 fail。只凭终审未看到摘录不能新增原件缺项，另一份材料有对应值也不能抵消单件缺陷。
没有明确问题但仍缺对象关联、字段原文、勾选或其他必要依据时使用 manual，写清已核对内容和待证实的问题。
仅当适用检查有充分原文支持时使用 pass。单件通过不能代替跨材料核对，表内明确空白、无法读到字段和明确不适用分别处理。
同一问题只写一次并保留两处真实定位。每项 message 最多 800 字，按编号逐条写问题或待核实事项，补填、改选或改写建议另起一行。
证据优先引用支持结论的最短可核对原文，每项最多 8 条。无法证实哪个值正确时，请核实真实值后同步修改，用占位符表达未知内容。`

// MaterialReview 保存一份原件的处理状态和需要处理的规则项数量。
type MaterialReview struct {
	AttachmentID   string `json:"attachmentId"`
	FileName       string `json:"fileName"`
	Status         string `json:"status"`
	FailureReason  string `json:"failureReason,omitempty"`
	FailedChecks   int    `json:"failedChecks,omitempty"`
	ManualChecks   int    `json:"manualChecks,omitempty"`
	ActiveGroup    string `json:"activeGroup,omitempty"`
	CompletedRules int    `json:"completedRules,omitempty"`
	TotalRules     int    `json:"totalRules,omitempty"`
}

// BatchResult 承载同一次审核的原件处理记录和终审结论。
type BatchResult struct {
	Materials []MaterialReview
	Checks    []Result
}

// BatchProgress 被同步调用，用于记录当前批次处理阶段和逐件结果。
type BatchProgress func(stage string, reviews []MaterialReview, total int) error

type reviewedDocument struct {
	doc    Document
	checks []Result
}

type summaryFile struct {
	Name     string   `json:"fileName"`
	Category string   `json:"category"`
	Checks   []aiItem `json:"checks"`
}

// AssessBatch 每份材料独立审核，随后仅以本批次已验证的证据和结果执行终审。
// 参数 ctx、docs、unit、progress 为批次上下文、材料、可信名录和可选持久化回调。
// 返回值 当前批次的逐份记录、终审检查项及可能导致规则回退的错误。
func (d *DeepSeek) AssessBatch(ctx context.Context, docs []Document, unit Unit,
	progress BatchProgress,
) (BatchResult, error) {
	return d.AssessWithCheckpoints(ctx, docs, unit, progress, nil)
}

// AssessWithCheckpoints 用途 逐件审核并汇总，复用相同输入对应的已核验结论。
// 参数 ctx、docs、unit 为批次上下文、原件与单位名录，progress 记录进度，
// store 为本备案的可选检查点存储。
// 返回值 本次材料状态、终审结论及任何中断原因。
func (d *DeepSeek) AssessWithCheckpoints(ctx context.Context, docs []Document, unit Unit,
	progress BatchProgress, store ReviewCheckpoints,
) (BatchResult, error) {
	var batch BatchResult
	docs = slices.DeleteFunc(slices.Clone(docs), func(doc Document) bool {
		return doc.Kind != form && doc.Kind != report
	})
	if len(docs) == 0 {
		return batch, ErrNoReviewMaterials
	}
	if progress == nil {
		progress = func(string, []MaterialReview, int) error { return nil }
	}
	var batchKey string
	var docKeys []string
	if store != nil {
		var err error
		batchKey, docKeys, err = d.checkpointKeys(docs, unit)
		if err != nil {
			return batch, err
		}
		cached, hit, err := store.Load(ctx, batchKey)
		if err != nil {
			return batch, err
		}
		if hit && len(cached.Materials) == len(docs) && reusableChecks(cached.Checks) {
			return cached, progress(ReviewingMaterials, cached.Materials, len(docs))
		}
	}
	reviewed, err := d.reviewDocuments(ctx, docs, unit, progress, &batch, store, docKeys)
	if err != nil && (!errors.Is(err, ErrNoEvidence) || !slices.ContainsFunc(reviewed, func(item reviewedDocument) bool {
		return len(item.checks) != 0
	})) {
		return batch, err
	}
	if err := d.followupDocuments(ctx, reviewed, unit, progress, &batch, store); err != nil {
		return batch, err
	}
	if err := progress(SummarizingReview, batch.Materials, len(docs)); err != nil {
		return batch, err
	}
	readable := slices.DeleteFunc(slices.Clone(reviewed), func(item reviewedDocument) bool { return len(item.checks) == 0 })
	batch.Checks, err = d.summarizeReviews(ctx, readable, unit, store)
	if err == nil && store != nil && reusableBatch(batch, reviewed) {
		err = store.Save(ctx, batchKey, batch)
	}
	return batch, err
}

// reusableBatch 用途 确保整批及参与汇总的每份材料都通过了证据校验。
// 参数 batch 为最终结论，files 为逐件核验结果。
// 返回值 整批结论可安全复用时为真。
func reusableBatch(batch BatchResult, files []reviewedDocument) bool {
	if !reusableChecks(batch.Checks) {
		return false
	}
	for _, file := range files {
		if !reusableChecks(file.checks) || hasPendingVisualEvidence(file) {
			return false
		}
	}
	return true
}

type documentReviewResult struct {
	index  int
	checks []Result
	err    error
}

// reviewDocuments 用途 并行发出单件模型请求，由当前执行者按输入顺序记录状态、缓存和终审输入。
// 参数 ctx、docs、unit 为审核上下文、原件和名录，progress、batch 记录本批进度，
// store、keys 为可选的检查点存储和单件指纹。
// 返回值 已核验的单件结论及无法完成批次的原因。
func (d *DeepSeek) reviewDocuments(ctx context.Context, docs []Document, unit Unit,
	progress BatchProgress, batch *BatchResult, store ReviewCheckpoints, keys []string,
) ([]reviewedDocument, error) {
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	if observe, ok := ctx.Value(usageObserverKey).(func(context.Context, Usage)); ok && observe != nil {
		var observeLock sync.Mutex
		ctx = WithUsageObserver(ctx, func(callCtx context.Context, usage Usage) {
			observeLock.Lock()
			defer observeLock.Unlock()
			observe(callCtx, usage)
		})
	}
	completed := make(chan documentReviewResult, maxConcurrentModelRequests)
	states := make([]MaterialReview, len(docs))
	verified := make([]reviewedDocument, len(docs))
	queue := make([]int, len(docs))
	attempts := make([]int, len(docs))
	grouped := make([]int, 0, len(docs))
	for i, doc := range docs {
		queue[i] = i
		states[i] = materialOutcome(doc, nil, nil)
		states[i].Status = "pending"
	}
	if err := progress(ReviewingMaterials, states, len(docs)); err != nil {
		return nil, err
	}
	var reviewErr error
	for next, active := 0, 0; next < len(queue) || active > 0; {
		var slot chan struct{}
		if next < len(queue) && active < maxConcurrentModelRequests {
			index := queue[next]
			var cache ReviewCheckpoints
			if attempts[index] == 0 {
				cache = store
			}
			cached, hit, err := loadDocumentReview(ctx, cache, keys, index)
			if err != nil {
				return nil, err
			}
			if hit {
				result := documentReviewResult{index: index, checks: cached}
				if err := recordDocumentReview(ctx, result, docs, verified, states, batch, nil, keys, progress); err != nil {
					return nil, err
				}
				next++
				continue
			}
			if attempts[index] == 0 {
				useGroups, err := useGroupedReview(ctx, store, documentScope(keys, index), isLongReport(docs[index]))
				if err != nil {
					return nil, err
				}
				if useGroups {
					grouped = append(grouped, index)
					next++
					continue
				}
			}
			slot = d.slots
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case slot <- struct{}{}:
			if store != nil {
				if err := store.BeforeRequest(ctx); err != nil {
					<-slot
					return nil, err
				}
			}
			index := queue[next]
			retry := attempts[index] > 0
			if !retry {
				states[index].Status = "reviewing"
				if err := progress(ReviewingMaterials, states, len(docs)); err != nil {
					<-slot
					return nil, err
				}
			}
			attempts[index]++
			next++
			active++
			workers.Go(func() {
				defer func() { <-slot }()
				checks, err := d.reviewDocument(ctx, docs[index], unit, retry)
				completed <- documentReviewResult{index: index, checks: checks, err: err}
			})
		case result := <-completed:
			active--
			if errors.Is(result.err, modelOutputLimit) && attempts[result.index] == 1 {
				queue = append(queue, result.index)
				states[result.index].Status = "retrying"
				if err := progress(ReviewingMaterials, states, len(docs)); err != nil {
					return nil, err
				}
				continue
			}
			if errors.Is(result.err, modelOutputLimit) && docs[result.index].Kind == report {
				grouped = append(grouped, result.index)
				continue
			}
			if err := recordDocumentReview(ctx, result, docs, verified, states, batch, store, keys, progress); err != nil {
				return nil, err
			}
			if result.err != nil && (reviewErr == nil || !errors.Is(result.err, ErrNoEvidence)) {
				reviewErr = result.err
			}
		}
	}
	for _, index := range grouped {
		checks, err := d.reviewDocumentGroups(ctx, docs[index], unit, documentScope(keys, index), store,
			func(label string, done, total int) error {
				state := &states[index]
				if state.Status == "pending" {
					state.Status = "reviewing"
				}
				state.ActiveGroup, state.CompletedRules, state.TotalRules = label, done, total
				return progress(ReviewingMaterials, slices.Clone(states), len(docs))
			})
		states[index].TotalRules = len(catalog)
		result := documentReviewResult{index: index, checks: checks, err: err}
		if err := recordDocumentReview(ctx, result, docs, verified, states, batch, store, keys, progress); err != nil {
			return nil, err
		}
		if err != nil {
			reviewErr = err
		}
	}
	return verified, reviewErr
}

// documentScope 用途为获取当前材料分组所使用的业务检查点范围。
// 参数 keys、index 为可选材料指纹列表和当前下标。
// 返回值 存储可用时返回真实材料指纹，纯内存审核时返回空。
func documentScope(keys []string, index int) string {
	if len(keys) == 0 {
		return ""
	}
	return keys[index]
}

// loadDocumentReview 用途 读取已核验的单件检查点。
// 参数 ctx、store、keys、index 为当前执行上下文、可选存储、指纹列表和原件位置。
// 返回值 已核验结论、是否命中及存储错误。
func loadDocumentReview(ctx context.Context, store ReviewCheckpoints, keys []string, index int) ([]Result, bool, error) {
	if store == nil {
		return nil, false, ctx.Err()
	}
	cached, hit, err := store.Load(ctx, keys[index])
	return cached.Checks, hit && reusableChecks(cached.Checks), err
}

// recordDocumentReview 用途 保存成功单件并更新按原件顺序排列的逐件处理进度。
// 参数 ctx、result、docs、verified、states 为当前执行上下文、单件结果、原件和逐件状态，
// batch、store、keys、progress 为批次结果、可选检查点、指纹及进度回调。
// 返回值 状态或检查点写入错误。
func recordDocumentReview(ctx context.Context, result documentReviewResult, docs []Document,
	verified []reviewedDocument, states []MaterialReview, batch *BatchResult,
	store ReviewCheckpoints, keys []string, progress BatchProgress,
) error {
	index, checks := result.index, result.checks
	if result.err == nil {
		if store != nil && reusableChecks(checks) {
			if err := store.Save(ctx, keys[index], BatchResult{Checks: checks}); err != nil {
				return err
			}
		}
		verified[index] = reviewedDocument{docs[index], checks}
	}
	state := materialOutcome(docs[index], checks, result.err)
	if states[index].TotalRules != 0 {
		state.TotalRules, state.CompletedRules = states[index].TotalRules, len(checks)
	}
	states[index] = state
	batch.Materials = slices.Clone(states)
	return progress(ReviewingMaterials, batch.Materials, len(docs))
}

// reviewDocument 用途 按原件类别使用一份原件的脱敏文字摘录审核。
// 参数 ctx、doc、unit 为本轮上下文、单件原件和可信名录。
// 返回值 该文档的 11 项核验结果或模型错误。
func (d *DeepSeek) reviewDocument(ctx context.Context, doc Document, unit Unit, retry bool) ([]Result, error) {
	sources, truncated := prepareAISources(doc)
	if len(sources) == 0 {
		return unreadableTextChecks(doc)
	}
	input, err := d.requestBody(sources, unit, doc.Kind, truncated)
	if err == nil && retry {
		input, err = d.increaseOutputBudget(input)
	}
	if err != nil {
		return nil, err
	}
	return d.completeReview(ctx, ReviewingMaterials, input, sources)
}

// materialOutcome 记录单件处理状态，避免向列表接口输出原始模型响应。
// 参数 doc、checks、err 为单件材料、已核验结果和执行错误。
// 返回值 可存储和展示的单件审核记录。
func materialOutcome(doc Document, checks []Result, err error) MaterialReview {
	result := MaterialReview{AttachmentID: doc.AttachmentID, FileName: doc.FileName, Status: "reviewed"}
	switch {
	case errors.Is(err, ErrNoEvidence):
		result.Status = "unreadable"
	case err != nil:
		result.Status = "failed"
		result.FailureReason = ModelFailureMessage(err)
	}
	for _, check := range checks {
		switch check.Status {
		case "fail":
			result.FailedChecks++
		case "manual":
			result.ManualChecks++
		}
	}
	return result
}

// maskedUnit 为模型输入中的名录信息应用与材料相同的脱敏。
// 参数 unit 为备案当前绑定的可信单位。
// 返回值 可用于模型比对的名录信息。
func maskedUnit(unit Unit) Unit {
	return Unit{maskPersonalData(unit.Name), maskPersonalData(unit.Code), maskPersonalData(unit.District)}
}

// summarizeReviews 构建只包含单件核验结果及其来源的终审请求。
// 参数 ctx、files、unit 为批次上下文、逐件核验结果和可信名录。
// 返回值 具有本轮真实原件出处的 11 项终审结论或模型错误。
func (d *DeepSeek) summarizeReviews(ctx context.Context, files []reviewedDocument, unit Unit, store ReviewCheckpoints) ([]Result, error) {
	reviews, sources := summarySources(files)
	refs := make([]promptSource, 0, len(sources))
	for _, source := range sources {
		refs = append(refs, source.Prompt)
	}
	payload, err := json.Marshal(struct {
		Rules   []Rule         `json:"rules"`
		Unit    Unit           `json:"unit"`
		Files   []summaryFile  `json:"fileReviews"`
		Sources []promptSource `json:"sources"`
	}{Rules(), maskedUnit(unit), reviews, refs})
	if err != nil {
		return nil, err
	}
	request, err := json.Marshal(completionInput{d.config.Model, d.config.ReasoningEffort, d.outputBudget(SummarizingReview),
		[]aiMessage{{"system", auditSystemPrompt + summaryReviewPrompt}, {"user", string(payload)}},
		map[string]string{"type": "json_object"}})
	if err != nil {
		return nil, err
	}
	var results []Result
	scope, err := fingerprint(checkpointProtocol, "summary", d.Profile(), request)
	if err != nil {
		return nil, err
	}
	grouped, err := useGroupedReview(ctx, store, scope, len(payload) > 240<<10)
	if err != nil {
		return nil, err
	}
	if !grouped {
		err = d.runConversationRequest(ctx, SummarizingReview, request, store, func(raw []byte) (bool, error) {
			var validationErr error
			results, validationErr = validateAIItems(raw, sources)
			return hasInvalidReviewEvidence(results), validationErr
		})
	}
	if grouped || errors.Is(err, modelOutputLimit) {
		results, err = d.summarizeGroups(ctx, reviews, sources, unit, scope, store)
	}
	preserveDocumentIssues(results, files)
	preserveVerifiedComparisons(results, files)
	preserveReportGradeConflicts(results, files)
	return results, err
}

// completeReview 用途 提交本轮审核并核验模型正文中的规则和引用。
// 参数 ctx、stage、request、sources 为任务上下文、阶段、模型请求及本轮真实依据。
// 返回值 已核验的规则结论或模型错误。
func (d *DeepSeek) completeReview(ctx context.Context, stage string,
	request []byte, sources []preparedSource,
) ([]Result, error) {
	var results []Result
	_, err := d.complete(withUsageStage(ctx, stage), request, func(raw []byte) (bool, error) {
		var validationErr error
		results, validationErr = validateAIItems(raw, sources)
		return slices.ContainsFunc(results, func(item Result) bool {
			return item.Message == invalidEvidenceMessage
		}), validationErr
	})
	return results, err
}

// summarySources 为本批次的已核验出处重新编号，不传递单件会话历史或原图。
// 参数 files 为本次逐件审核的可信结果。
// 返回值 终审用的单件结论和批次内可引用的出处。
func summarySources(files []reviewedDocument) ([]summaryFile, []preparedSource) {
	var reports []summaryFile
	var sources []preparedSource
	index := make(map[Evidence]string)
	type documentKey struct{ attachment, name string }
	owners := make(map[documentKey]Document, len(files))
	matrices := make(map[documentKey]map[string]*matrixCell)
	for _, file := range files {
		key := documentKey{file.doc.AttachmentID, file.doc.FileName}
		owners[key] = file.doc
		for _, line := range file.doc.Lines {
			if file.doc.Kind == report && line.Matrix != nil {
				if matrices[key] == nil {
					matrices[key] = make(map[string]*matrixCell)
				}
				matrices[key][line.Location] = line.Matrix
			}
		}
	}
	for _, file := range files {
		report := summaryFile{Name: maskPersonalData(file.doc.FileName), Category: file.doc.Kind}

		for _, check := range file.checks {
			citations := make([]aiCitation, 0, len(check.Evidence))
			for _, ref := range check.Evidence {
				id, ok := index[ref]
				if !ok {
					key := documentKey{ref.AttachmentID, ref.FileName}
					owner := owners[key]
					entry := aiSource(len(sources)+1, owner, ref.Location)
					entry.Prompt.Text = maskPersonalData(ref.Quote)
					entry.Prompt.Matrix = matrices[key][ref.Location]
					if ref.Kind == "image" {
						entry.Prompt.Kind, entry.Prompt.RuleID = ref.Kind, check.RuleID
					}
					entry.Ref = ref
					sources = append(sources, entry)
					id = entry.Prompt.ID
					index[ref] = id
				}
				citations = append(citations, aiCitation{SourceID: id})
			}
			report.Checks = append(report.Checks, aiItem{check.RuleID, check.Status, maskPersonalData(check.Message), citations})
		}
		reports = append(reports, report)
	}
	return reports, appendBusinessSources(files, sources, index)
}

// appendBusinessSources 用途为将可定位的三处业务原文带入材料对照和终审。
// 参数 files、sources、index 为本批原件、已有来源和出处编号。
// 返回值 补充业务来源后的引用表。
func appendBusinessSources(files []reviewedDocument, sources []preparedSource, index map[Evidence]string) []preparedSource {
	positions := make(map[string]int, len(sources))
	for n, source := range sources {
		positions[source.Prompt.ID] = n
	}
	for _, file := range files {
		counts := make(map[string]int)
		for _, passage := range businessPassages(file.doc) {
			ref := passage.value.source
			if ref.Quote == "" || counts[passage.section] >= 3 || len(sources) >= 200 {
				continue
			}
			counts[passage.section]++
			if id, ok := index[ref]; ok {
				sources[positions[id]].Prompt.BusinessSection = passage.section
				continue
			}
			entry := aiSource(len(sources)+1, file.doc, ref.Location)
			entry.Prompt.Text = ref.Quote
			entry.Prompt.BusinessSection = passage.section
			entry.Prompt.RuleID = "business_description"
			entry.Ref = ref
			index[ref] = entry.Prompt.ID
			positions[entry.Prompt.ID] = len(sources)
			sources = append(sources, entry)
		}
	}
	return sources
}

// preserveDocumentIssues 用途 将仍有单件明确问题的终审通过项交回人工复核并保留专项建议。
// 参数 results 和 files 分别为终审核验结果和本次真实的单件检查。
// 返回值 无。
func preserveDocumentIssues(results []Result, files []reviewedDocument) {
	for idx, result := range results {
		if result.Status != "pass" && result.Status != "not_applicable" {
			continue
		}
		for _, file := range files {
			found := slices.IndexFunc(file.checks, func(item Result) bool {
				return item.RuleID == result.RuleID && item.Status == "fail"
			})
			isSpecialized := file.doc.Kind == report || file.doc.Kind == form
			if found < 0 || (results[idx].Status == "manual" && file.doc.Kind != report) {
				continue
			}
			results[idx] = file.checks[found]
			results[idx].Status = "manual"
			if file.doc.Kind == report {
				break
			}
			if !isSpecialized {
				results[idx].Message = "单件审核发现明确问题，请结合原件复核。"
			}
		}
	}
}

// preserveVerifiedComparisons 用途为保留已由双方原文证实的跨材料矛盾。
// 参数 results 为终审结论，files 为本次各材料的已核验结果。
// 返回值 无。
func preserveVerifiedComparisons(results []Result, files []reviewedDocument) {
	for i, result := range results {
		for _, file := range files {
			for _, check := range file.checks {
				if check.RuleID == result.RuleID && check.CrossMaterial {
					if results[i].Status == "fail" {
						check = mergeProvenIssues(check, results[i])
					}
					results[i] = check
				}
			}
		}
	}
}

// preserveReportGradeConflicts 用途为防止终审遗漏本地复算确认的定级矩阵及等级矛盾。
// 参数 results 为终审结论，files 为本次材料和单件结果。
// 返回值 无。
func preserveReportGradeConflicts(results []Result, files []reviewedDocument) {
	levelIndex := slices.IndexFunc(results, func(check Result) bool { return check.RuleID == "protection_level" })
	if levelIndex < 0 {
		return
	}
	var evidence evaluation
	for _, file := range files {
		if file.doc.Kind == report {
			checkReportProtection(&evidence, file.doc)
		}
	}
	if len(evidence.Failed) == 0 {
		return
	}
	confirmed := Result{RuleID: "protection_level", Status: "fail",
		Message: strings.Join(evidence.Failed, "。") + "。", Evidence: evidence.Evidence}
	existing := results[levelIndex]
	switch {
	case existing.CrossMaterial:
		confirmed = mergeProvenIssues(existing, confirmed)
	case existing.Status == "fail":
		confirmed = mergeProvenIssues(confirmed, existing)
	}
	results[levelIndex] = confirmed
}
