package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

const summaryInputLimit = 240 << 10

// ErrSummaryGrouped 表示单次终审超限，各组均已完成，跨组使用本地核对。
var ErrSummaryGrouped = errors.New("AI 已完成分组汇总，跨组使用本地规则核对")

type summaryInput struct {
	payload []byte
	sources []preparedSource
	files   []reviewedDocument
}

// buildSummaryInput 用途 组装本阶段允许发送的逐件结论及其引用。
// 参数 files 为待比对材料，unit 为备案单位。
// 返回值 终审输入及序列化错误。
func buildSummaryInput(files []reviewedDocument, unit Unit) (summaryInput, error) {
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
	return summaryInput{payload, sources, files}, err
}

// summarizeReviewBatch 用途 优先在一轮终审比对全部原件，超限时先压缩再分组续审。
// 参数 ctx、files、unit 为任务、已核验的单件和单位，store、batchKey 用于阶段续跑。
// 返回值 最终 11 项、分组降级说明或不可继续的错误。
func (d *DeepSeek) summarizeReviewBatch(ctx context.Context, files []reviewedDocument, unit Unit,
	store ReviewCheckpoints, batchKey string,
) ([]Result, error) {
	input, err := buildSummaryInput(files, unit)
	if err != nil {
		return nil, err
	}
	if len(input.payload) <= summaryInputLimit {
		return d.completeSummary(ctx, input, files)
	}
	compact := compactSummaryFiles(files)
	input, err = buildSummaryInput(compact, unit)
	if err != nil {
		return nil, err
	}
	if len(input.payload) <= summaryInputLimit {
		return d.completeSummary(ctx, input, files)
	}
	groups, err := partitionSummaryInputs(compact, unit)
	if err != nil {
		return summarizeVerifiedFilesLocally(files, unit, time.Now()), err
	}
	return d.summarizeGroups(ctx, groups, files, unit, store, batchKey)
}

// compactSummaryFiles 用途 省略发送给模型的逐条详文，仍以每份材料的已核验摘要和引文进行比对。
// 参数 files 为保留在本地的原始单件发现。
// 返回值 仅供模型输入的有界副本，原始单件及完整事项用于最终合并。
func compactSummaryFiles(files []reviewedDocument) []reviewedDocument {
	compact := slices.Clone(files)
	for i := range compact {
		compact[i].checks = slices.Clone(compact[i].checks)
		for j := range compact[i].checks {
			compact[i].checks[j].findings = nil
		}
	}
	return compact
}

// partitionSummaryInputs 用途 将压缩后仍超限的材料划为可在单次请求完成的稳定分组。
// 参数 files 为本次材料摘要，unit 为关联单位。
// 返回值 各组的独立请求，单件不可发送或序列化失败时返回错误。
func partitionSummaryInputs(files []reviewedDocument, unit Unit) ([]summaryInput, error) {
	input, err := buildSummaryInput(files, unit)
	if err != nil {
		return nil, err
	}
	if len(input.payload) <= summaryInputLimit {
		return []summaryInput{input}, nil
	}
	if len(files) < 2 {
		return nil, ErrSummaryInputTooLarge
	}
	middle := len(files) / 2
	first, err := partitionSummaryInputs(files[:middle], unit)
	if err != nil {
		return nil, err
	}
	last, err := partitionSummaryInputs(files[middle:], unit)
	return append(first, last...), err
}

// completeSummary 用途 完成单次终审并通过原始逐件发现校正输出。
// 参数 ctx、input 为请求上下文和有界输入，files 为本组原件及完整发现。
// 返回值 已核验的 11 项或模型调用错误。
func (d *DeepSeek) completeSummary(ctx context.Context, input summaryInput, files []reviewedDocument) ([]Result, error) {
	request, err := json.Marshal(completionInput{d.config.Model, d.config.ReasoningEffort, d.config.MaxTokens,
		[]aiMessage{{"system", auditSystemPrompt + summaryReviewPrompt + structuredReviewPrompt}, {"user", string(input.payload)}},
		map[string]string{"type": "json_object"}})
	if err != nil {
		return nil, err
	}
	raw, err := d.completeReview(withUsageStage(ctx, SummarizingReview), request)
	if err != nil {
		return nil, err
	}
	review, err := validateAIResponse(raw, input.sources)
	results := review.Checks
	if err == nil && len(files) != 0 {
		finishSummary(results, files)
	}
	return results, err
}

// summarizeGroups 用途 顺序完成所有有界组，超时后通过检查点恢复已完成分组。
// 参数 ctx、groups、files、unit 为任务、分组、原件及名录，store、batchKey 绑定本次批次。
// 返回值 保留原始发现及已审分组的 11 项结果和终审状态。
func (d *DeepSeek) summarizeGroups(ctx context.Context, groups []summaryInput, files []reviewedDocument,
	unit Unit, store ReviewCheckpoints, batchKey string,
) ([]Result, error) {
	combined := summarizeVerifiedFilesLocally(files, unit, time.Now())
	for index, group := range groups {
		checks, err := d.summarizeGroup(ctx, group, store, batchKey, index)
		if err != nil {
			return combined, err
		}
		for i, check := range checks {
			mergeGroupCheck(&combined[i], check)
		}
	}
	return combined, ErrSummaryGrouped
}

// summarizeGroup 用途 验证、保存或复用一个明确分组的终审检查点。
// 参数 ctx 为任务，input 为当前摘要，store、batchKey、index 为检查点及分组位置。
// 返回值 当前分组的 11 项或中断错误。
func (d *DeepSeek) summarizeGroup(ctx context.Context, input summaryInput, store ReviewCheckpoints,
	batchKey string, index int,
) ([]Result, error) {
	if store == nil {
		return d.completeSummary(ctx, input, input.files)
	}
	key, err := fingerprint("summary-group", batchKey, index, input.payload)
	if err != nil {
		return nil, err
	}
	cached, hit, err := store.Load(ctx, key)
	if err != nil {
		return nil, err
	}
	if hit && reusableChecks(cached.Checks) {
		return cached.Checks, nil
	}
	if guard, _ := ctx.Value(reviewRequestGuardKey{}).(func(context.Context) error); guard != nil {
		if err := guard(ctx); err != nil {
			return nil, err
		}
	}
	checks, err := d.completeSummary(ctx, input, input.files)
	if err == nil && reusableChecks(checks) {
		err = store.Save(ctx, key, BatchResult{Checks: checks})
	}
	return checks, err
}

// mergeGroupCheck 用途 并入一组真实核验的缺陷和待核事项，保留跨组本地结果。
// 参数 combined 为全批本地及逐件核对，check 为当前分组的模型结论。
// 返回值 无。组内通过不会覆盖全批待核或失败。
func mergeGroupCheck(combined *Result, check Result) {
	if check.Status != "fail" && check.Status != "manual" {
		return
	}
	combined.findings = mergeReviewFindings(combined.findings, check.findings)
	combined.locators = distinctFindingEvidence(combined.locators, check.locators)
	combined.Evidence = mergeFindingEvidence(combined.Evidence, check.Evidence)
	combined.Message = mergeFindingMessages(append(strings.Split(combined.Message, "\n"),
		strings.Split(check.Message, "\n")...), nil)
	if check.Status == "fail" || combined.Status != "fail" {
		combined.Status = check.Status
	}
}
