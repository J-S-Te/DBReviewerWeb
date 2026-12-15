package precheck

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"grade-business/internal/filingcontract"
)

// snapshotResponse 用途 模拟服务对平台提交的同版上一批结论进行差异判定并回传双边原件依据。
// 参数 t 用于报告请求错误，r 为平台发来的原件和历史快照。
// 返回值 具备跨章疑点、双侧证据和前次状态的测试回执。
func snapshotResponse(t *testing.T, r *http.Request) reviewerReply {
	t.Helper()
	evidence := []filingcontract.Evidence{
		{AttachmentID: "report", FileName: "报告.docx", Location: "第 2 段", Quote: "第二级"},
		{AttachmentID: "report", FileName: "报告.docx", Location: "第 3 段", Quote: "第三级"},
	}
	card := filingcontract.AuditConclusion{
		ID: "business-grade", Domain: "reasoning", CheckKey: "business_grade",
		Conclusion: "pending", Evidence: evidence, Reason: "两段业务等级不一致。",
	}
	if len(r.MultipartForm.File["prior"]) > 0 {
		file, _, err := r.FormFile("prior")
		if err != nil {
			t.Error(err)
			return reviewerReply{}
		}
		defer file.Close()
		var prior previousReview
		if err := json.NewDecoder(file).Decode(&prior); err != nil || prior.Coverage == nil ||
			len(prior.Coverage.Conclusions) != 1 || prior.Coverage.Conclusions[0].ID != card.ID ||
			len(prior.Coverage.Conclusions[0].Evidence) != 2 {
			t.Error("历史比对遗漏前次双侧依据")
			return reviewerReply{}
		}
		card.Change, card.PreviousConclusion = "existing", prior.Coverage.Conclusions[0].Conclusion
	}
	var result reviewerReply
	result.Coverage = &filingcontract.Coverage{
		Status: "complete", Conclusions: []filingcontract.AuditConclusion{card},
	}
	result.Checks = []filingcontract.Result{{RuleID: "protection_level", Status: "pass",
		Message: "定级矩阵已核对", Evidence: evidence[:1]}}
	result.Comprehensive = &filingcontract.ComprehensiveReview{Status: "complete", Published: true,
		Items: []filingcontract.ComprehensiveItem{{
			Domain: "relation", Key: card.CheckKey, Subject: "业务等级与最终结论",
			Status: "checked", Evidence: evidence[:1],
		}}}
	return result
}

// TestIdenticalAuditSnapshotsReplay 用途 用真实存储和完整后台链路验证同案同材料复跑的发布字节。
// 参数 t 为隔离 PostgreSQL、合成备案表和报告的测试上下文。
// 返回值 无，重复请求未命中、更新后命中旧值或显式刷新未生效时失败。
func TestIdenticalAuditSnapshotsReplay(t *testing.T) {
	pool := isolatedPool(t)
	ctx := t.Context()
	var filing string
	if err := pool.QueryRow(ctx, `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,material_revision)
		VALUES('filing','AUDIT-SNAPSHOT','样例系统','样例单位','评测单位','2',1) RETURNING id::text`).Scan(&filing); err != nil {
		t.Fatal(err)
	}
	keys := make(chan string, 1)
	unit := filingcontract.Unit{Name: "样例单位"}
	materials := []Material{
		{ID: "form", Kind: "filing_form", FileName: "备案表.docx", Digest: strings.Repeat("a", 64)},
		{ID: "report", Kind: "classification_report", FileName: "报告.docx", Digest: strings.Repeat("b", 64)},
	}
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1, Materials: materials}, nil
	})
	service.WithUnitSource(func(context.Context, string) (filingcontract.Unit, error) { return unit, nil })
	serveTestReviewer(t, service, func(w http.ResponseWriter, r *http.Request, in reviewerManifest) {
		if !in.AuthorizeText || len(in.Attachments) != 2 || in.Unit == nil || len(in.ResumeKey) != 64 {
			t.Error("主审清单缺失授权、附件、单位或续审标识")
		}
		keys <- in.ResumeKey
		writeTestResult(w, in, snapshotResponse(t, r))
	})
	var requests []string
	var saved [][]filingcontract.AuditConclusion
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
		select {
		case key := <-keys:
			requests = append(requests, key)
		default:
			t.Fatal("未提交给独立审核服务")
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
	if second := run(false); requests[0] != requests[1] || !bytes.Equal(first, second) {
		t.Fatal("相同材料（不同附件顺序）应复用整案回执并逐字节发布相同记录")
	}
	// 首批无对比标签，第二批必须明确标注仍存在且前次状态正确。两个实际回读值均保留原样。
	expectedReplay := make([]filingcontract.AuditConclusion, len(saved[0]))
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
	if requests[1] == requests[2] {
		t.Fatal("名录变化后应请求模型")
	}
	materials[0].Digest = strings.Repeat("c", 64)
	_ = run(false)
	if requests[2] == requests[3] {
		t.Fatal("附件摘要变化后应请求模型")
	}
	_ = run(true)
	_ = run(false)
	if requests[3] == requests[4] || requests[4] != requests[5] {
		t.Fatal("显式刷新应重建同案检查点，随后同版审核沿用刷新后的回执")
	}
}
