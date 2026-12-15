package precheck

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"grade-business/internal/filingaudit"
)

type varyingSnapshotModel struct {
	checkpointAssessorProbe
	qualityCalls, relationCalls int
	partial, resumed            bool
}

// ReviewQuality 用途 模拟每次耗费一次调用的质量审核。
// 参数 ctx、docs 为任务上下文和合成原件。
// 返回值 质量回执及模拟的窗口超时错误。
func (m *varyingSnapshotModel) ReviewQuality(_ context.Context, _ []filingaudit.Document) (filingaudit.QualityReview, error) {
	m.qualityCalls++
	if m.partial {
		return filingaudit.QualityReview{Status: "partial", CompletedWindows: map[string]filingaudit.QualityWindowReceipt{"successful": {}}}, context.DeadlineExceeded
	}
	return filingaudit.QualityReview{Status: "complete"}, nil
}

// ReviewQualityResuming 用途 验证由数据库恢复的成功窗口可进入增量质量复核。
// 参数 ctx、docs、prior 为运行上下文、原件和上轮质量回执。
// 返回值 补审完成的质量回执及空错误。
func (m *varyingSnapshotModel) ReviewQualityResuming(_ context.Context, _ []filingaudit.Document, prior *filingaudit.QualityReview) (filingaudit.QualityReview, error) {
	m.qualityCalls++
	_, m.resumed = prior.CompletedWindows["successful"]
	return filingaudit.QualityReview{Status: "complete"}, nil
}

// AssessWithCheckpoints 用途 模拟独立模型每次调用产生不同措辞且不保存单包缓存。
// 参数 ctx、docs、unit、progress、store 为本轮审核和已有检查点接口。
// 返回值 双文件可比较的结构化回执或进度错误。
func (m *varyingSnapshotModel) AssessWithCheckpoints(_ context.Context, docs []filingaudit.Document,
	_ filingaudit.Unit, progress filingaudit.BatchProgress, _ filingaudit.ReviewCheckpoints,
) (filingaudit.BatchResult, error) {
	m.calls++
	batch := filingaudit.BatchResult{Checks: []filingaudit.Result{{RuleID: "protection_level", Status: "pass",
		Message:  fmt.Sprintf("定级矩阵已核对（回执 %d）", m.calls),
		Evidence: []filingaudit.Evidence{{AttachmentID: "report", FileName: "报告.docx", Location: "第 2 段", Quote: "第二级"}},
	}}}
	for _, doc := range docs {
		batch.Materials = append(batch.Materials, filingaudit.MaterialReview{AttachmentID: doc.AttachmentID,
			FileName: doc.FileName, Status: "reviewed"})
	}
	return batch, progress(filingaudit.ReviewingMaterials, batch.Materials, len(docs))
}

// ReviewRelations 用途 模拟带有稳定引用的跨章回执，核验快照恢复不再请求。
// 参数 ctx 为任务上下文，docs 为合成材料，first 为首轮审核记录。
// 返回值 带可定位事实的测试回执。
func (m *varyingSnapshotModel) ReviewRelations(_ context.Context, _ []filingaudit.Document, _ *filingaudit.Coverage) *filingaudit.ComprehensiveReview {
	m.relationCalls++
	return &filingaudit.ComprehensiveReview{Status: "complete", Items: []filingaudit.ComprehensiveItem{{
		Domain: "relation", Key: "business_grade", Subject: "业务等级与最终结论", Status: "checked",
		Evidence: []filingaudit.Evidence{{AttachmentID: "report", FileName: "报告.docx", Location: "第 2 段", Quote: "第二级"}},
	}, {
		Domain: "reasoning", Key: "business_grade", Subject: "业务等级与最终结论", Status: "pending", Message: "两处级别需核对。",
		Evidence: []filingaudit.Evidence{
			{AttachmentID: "report", FileName: "报告.docx", Location: "第 2 段", Quote: "第二级"},
			{AttachmentID: "report", FileName: "报告.docx", Location: "第 3 段", Quote: "第三级"},
		},
	}}}
}

// TestIdenticalAuditSnapshotsReplay 用途 用真实存储和完整后台链路验证同案同材料复跑的发布字节。
// 参数 t 为隔离 PostgreSQL、合成备案表和报告的测试上下文。
// 返回值 无，重复请求未命中、更新后命中旧值或显式刷新未生效时失败。
func TestIdenticalAuditSnapshotsReplay(t *testing.T) {
	pool := isolatedPool(t)
	ctx := t.Context()
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level)
		VALUES('filing','AUDIT-SNAPSHOT','样例系统','样例单位','评测单位','2') RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	model := &varyingSnapshotModel{}
	unit := filingaudit.Unit{Name: "样例单位"}
	materials := []Material{
		{ID: "form", Kind: "filing_form", FileName: "备案表.docx", Digest: strings.Repeat("a", 64)},
		{ID: "report", Kind: "classification_report", FileName: "报告.docx", Digest: strings.Repeat("b", 64)},
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1, Materials: materials}, nil
	}, func(context.Context, string, []Material) ([]filingaudit.Document, filingaudit.Unit, error) {
		return []filingaudit.Document{
			{AttachmentID: "form", FileName: "备案表.docx", Kind: "filing_form", Lines: []filingaudit.Line{{Location: "第 2 段", Text: "备案表 第二级"}}},
			{AttachmentID: "report", FileName: "报告.docx", Kind: "classification_report", Lines: []filingaudit.Line{{Location: "第 2 段", Text: "第二级"}, {Location: "第 3 段", Text: "第三级"}}},
		}, unit, nil
	})
	service.WithAssessor(model)
	var saved [][]filingaudit.AuditConclusion
	run := func(force bool) []byte {
		t.Helper()
		job, err := service.startWithAuthorization(ctx, filing, force, "test-actor")
		if err != nil {
			t.Fatal(err)
		}
		if err := service.runOne(ctx, filing); err != nil {
			t.Fatal(err)
		}
		job, err = service.Get(ctx, filing, job.ID)
		if err != nil || job.Status != "succeeded" || job.Source != "deepseek" {
			t.Fatalf("复跑未完成：status=%s source=%s err=%v", job.Status, job.Source, err)
		}
		if job.Coverage == nil || job.Coverage.Comprehensive == nil {
			t.Fatal("未发布跨章审核结果")
		}
		found := false
		for _, item := range job.Coverage.Comprehensive.Items {
			if item.Domain == "relation" && item.Key == "business_grade" && len(item.Evidence) == 1 {
				found = true
			}
		}
		if !found {
			t.Fatal("跨章证据未随快照保留")
		}
		published := 0
		for _, card := range job.Coverage.Conclusions {
			if card.CheckKey == "business_grade" && card.Conclusion == "pending" && len(card.Evidence) == 2 && card.ID != "" {
				published++
			}
		}
		if published != 1 {
			t.Fatalf("跨章疑点应在落库并回读后保留一张双边卡，实际 %d", published)
		}
		saved = append(saved, job.Coverage.Conclusions)
		payload, err := json.Marshal(job.Checks)
		if err != nil {
			t.Fatal(err)
		}
		return payload
	}
	first := run(false)
	materials[0], materials[1] = materials[1], materials[0]
	if second := run(false); model.calls != 1 || !bytes.Equal(first, second) {
		t.Fatal("相同材料（不同附件顺序）应复用整案回执并逐字节发布相同记录")
	}
	// 首批无对比标签，第二批必须明确标注仍存在且前次状态正确。两个实际回读值均保留原样。
	expectedReplay := make([]filingaudit.AuditConclusion, len(saved[0]))
	for i, firstCard := range saved[0] {
		if firstCard.Change != "" || firstCard.PreviousConclusion != "" {
			t.Fatal("首轮不应具有历史结论")
		}
		expectedReplay[i] = firstCard
		expectedReplay[i].Change = "existing"
		expectedReplay[i].PreviousConclusion = firstCard.Conclusion
	}
	expected, err := json.Marshal(expectedReplay)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := json.Marshal(saved[1])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(expected, actual) {
		t.Fatalf("复跑的结论、证据或对比状态与预期不一致，首轮 %d 张，复跑 %d 张", len(expectedReplay), len(saved[1]))
	}
	unit.Name = "新单位名录"
	_ = run(false)
	if model.calls != 2 {
		t.Fatal("名录变化后应请求模型")
	}
	materials[0].Digest = strings.Repeat("c", 64)
	_ = run(false)
	if model.calls != 3 {
		t.Fatal("附件摘要变化后应请求模型")
	}
	_ = run(true)
	_ = run(false)
	if model.calls != 4 || model.qualityCalls != 4 {
		t.Fatal("显式刷新应重新调用并更新同案缓存")
	}
	model.partial = true
	_ = run(true)
	model.partial = false
	_ = run(false)
	_ = run(false)
	if model.relationCalls != 5 {
		t.Fatalf("跨章复核应只随新快照调用，共调用 %d 次", model.relationCalls)
	}
	if !model.resumed || model.calls != 5 || model.qualityCalls != 6 {
		t.Fatalf("部分回执未正确接续，主审 %d 次、质量 %d 次、恢复 %t", model.calls, model.qualityCalls, model.resumed)
	}
}
