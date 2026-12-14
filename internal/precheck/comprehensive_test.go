package precheck

import (
	"context"
	"encoding/json"
	"testing"

	"grade-business/internal/filingaudit"
)

// TestSeparateReviewerConsent 用途 验证领取预审任务时文本许可与整图许可相互隔离。
// 参数 t 为独立 PostgreSQL 的测试上下文。
// 返回值 无，任一授权标记不符时报错。
func TestSeparateReviewerConsent(t *testing.T) {
	pool := isolatedPool(t)
	s := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	for _, tc := range []struct {
		id, actor string
		images    bool
	}{
		{"00000000-0000-4000-8000-0000000000d1", "", false},
		{"00000000-0000-4000-8000-0000000000d2", "actor", false},
		{"00000000-0000-4000-8000-0000000000d3", "actor", true},
	} {
		ctx := t.Context()
		if tc.images {
			ctx = filingaudit.WithTargetImageAuthorization(ctx)
		}
		if _, err := s.startWithAuthorization(ctx, tc.id, false, tc.actor); err != nil {
			t.Fatal(err)
		}
		job, err := s.claimFiling(ctx, tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if job.run.authorized != (tc.actor != "") || job.run.targetImages != tc.images {
			t.Fatalf("授权不符 %s text=%v images=%v", tc.id, job.run.authorized, job.run.targetImages)
		}
	}
}

// TestEmbeddedLocalReviewScope 用途 未授权模型时仍提供可追溯的本地全面审核范围。
// 参数 t 为合成文档的测试上下文。
// 返回值 无，缺失范围或将未执行的模型检查标记为通过时失败。
func TestEmbeddedLocalReviewScope(t *testing.T) {
	s := New(nil, func(context.Context, string) (Snapshot, error) { return Snapshot{Revision: 1}, nil },
		func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
			return []filingaudit.Document{
				{AttachmentID: "form", FileName: "备案表.docx", Kind: "filing_form", Lines: []filingaudit.Line{{Location: "第 1 段", Text: "表二 定级对象情况"}}},
				{AttachmentID: "report", FileName: "定级报告.docx", Kind: "classification_report", Lines: []filingaudit.Line{{Location: "第 1 段", Text: "一、定级对象描述"}}},
			}, filingaudit.Unit{}, nil
		})
	result, err := s.checkContents(t.Context(), "fixture", 1, nil, nil, func(string, []filingaudit.MaterialReview, int) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(result.coverage)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Comprehensive struct {
			Status         string
			SecondaryCalls int
			Limitations    []string
		}
	}
	if err := json.Unmarshal(encoded, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Comprehensive.Status != "partial" || saved.Comprehensive.SecondaryCalls != 0 || len(saved.Comprehensive.Limitations) == 0 {
		t.Fatalf("本地复核范围不完整 %+v，执行异常 %s", saved, result.failure)
	}
}

// TestPartialComprehensiveRecommendation 用途 验证基础覆盖完整也必须披露跨章复核遗漏。
// 参数 t 为测试上下文。
// 返回值 无。
func TestPartialComprehensiveRecommendation(t *testing.T) {
	coverage := &filingaudit.Coverage{Status: "complete", Comprehensive: &filingaudit.ComprehensiveReview{Status: "partial", Limitations: []string{"未执行跨章复核"}}}
	coverage.Conclusions = []filingaudit.AuditConclusion{{ID: "comprehensive:123", Title: "业务等级", Conclusion: "pending", RuleIDs: []string{"protection_level"}, Reason: "双边表述不一致", Sources: []string{"comprehensive"}}}
	rec := recommendReview(Job{Status: "succeeded", Coverage: coverage})
	if !rec.Incomplete || rec.PendingIssueCount != 1 || rec.Action != "manual_review" {
		t.Fatalf("missing review: %+v", rec)
	}
}
