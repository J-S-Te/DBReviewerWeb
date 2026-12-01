package precheck

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"grade-business/internal/filingaudit"
)

// TestContentProcessingRecoversPerJob 验证材料读取异常后仍可处理下一项预审。
// 参数 t 为合成材料读取流程的测试上下文。
// 返回值 无。
func TestContentProcessingRecoversPerJob(t *testing.T) {
	calls := 0
	service := New(nil, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		calls++
		if calls == 1 {
			panic("测试读取器发生内部异常")
		}
		return nil, filingaudit.Unit{}, nil
	})
	progress := func(string, []filingaudit.MaterialReview, int) error { return nil }
	failed, err := service.checkContents(t.Context(), "fixture", 1, nil, nil, progress)
	if err != nil || failed.failure == "" || failed.checks == nil {
		t.Fatalf("异常任务没有返回可保存的失败状态：%+v, %v", failed, err)
	}
	next, err := service.checkContents(t.Context(), "next-fixture", 1, nil, nil, progress)
	if err != nil || next.failure != "" || next.source != "local_rules" {
		t.Fatalf("下一项任务未正常完成：%+v, %v", next, err)
	}
}

type oversizedAssessment struct{ assessmentStub }

// AssessBatch 用途 模拟已保留逐份证据的终审超限回退。
// 参数 ctx、docs、unit、progress 为测试任务和进度回调。
// 返回值 混合检查项及明确的终审超限错误。
func (model oversizedAssessment) AssessBatch(ctx context.Context, docs []filingaudit.Document,
	unit filingaudit.Unit, progress filingaudit.BatchProgress,
) (filingaudit.BatchResult, error) {
	checks := filingaudit.Evaluate(docs, unit, time.Now())
	checks[5].Status, checks[5].Message = "fail", "R09 已核验的单件缺陷。"
	checks[5].Evidence = []filingaudit.Evidence{{AttachmentID: "report", Quote: "含重要数据"}}
	if err := progress(filingaudit.SummarizingReview, []filingaudit.MaterialReview{{AttachmentID: "report", Status: "reviewed"}}, 1); err != nil {
		return filingaudit.BatchResult{}, err
	}
	return filingaudit.BatchResult{Checks: checks}, filingaudit.ErrSummaryInputTooLarge
}

// TestOversizedSummaryFallbackKeepsChecks 用途 验证终审超限的检查项和明确原因能进入预审结果。
// 参数 t 为隔离的进度、检查项和错误回退上下文。
// 返回值 无。
func TestOversizedSummaryFallbackKeepsChecks(t *testing.T) {
	service := New(nil, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{{AttachmentID: "report"}}, filingaudit.Unit{}, nil
	})
	service.WithAssessor(&oversizedAssessment{})
	var stages []string
	result, err := service.checkContents(t.Context(), "fixture", 1, nil, nil,
		func(stage string, _ []filingaudit.MaterialReview, _ int) error {
			stages = append(stages, stage)
			return nil
		})
	if err != nil || result.source != "local_rules" || !strings.Contains(result.fallback, "超出") ||
		!slices.Equal(stages, []string{filingaudit.SummarizingReview, "fallback"}) ||
		len(result.checks) != 11 || result.checks[5].Status != "fail" ||
		!strings.Contains(result.checks[5].Message, "R09") || len(result.checks[5].Evidence) != 1 {
		t.Fatalf("回退应保留逐份证据并说明超限原因：%+v，%v，%v", result, stages, err)
	}
}
