package filingaudit

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	ReviewingMaterials = "deepseek"
	SummarizingReview  = "deepseek_summary"
)

// ErrSummaryInputTooLarge 表示 AI 汇总超限，已返回本地规则和可用的单件发现。
var ErrSummaryInputTooLarge = errors.New("终审汇总超出输入范围")

const documentReviewPrompt = `

【逐份审核】
本轮只审核当前文件。区分本件可确认的事实、本件已证实的问题和需要其他材料才能判断的事项。
本件有原件证据支持的明确缺陷时使用 fail，待跨材料确认不抵消已证实的缺陷。当前材料不承担该项检查时用 manual 并写【本件无对应内容】。
只有本件可承担且已有充分证据、无需跨材料确认时，才给该规则 pass。顶层 responsible_person 的 pass 须有对应签字图像。
需跨材料比对的规则用【待比对】，即使状态为 manual，也保留当前材料可读的字段值及证据。优先记录对象、单位、日期和各类等级，
以及本件承载的网络性质、业务或服务范围、数据及流转、责任主体、新技术和备案证明字段。写清待比对的文件和字段。
报告自身的正文、图像、矩阵等尚未核实的事项用【待核实】。只有确认相关范围已完整覆盖，才可根据未出现的内容判定缺项。
textExcerptTruncated 为 true 时，按实际可见范围审查并指出未覆盖的内容。
可见空项、确属未填的占位或直接矛盾可以作为明确缺陷。摘录截断、未提供图像或表格不可读时，具体说明待核验范围。
审核备案表时，在本件完成行政区划代码的四位数字校验及隶属关系的勾选计数。核对隶属关系全部选项，包括换行的县和其他。
仅列出选项、抽取结果出现普通括号或图像看不清时，视为勾选状态不明。单位类型、行业类别等其他栏的勾选不计入。
按同一个表三核对定级时间和填表日期，清晰且日期不同就判本件缺陷。两栏一致时记录已核对事实。缺少其他材料不影响这项表内核对。
投入运行日期、审核日期和专家评审日期不得代替填表日期。
备案表保留第 08 栏网络安全责任部门联系人姓名，定级报告保留 R05 直接负责的主管人员姓名，各自引用姓名和所在栏或句子。
跨材料姓名一致性留给汇总核对。职务称谓、部门写法和身份证号码不作为本项姓名一致性的前提。
备案表「网络服务情况」的服务对象按原件勾选核对。看到 ☑3 两者均包括，须记录这项实选及原文，解释为同时覆盖内部人员和社会公众。
服务范围是地理范围，按它自己的选中项单独记录。确认不了勾选符号时只说明读不到标记，不从选项排版猜测未勾选。
对表四云计算、大数据的「是／否」以及责任主体、服务模式、部署模式，逐栏读取明确选中的记号并分别保留引文。
来源 certificateImageFor 为 cloud 或 bigdata 时，表示对应证明栏的原件内嵌图位置。含文字的该类来源只证明图片存在；带图像的来源可继续核对内容。
仅当本件原文足以判断云计算和大数据均未采用时，备案证明规则才可给 not_applicable。`

const summaryReviewPrompt = `

【汇总审核】
本轮审核同一备案的全部 fileReviews 及重新编号的 sources。逐份识别具体问题、R 编号、原件位置和证据。
无标签的单件说明按其文字和证据判断；依据不足时保留具体疑点和原位置，标为【待核实】。
按同一对象、字段含义、角色、时间和口径逐份比对。分别比较最终等级、业务信息等级、系统服务等级中实际对应的字段。
需要三份来源时，每份均有可引用值才可写三份一致。缺少哪份材料、哪个字段或原文时逐一说明。
保留备案表行政区划代码格式、隶属关系勾选数及定级时间与填表日期的表内结论。代码和勾选数只依据备案表原件。
表内日期按同一份备案表、同一个表三归组，分别保留两栏出处。另列已有原文支持的跨材料同类日期比对。
缺定级报告或专家意见仅影响相应跨材料比对。备案表两栏同一天时不得因外部材料缺失而将表内核对写为待核实。
分别引用备案表第 08 栏网络安全责任部门联系人和定级报告 R05 直接负责的主管人员姓名。同名则记录已核对事实，姓名不同则记跨材料缺陷。
姓名相同即满足本项，职务、部门称谓和身份证号码的写法不得导致本项转人工。专家签字单独按图像核验。
优先核对备案表服务对象的勾选原文。3「两者均包括」有效时无需补勾 1、2，服务对象本身也无需因选项 1、2 为空再待核实。
将报告业务描述和系统服务描述按同一对象与口径合并理解。某段面向内部人员、另一段提到社会公众可以同时成立。
服务对象冲突要引用同一范围内明确排除某类人群的原文。地理服务范围独立核对。
已能读取的勾选标记优先于单件阶段的「未见选定标记」描述，按云计算和大数据两个栏位分别核对。
证明栏的内嵌图片属于已提供材料。汇总保留图片出处，分别判断是否已附图片和内容能否核验。附件名空白不能成为缺件或补传理由。
只引用本轮 sources 的标识。图像只提供单件阶段已核验的出处和观察。仅有单件摘录及结论时，不能新增对原件缺项或矩阵、盖章和拓扑的判断。

【保留、结清和归并】
保留定级报告的章节定位、缺项和可替换句，以及前后不一致和需人工复核的事项。已有证据支持的明确缺陷保持 fail。
跨材料字段一致不能消解报告内部的问题。系统会逐行合并单件报告的【明确缺陷】和【待核实】，沿用其原文及证据。
汇总 message 只写新增的跨材料发现及比对事实。已记录的报告内问题无需复制或改写。需要说明沿用时，单列 ` + carriedReportFindingPrefix + `。
输出独立的待核实事项时用 ` + newUnresolvedPrefix + ` 开头，单独成行，并指出单件尚未涵盖的原件、字段或核验动作。已有缺口不因换一种说法成为新增事项。
新增的跨材料差异用 ` + crossMaterialDefectPrefix + ` 单独记录不同文件、同口径字段及各自的值和证据，适用明确缺陷的 fail 判定。
每条新增缺陷或待核实发现的 text，以及无 findings 时相应的 message，先用一句话给出审核结论，再列依据与补正动作。
首句写清哪份材料的哪个字段缺失、哪里不符合要求、哪两份材料对同一字段记载不一致，或哪些内容因证据不足仍待核实。
不一致时优先在首句并列材料与实填值，缺项须有可核验范围支持，待核实事项单列并写明原因。避免只写“材料不符合”或“请核对”。
例如“备案表表三填写最终等级为第三级，定级报告结论表填写第二级，二者不一致。”或“报告盖章页图像不清，印章待核实。”
报告内已有 R09 或 R14 缺陷时，如实保留 fail，并引用相应依据；已记录的缺陷不用另写一行。
【待比对】只有在所需材料和同口径字段均有出处后才结清。备案表与定级报告所填最终等级一致时，系统会附上双方原文。其他字段一致时用 ` + comparedFactPrefix + ` 单独写实际比对的文件、字段和值，并附其出处。
已确认的报告人员填写或专家签字也可用该标签单独说明。该标签只记录有依据的局部事实。依据不足时写清新增待核实项。
报告正文、矩阵、图像不可核验和适用条件不明时，只有针对该事项的证据才能结清。不能用其他字段一致来代替核验。
【本件无对应内容】用于材料分工，查找实际承担该项的原件。各来源整体仍不足时才记录为汇总待核实事项。
建议完善不得升级为缺陷，条件不明不得判为不适用。
已有的建议完善由系统保留。汇总只添加有独立位置、条件或修改动作的建议，同一建议的措辞调整无需再列。

保留单件主归属。R05 的单位及职责归 responsible_entity，人员填写归 responsible_person。
R14 的对象名称归 system_and_unit，等级及结论表中的等级关系归 protection_level。
跨材料新发现的名称差异归 system_and_unit，日期差异归 classification_date，角色与职责差异归 responsible_entity。
同一缺陷且一次补正能解决时合并并保留全部关联 R 编号、原件位置和证据。条目相同但需要分别处理的问题逐条列出。
同一问题涉及多个规则时，在主归属项记完整问题；其他项按自身的证据判断，并可指向主归属项。

【汇总核对】
每条单件明确缺陷和待核实事项都须有去向，即保留、合并后仍可定位、或有针对性的证据结清。
特别检查 protection_level 下的业务信息等级、系统服务等级、两张矩阵及最终等级能否逐一辨认。
例如 R09 表一等级错误、R13 表二涂黑无法核验、R14 最终等级未取较高者，即使备案表与报告填写一致，也要保留三条，状态为 fail。
responsible_person 分别说明报告责任人填写、与备案表第 08 栏的姓名一致性和需对应图像核验的专家签字，最后给顶层状态。
保留模板依据和具体补正动作。超过单项容量时按通用输出要求压缩，明确指出尚未展开的范围。`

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
	Materials     []MaterialReview
	Checks        []Result
	Coverage      *Coverage `json:"coverage,omitempty"`
	IndustryType  string    `json:"industryType,omitempty"`
	PartialChecks []Result  `json:"-"`
}

// BatchProgress 被同步调用，用于记录当前批次处理阶段和逐件结果。
type BatchProgress func(stage string, reviews []MaterialReview, total int) error

type reviewedDocument struct {
	doc    Document
	checks []Result
}

type summaryFile struct {
	Name     string       `json:"fileName"`
	Category string       `json:"category"`
	Checks   []aiItem     `json:"checks"`
	Anchors  []aiCitation `json:"anchors,omitempty"`
}

type reviewRequestGuardFailure struct{ error }

// Unwrap 用途 保留调用前检查的原始错误。
// 参数 无。
// 返回值 材料、规则版本或租约检查错误。
func (e reviewRequestGuardFailure) Unwrap() error { return e.error }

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
	batch := BatchResult{Coverage: &Coverage{Status: "complete"}}
	if len(docs) == 0 {
		batch.Coverage.Add(Document{}, "材料", "没有可核验的材料")
		return batch, ErrNoEvidence
	}
	if progress == nil {
		progress = func(string, []MaterialReview, int) error { return nil }
	}
	var batchKey string
	var docKeys []string
	stage := ReviewingMaterials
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
		if hit && cached.Coverage != nil && len(cached.Materials) == len(docs) && reusableChecks(cached.Checks) {
			return cached, progress(ReviewingMaterials, cached.Materials, len(docs))
		}
		ctx = withReviewRequestGuard(ctx, func(requestCtx context.Context) error {
			if err := store.BeforeRequest(requestCtx); err != nil {
				return reviewRequestGuardFailure{err}
			}
			if err := progress(stage, batch.Materials, len(docs)); err != nil {
				return reviewRequestGuardFailure{err}
			}
			return nil
		})
	}
	reviewed, reviewErr := d.reviewDocuments(ctx, docs, unit, progress, &batch, store, docKeys)
	if reviewErr != nil {
		for _, doc := range docs[len(batch.Materials):] {
			batch.Coverage.Add(doc, "", "材料尚未送审")
		}
		if len(reviewed) < 2 || reviewInterrupted(reviewErr) {
			return retainPartialBatch(batch, reviewed, unit, reviewErr), reviewErr
		}
	}
	stage = SummarizingReview
	if err := progress(stage, batch.Materials, len(docs)); err != nil {
		return retainPartialBatch(batch, reviewed, unit, err), err
	}
	if store != nil {
		if err := store.BeforeRequest(ctx); err != nil {
			return retainPartialBatch(batch, reviewed, unit, err), err
		}
	}
	var err error
	batch.Checks, err = d.summarizeReviewBatch(ctx, reviewed, unit, store, batchKey)
	if err != nil {
		return retainPartialBatch(batch, reviewed, unit, err), err
	}
	if reviewErr != nil {
		return batch, reviewErr
	}
	if store != nil && reusableBatch(batch, reviewed) {
		err = store.Save(ctx, batchKey, batch)
	}
	return batch, err
}

// reviewInterrupted 用途 区分可继续汇总的材料错误和必须停止请求的任务中断。
// 参数 err 为材料审核的错误。
// 返回值 上下文、租约或存储失效时为真。
func reviewInterrupted(err error) bool {
	var guard reviewRequestGuardFailure
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.As(err, &guard)
}

// retainPartialBatch 用途 在无法继续汇总时保留此前核验结果及未完成范围。
// 参数 batch、reviewed、unit、err 为当前批次、已审材料、名录和中断原因。
// 返回值 带缺口和可用结论的批次。
func retainPartialBatch(batch BatchResult, reviewed []reviewedDocument, unit Unit, err error) BatchResult {
	batch.Coverage.Add(Document{}, "跨材料比对", "未完成所有跨材料核验")
	if len(batch.Checks) == 0 && len(reviewed) != 0 {
		checks := summarizeVerifiedFilesLocally(reviewed, unit, time.Now())
		if errors.Is(err, context.DeadlineExceeded) {
			batch.Checks = checks
		} else {
			batch.PartialChecks = checks
		}
	}
	return batch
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
// 参数 ctx、docs、unit、progress、batch 为审核上下文、原件、名录、进度回调与含行业类别的批次记录，
// store、keys 为可选复用存储及按原件排列的指纹。
// 返回值 可用于终审的已核验材料结果，或不可完整汇总的原因。
func (d *DeepSeek) reviewDocuments(ctx context.Context, docs []Document, unit Unit,
	progress BatchProgress, batch *BatchResult, store ReviewCheckpoints, keys []string,
) ([]reviewedDocument, error) {
	if err := progress(ReviewingMaterials, nil, len(docs)); err != nil {
		return nil, err
	}
	reviewed := make([]reviewedDocument, 0, len(docs))
	industries := make(map[string]struct{})
	var reviewErr error
	for index, doc := range docs {
		if err := ctx.Err(); err != nil {
			return reviewed, err
		}
		var key string
		if store != nil {
			key = keys[index]
		}
		checks, foundIndustries, err, checkpointErr := d.reviewMaterial(ctx, doc, unit, batch.Coverage, store, key)
		for _, industry := range foundIndustries {
			industries[industry] = struct{}{}
		}
		if len(checks) != 0 {
			reviewed = append(reviewed, reviewedDocument{doc, checks})
		}
		if checkpointErr != nil {
			return reviewed, reviewRequestGuardFailure{checkpointErr}
		}
		batch.Materials = append(batch.Materials, materialOutcome(doc, checks, err))
		if err := progress(ReviewingMaterials, batch.Materials, len(docs)); err != nil {
			return reviewed, reviewRequestGuardFailure{err}
		}
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return reviewed, err
			}
			if reviewErr == nil || !errors.Is(err, ErrNoEvidence) {
				reviewErr = err
			}
		}
	}
	if len(industries) == 1 {
		for industry := range industries {
			batch.IndustryType = industry
		}
	}
	return reviewed, reviewErr
}

// reviewWithCheckpoint 用途 在调用模型前检查单件是否已有可复用的原文结论。
// 参数 ctx、sources、kind、truncated、block、unit 为审核输入，store、key 为检查点存储及指纹。
// 返回值 逐项结论与核对的行业、模型错误及独立的存储错误。
func (d *DeepSeek) reviewWithCheckpoint(ctx context.Context, sources []preparedSource, kind string, truncated bool,
	block reviewBlock, unit Unit,
	store ReviewCheckpoints, key string,
) (BatchResult, error, error) {
	if store != nil {
		cached, hit, err := store.Load(ctx, key)
		if err != nil {
			return BatchResult{}, nil, err
		}
		if hit && reusableChecks(cached.Checks) {
			return cached, nil, nil
		}
		if err := store.BeforeRequest(ctx); err != nil {
			return BatchResult{}, nil, err
		}
	}
	review, err := d.reviewDocument(ctx, sources, kind, truncated, block, unit)
	var guardFailure reviewRequestGuardFailure
	if errors.As(err, &guardFailure) {
		return review, nil, guardFailure.error
	}
	if err == nil && store != nil && reusableChecks(review.Checks) {
		return review, nil, store.Save(ctx, key, review)
	}
	return review, err, nil
}

// reviewDocument 用途 按原件类别使用一份原件的有界摘录及已启用的图像审核。
// 参数 ctx、sources、kind、truncated、block、unit 为上下文、证据、材料类别、范围标记、位置及名录。
// 返回值 本次文档范围的 11 项核验结果与可选行业，或模型错误。
func (d *DeepSeek) reviewDocument(ctx context.Context, sources []preparedSource, kind string, truncated bool,
	block reviewBlock, unit Unit,
) (BatchResult, error) {
	if len(sources) == 0 {
		return BatchResult{}, ErrNoEvidence
	}
	input, err := d.requestBody(sources, unit, kind, truncated, block)
	if err != nil {
		return BatchResult{}, err
	}
	raw, err := d.completeReview(withUsageStage(ctx, ReviewingMaterials), input)
	if err != nil {
		return BatchResult{}, err
	}
	return validateAIResponse(raw, sources)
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
	return d.summarizeReviewBatch(ctx, files, unit, nil, "")
}

// finishSummary 用途 保留逐件发现并核对双方最终等级。
// 参数 results 为汇总结果，files 为参与核验的原件与单件发现。
// 返回值 无。
func finishSummary(results []Result, files []reviewedDocument) {
	preserveDocumentIssues(results, files)
	for i := range results {
		if results[i].RuleID == "protection_level" {
			closeStructuredLevelComparison(&results[i], files)
			addReportedLevelAgreement(&results[i], files)
			break
		}
	}
}

// summarizeVerifiedFilesLocally 用途 合并本地逐项核对和已核验的单件发现，供终审超限回退使用。
// 参数 files 为已审原件及发现，unit 为备案单位，asOf 为本轮核查日期。
// 返回值 原格式 11 项结果，保留本地和单件优先级较高的状态与有效出处。
func summarizeVerifiedFilesLocally(files []reviewedDocument, unit Unit, asOf time.Time) []Result {
	docs := make([]Document, 0, len(files))
	for _, file := range files {
		docs = append(docs, file.doc)
	}
	results := EvaluateForReview(docs, unit, asOf.In(time.FixedZone("UTC+8", 8*60*60)))
	findings := make([]Result, len(results))
	for i, local := range results {
		findings[i] = Result{RuleID: local.RuleID, Status: "pass"}
	}
	preserveDocumentIssues(findings, files)
	return MergeChecks(results, findings)
}

// locallyComparableProtectionLevel 用途 确保回退仅比较已排除对象冲突的原件实填值。
// 参数 docs 为本批已读取原件。
// 返回值 保护等级的本地结论，无法建立可比分组时交人工复核。
func locallyComparableProtectionLevel(docs []Document) Result {
	check := Result{RuleID: "protection_level", Status: "manual",
		Message: "请按同一定级对象核对各份材料的实填等级。"}
	var comparableDocs []Document
	for _, doc := range docs {
		if doc.Kind != form && doc.Kind != report && doc.Kind != expert {
			continue
		}
		for _, prior := range comparableDocs {
			if prior.Kind == doc.Kind || !compatibleReportedLevelObjects(prior, doc) {
				return check
			}
		}
		clean := doc
		clean.Lines = actualReportedLines(doc.Lines)
		comparableDocs = append(comparableDocs, clean)
	}
	var verdict evaluation
	evaluateLevels(&verdict, auditInput{entries: collect(comparableDocs)})
	check.Evidence = verdict.Evidence
	if len(verdict.Failed) != 0 {
		check.Status, check.Message = "fail", strings.Join(append(verdict.Failed, verdict.Manual...), "；")+"。"
	} else if len(verdict.Manual) != 0 {
		check.Message = strings.Join(verdict.Manual, "；") + "。"
	} else {
		check.Status, check.Message = "pass", "已核对规则所需字段，未发现不一致。"
	}
	return check
}

// summarySources 为本批次的已核验出处重新编号，不传递单件会话历史或原图。
// 参数 files 为本次逐件审核的可信结果。
// 返回值 终审用的单件结论和批次内可引用的出处。
func summarySources(files []reviewedDocument) ([]summaryFile, []preparedSource) {
	var reports []summaryFile
	table := summaryCitationTable{index: make(map[summaryCitationKey]string)}
	for _, file := range files {
		report := summaryFile{Name: maskPersonalData(file.doc.FileName), Category: file.doc.Kind}
		for _, check := range file.checks {
			item := aiItem{RuleID: check.RuleID, Status: check.Status, Message: check.Message,
				Evidence: table.citations(file.doc, check.Evidence, check.locators)}
			for _, finding := range check.findings {
				refs := distinctFindingEvidence(finding.Evidence, finding.Locators)
				item.Findings = append(item.Findings, aiFinding{Kind: finding.Kind, Field: finding.Field,
					Code: finding.Code, Place: finding.Place, Text: finding.Text,
					Evidence: table.citations(file.doc, refs, finding.Locators)})
			}
			report.Checks = append(report.Checks, item)
		}
		reports = append(reports, report)
	}
	for i, file := range files {
		reports[i].Anchors = table.citations(file.doc, crossMaterialAnchors(file.doc), nil)
	}
	return reports, table.sources
}

// crossMaterialAnchors 用途 为汇总核验补入单件模型可能漏引的真实关键字段。
// 参数 doc 为本次实际处理的原件。
// 返回值 每个关键字段按原件顺序选取的有限证据。
func crossMaterialAnchors(doc Document) []Evidence {
	switch doc.Kind {
	case form, report, expert:
	default:
		return nil
	}
	contacts := responsibilityContactEvidence(doc)
	if doc.Kind != form {
		doc.Lines = actualReportedLines(doc.Lines)
	}
	fields := collect([]Document{doc})[doc.Kind]
	var refs []Evidence
	keys := []string{"object", "system", "unit", "credit", "district", "classification_date",
		"commission_date", "level", "business_level", "system_level"}
	if doc.Kind == form {
		keys = append(keys, "district_code", "relation", "form_filled_date", "cloud", "bigdata")
	}
	for _, key := range keys {
		_, sources := valuesFor(fields[key], comparable)
		for _, source := range sources[:min(len(sources), 2)] {
			source.Quote = maskPersonalData(source.Quote)
			refs = append(refs, source)
		}
	}
	audiences := serviceAudienceEvidence(doc)
	refs = append(refs, audiences[:min(len(audiences), 2)]...)
	refs = append(refs, certificateImageEvidence(doc, "")...)
	return append(refs, contacts[:min(len(contacts), 2)]...)
}

type summaryCitationKey struct {
	ref     Evidence
	locator bool
}

type summaryCitationTable struct {
	index   map[summaryCitationKey]string
	sources []preparedSource
}

// citations 用途 对保留的出处重新编号，并且单独标记仅用于人工定位的出处。
// 参数 doc 为单件归属，refs 为应传给汇总的引文，locators 为其中的定位出处。
// 返回值 汇总模型可以使用的引用列表。
func (table *summaryCitationTable) citations(doc Document, refs, locators []Evidence) []aiCitation {
	var citations []aiCitation
	for _, ref := range refs {
		key := summaryCitationKey{ref: ref, locator: slices.Contains(locators, ref)}
		id, ok := table.index[key]
		if !ok {
			entry := aiSource(len(table.sources)+1, doc, ref.Location)
			entry.Prompt.Image, entry.Prompt.Locator = ref.Kind == "image", key.locator
			if !entry.Prompt.Image {
				entry.Prompt.Text = ref.Quote
			}
			if technology, ok := strings.CutPrefix(ref.Kind, certificateImageKind); ok {
				entry.Prompt.CertificateTechnology = technology
				entry.CertificateSlot = certificateSlotLocation(doc, ref.Location, technology)
			} else if entry.Prompt.Image {
				for _, picture := range doc.Images {
					if picture.Location == ref.Location && picture.CertificateTechnology != "" {
						entry.Prompt.CertificateTechnology = picture.CertificateTechnology
						break
					}
				}
			}
			if doc.Kind == report || doc.Kind == form {
				entry.OriginalText = doc.Lines
			}
			entry.Ref = ref
			table.sources = append(table.sources, entry)
			id = entry.Prompt.ID
			table.index[key] = id
		}
		citations = append(citations, aiCitation{SourceID: id})
	}
	return citations
}

// preserveDocumentIssues 用途 保留报告专项发现及其他原件需要人工复核的具体事项。
// 参数 results 和 files 分别为终审核验结果和本次真实的单件检查。
// 返回值 无。
func preserveDocumentIssues(results []Result, files []reviewedDocument) {
	for idx := range results {
		result := &results[idx]
		if !mergeStructuredReportResults(result, files) {
			preserveReportFindings(result, files)
		}
		preserveNonReportFindings(result, files)
		result.Message = strings.ReplaceAll(result.Message, newUnresolvedPrefix, reportUnresolvedPrefix)
	}
}
