package filingaudit

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"
)

// relationQuoteFailure 仅在当前轮次保留可补审的引文问题，不把模型原话写入检查点。
type relationQuoteFailure struct {
	pair   reviewRelation
	reason string
}

// restoreQuotes 用途 在角色校验和同窗证据复用前，把可唯一定位的引文还原为实际原句。
// 参数 rows 为当前窗口回执，原位更新引文，来源编号始终不变。
// 返回值 仅含已知来源中内容不符或位置不唯一的分项原因，其他错误交给原有验收流程。
func (w relationWindow) restoreQuotes(rows []relationReceipt) map[string]string {
	sources := make(map[string]relationSource, len(w.Sources))
	for _, src := range w.Sources {
		sources[src.SourceID] = src
	}
	failures := make(map[string]string)
	for i := range rows {
		r := &rows[i]
		if !validRelationResult(r.Result) {
			continue
		}
		for j, quote := range []*aiCitation{&r.Left, &r.Right, &r.Scope, &r.Effect} {
			if j >= 2 && r.Key != "business_interest" && r.Key != "service_interest" {
				break
			}
			src, ok := sources[quote.SourceID]
			text := strings.TrimSpace(quote.Quote)
			if !ok || utf8.RuneCountInString(text) < 4 || qualityPrivacyPlaceholder.MatchString(text) {
				continue
			}
			span, reason := locateCitationSpan(src.Text, text)
			// 失败引文不能被同窗其他关系借作已验收原文。
			quote.Quote = span
			if reason != "" && failures[r.Key] == "" {
				side := []string{"左侧", "右侧", "业务或服务范围", "具体后果"}[j]
				failures[r.Key] = side + src.Section + " " + reason
			}
		}
	}
	return failures
}

// retryCitations 用途 首轮各窗均获调度后，仅向同一窗口补取一次未定位的引文。
// 参数 ctx 为共享的本轮时限及调用预算，plan 为带首轮结果和引文失败项的计划。
// 返回值 无，替换本次已处理的引文限制，保留其他失败和已核结果。
func (d *ModelClient) retryCitations(ctx context.Context, plan *relationWindowPlan) {
	window := plan.window
	window.Pairs = make([]reviewRelation, 0, len(plan.failures))
	for _, failure := range plan.failures {
		window.Pairs = append(window.Pairs, failure.pair)
	}
	var retry ComprehensiveReview
	plan.rounds++
	unresolved := d.requestRelationWindow(ctx, plan.owner, window, &retry, true)
	plan.current.Items = append(plan.current.Items, retry.Items...)
	for _, failure := range plan.failures {
		// 模型调用受阻时保留首轮引文位置，避免只剩笼统的调用错误。
		received := slices.ContainsFunc(retry.Items, func(item ComprehensiveItem) bool { return item.Key == failure.pair.Key })
		if received || slices.ContainsFunc(unresolved, func(issue relationQuoteFailure) bool { return issue.pair == failure.pair }) {
			plan.current.Limitations = slices.DeleteFunc(plan.current.Limitations, func(reason string) bool {
				return reason == failure.reason
			})
		}
	}
	for _, reason := range retry.Limitations {
		plan.current.limit("补审后" + reason)
	}
}
