package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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
先用 sources 核对单件摘要中的事实，再判断跨材料是否一致。摘要、模板说明、选项标签和文件名不能替代实际填报值。
只引用本轮 sources 的标识。unit 是系统名录，可用于已知值对照，在 message 说明其来源，不当作材料原文引用。

【先关联对象，再比较字段】
按同一定级对象关联表二、表三和定级报告。优先使用实际对象全称和同口径编号，结合责任单位、表次和明确上下文确认对象。
同一法人可能申报多个系统。附件同名不能证明是同一个对象，名称近似、同一模板或表格顺序也不能单独作为关联依据。
按已确认的对象关联适用的表四、表五，并按数据类别关联表六。对象、角色、时间、版本或统计范围不一致时，先核实是否可比。
关联不清时写明涉及的表、报告和缺少的关联字段，标为 manual。仍可核对各自已提供内容及其他已确认对象。

【逐项核对】
object_number。区分封面备案表编号和表二对象编号。按实际对象比对同口径编号，公安编号交人工复核。
核对表一 14、本次表二和表三对象及对应分级数量。表一 15 是历史已备案加本次的总数。本次对象数、历史累计数和数据表张数分别核对。
system_and_unit。比较封面、表一 01、表二 01 与报告名称。代码、区划只核对已知名录值，名称简称须有可核实的同一主体依据。
classification_date。比较表三 04 和报告定级时间，另核对表二 08 与报告投入运行时间。区分建设、运行、定级、填表、备案日期。
seals。分别保留两件材料已有的用章说明及人工复核点。文字提示、印章占位及对方材料用章不能证明本件已实际盖章。
responsible_person。按角色核对 R05 的主管人员及报告职责，保留表内人员和专家评审状态字段结论。不同职责可由不同人员承担。
responsible_entity。对 R01 保留各责任主体子项及定级责任单位与 unit.Name 的核对结果。报告写下属部门时，先证实上级法人全称再比较。
表一网络安全、数据安全部门与 R01、R05 按同一角色比对。建设、运维、安全主管、定级责任分别核对，不能因单位不同直接判冲突。
assets。对 R02 保留图文一致性、设备数量差异及待复核的拓扑事项。以表二 06、07 及表四对照实际部署、互联、边界及采用技术。
平台等级、平台运维地点和本对象等级、客户运维地点分别比较。图未送检或不可读时保留文字结论及图像核验限制。
business_description。对 R03 保留业务独立性的判断依据、正文与子系统表的差异，以及独立的互联与数据调用结果。
表二 04、05 与报告 R03、R10 比较业务功能、服务对象和覆盖范围。表二 03、表四与 R02 比较适用技术，不能依据报告反推表内勾选。
carried_data。对 R04 保留数据类别、存储位置、数据责任、级别及使用和流转范围的核对结果，并结合 R06 核对规模。
以同一对象及数据类别比对表六的个人信息标记、级别、存储和职责。“重要及以上”可对应报告中的重要或核心数据，不能借此推断具体级别。
表六（10）单位间数据流转按外部单位及方向比对，区别同单位系统调用。第 11 项的数据处理关系分别核对，两字段不能互相代填。
protection_level。按表三 01、02、03 对照报告 R07 至 R09、R11 至 R14，分别比较客体、程度、正文等级与结论表分项及最终等级。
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
同一问题去重并保留两处真实定位。每项 message 最多 800 字，先写已证实的问题，再写待复核项及具体补填、改选或改写位置。
证据优先引用支持结论的最短可核对原文，每项最多 8 条。无法证实哪个值正确时，请核实真实值后同步修改，用占位符表达未知内容。`

// MaterialReview 保存一份原件的处理状态和需要处理的规则项数量。
type MaterialReview struct {
	AttachmentID string `json:"attachmentId"`
	FileName     string `json:"fileName"`
	Status       string `json:"status"`
	FailedChecks int    `json:"failedChecks,omitempty"`
	ManualChecks int    `json:"manualChecks,omitempty"`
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
	if err != nil {
		return batch, err
	}
	if err := progress(SummarizingReview, batch.Materials, len(docs)); err != nil {
		return batch, err
	}
	if store != nil {
		if err := store.BeforeRequest(ctx); err != nil {
			return batch, err
		}
	}
	batch.Checks, err = d.summarizeReviews(ctx, reviewed, unit)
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
		if !reusableChecks(file.checks) {
			return false
		}
	}
	return true
}

// reviewDocuments 对本次快照逐份发起无历史消息的模型调用，随后记录实际状态。
// 参数 ctx、docs、unit、progress、batch 为审核上下文、原件、名录、进度回调与本批记录，
// store、keys 为可选复用存储及按原件排列的指纹。
// 返回值 可用于终审的已核验材料结果，或不可完整汇总的原因。
func (d *DeepSeek) reviewDocuments(ctx context.Context, docs []Document, unit Unit,
	progress BatchProgress, batch *BatchResult, store ReviewCheckpoints, keys []string,
) ([]reviewedDocument, error) {
	if err := progress(ReviewingMaterials, nil, len(docs)); err != nil {
		return nil, err
	}
	reviewed := make([]reviewedDocument, 0, len(docs))
	var reviewErr error
	for index, doc := range docs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var key string
		if store != nil {
			key = keys[index]
		}
		checks, err, checkpointErr := d.reviewWithCheckpoint(ctx, doc, unit, store, key)
		if checkpointErr != nil {
			return nil, checkpointErr
		}
		batch.Materials = append(batch.Materials, materialOutcome(doc, checks, err))
		if err := progress(ReviewingMaterials, batch.Materials, len(docs)); err != nil {
			return nil, err
		}
		if err != nil {
			if reviewErr == nil || !errors.Is(err, ErrNoEvidence) {
				reviewErr = err
			}
			continue
		}
		reviewed = append(reviewed, reviewedDocument{doc, checks})
	}
	return reviewed, reviewErr
}

// reviewWithCheckpoint 用途 在调用模型前检查单件是否已有可复用的原文结论。
// 参数 ctx、doc、unit 为本次审核输入，store、key 为复用存储及输入指纹。
// 返回值 逐项结论、模型错误及独立的存储错误。
func (d *DeepSeek) reviewWithCheckpoint(ctx context.Context, doc Document, unit Unit,
	store ReviewCheckpoints, key string,
) ([]Result, error, error) {
	if store != nil {
		cached, hit, err := store.Load(ctx, key)
		if err != nil {
			return nil, nil, err
		}
		if hit && reusableChecks(cached.Checks) {
			return cached.Checks, nil, nil
		}
		if err := store.BeforeRequest(ctx); err != nil {
			return nil, nil, err
		}
	}
	checks, err := d.reviewDocument(ctx, doc, unit)
	if err == nil && store != nil && reusableChecks(checks) {
		return checks, nil, store.Save(ctx, key, BatchResult{Checks: checks})
	}
	return checks, err, nil
}

// reviewDocument 用途 按原件类别使用一份原件的脱敏文字摘录审核。
// 参数 ctx、doc、unit 为本轮上下文、单件原件和可信名录。
// 返回值 该文档的 11 项核验结果或模型错误。
func (d *DeepSeek) reviewDocument(ctx context.Context, doc Document, unit Unit) ([]Result, error) {
	sources, truncated := prepareAISources(doc)
	if len(sources) == 0 {
		return nil, ErrNoEvidence
	}
	input, err := d.requestBody(sources, unit, doc.Kind, truncated)
	if err != nil {
		return nil, err
	}
	raw, err := d.complete(withUsageStage(ctx, ReviewingMaterials), input)
	if err != nil {
		return nil, err
	}
	return validateAIItems(raw, sources)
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
func (d *DeepSeek) summarizeReviews(ctx context.Context, files []reviewedDocument, unit Unit) ([]Result, error) {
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
	}{aiRules(), maskedUnit(unit), reviews, refs})
	if err != nil {
		return nil, err
	}
	if len(payload) > 240<<10 {
		return nil, errors.New("终审汇总超出输入范围")
	}
	request, err := json.Marshal(completionInput{d.config.Model, d.config.ReasoningEffort, d.config.MaxTokens,
		[]aiMessage{{"system", auditSystemPrompt + summaryReviewPrompt}, {"user", string(payload)}},
		map[string]string{"type": "json_object"}})
	if err != nil {
		return nil, err
	}
	raw, err := d.complete(withUsageStage(ctx, SummarizingReview), request)
	if err != nil {
		return nil, err
	}
	results, err := validateAIItems(raw, sources)
	preserveDocumentIssues(results, files)
	return results, err
}

// summarySources 为本批次的已核验出处重新编号，不传递单件会话历史或原图。
// 参数 files 为本次逐件审核的可信结果。
// 返回值 终审用的单件结论和批次内可引用的出处。
func summarySources(files []reviewedDocument) ([]summaryFile, []preparedSource) {
	var reports []summaryFile
	var sources []preparedSource
	index := make(map[Evidence]string)
	for _, file := range files {
		report := summaryFile{Name: maskPersonalData(file.doc.FileName), Category: file.doc.Kind}
		matrices := make(map[string]*matrixCell)
		for _, line := range file.doc.Lines {
			if file.doc.Kind == "classification_report" && line.Matrix != nil {
				matrices[line.Location] = line.Matrix
			}
		}
		for _, check := range file.checks {
			citations := make([]aiCitation, 0, len(check.Evidence))
			for _, ref := range check.Evidence {
				id, ok := index[ref]
				if !ok {
					entry := aiSource(len(sources)+1, file.doc, ref.Location)
					entry.Prompt.Text = maskPersonalData(ref.Quote)
					entry.Prompt.Matrix = matrices[ref.Location]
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
	return reports, sources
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
