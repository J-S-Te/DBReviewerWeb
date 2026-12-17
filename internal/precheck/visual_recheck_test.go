package precheck

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"grade-business/internal/filingcontract"
)

// TestVisualRecheckOnlyQueuesSelectedGap 用途 验证单图入口只创建目标裁切的子批次并保留原结论。
// 参数 t 为使用独立 PostgreSQL 的测试上下文。
// 返回值 无，若创建了全案任务、丢失前序或接受不存在的范围则失败。
func TestVisualRecheckOnlyQueuesSelectedGap(t *testing.T) {
	pool := isolatedPool(t)
	var filing string
	err := pool.QueryRow(t.Context(), `INSERT INTO business_cases
		(kind,number,system_name,organization_name,assessment_org,level,material_revision)
		VALUES('filing','VISUAL-RECHECK-01','测试系统','测试单位','测试机构','2',1)
		RETURNING id::text`).Scan(&filing)
	if err != nil {
		t.Fatal(err)
	}
	materials := []Material{{ID: filing, Kind: "classification_report", FileName: "合成报告.docx"}}
	svc := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1, Materials: materials}, nil
	})
	location := "第 11 段 · 内嵌图像 image1.png · assets 图像区域 (0,0 1620×1080)"
	calls := 0
	reply := legacyReply(t, "visual", filing)
	serveTestReviewer(t, svc, func(w http.ResponseWriter, r *http.Request, m reviewerManifest) {
		calls++
		if !m.AuthorizeImages || !m.AuthorizeText || len(m.Attachments) != 1 || m.VisualRecheck == nil || m.VisualRecheck.Location != location || m.VisualRecheck.AttachmentID != filing || len(r.MultipartForm.File["prior"]) != 1 {
			t.Error("未按原授权和缺口范围补审")
		}
		json.NewEncoder(w).Encode(reviewerEvent{Version: 1, Type: "progress", Stage: "materials", Total: 1})
		json.NewEncoder(w).Encode(reviewerEvent{Version: 1, Type: "progress", Stage: filingcontract.ObservingImages, Total: 1})
		writeTestResult(w, m, reply)
	})
	coverage := filingcontract.Coverage{Status: "partial", Gaps: []filingcontract.CoverageGap{
		{AttachmentID: filing, FileName: "合成报告.docx", ScopeID: "classification_report",
			Location: location, Reason: "该处批准的图像区域缺少可复核的结论", VisualRecheck: "topology"},
	}}
	coverage.Gaps = append(coverage.Gaps, filingcontract.CoverageGap{
		AttachmentID: filing, FileName: "合成报告.docx", Location: "第 6 段", Reason: "其他原始缺口",
	})
	checks := []filingcontract.Result{
		{RuleID: "assets", Status: "fail", Message: "独立确认的存储问题"},
		{RuleID: "classification_date", Status: "manual", Message: "已登记的日期待核"},
	}
	var base string
	err = pool.QueryRow(t.Context(), `INSERT INTO filing_prechecks
		(filing_id,revision,materials,policy_version,policy_rules,check_profile,status,
		check_source,check_results,audit_coverage,finished_at,fallback_reason,authorized_by,authorized_at,target_images_authorized,material_reviews,material_review_total)
		VALUES($1,1,$2,(SELECT version FROM filing_material_policy WHERE singleton),'[]',$3,'succeeded',
		'deepseek',$4,$5,clock_timestamp(),'原有跨材料待核说明','test',clock_timestamp(),true,
 '[{"attachmentId":"parent-a","status":"reviewed"},{"attachmentId":"parent-b","status":"reviewed"}]',2) RETURNING id::text`,
		filing, materials, svc.profile(), checks, coverage).Scan(&base)
	if err != nil {
		t.Fatal(err)
	}
	var reviewer string
	err = pool.QueryRow(t.Context(), `INSERT INTO access_accounts
		(username,display_name,role_code,person_key,password_salt,password_hash)
		VALUES('visual-test-reviewer','合成审核员','ROLE_SYS_ADMIN','visual-test',
		decode(repeat('00',16),'hex'),decode(repeat('00',32),'hex')) RETURNING id::text`).Scan(&reviewer)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `INSERT INTO filing_precheck_issue_reviews
		(filing_id,job_id,issue_id,material_revision,version,decision,remark,reviewer_id,reviewer_name)
		VALUES($1,$2,repeat('a',64),1,4,'confirmed','人工已确认既有缺陷',$3,'合成审核员')`,
		filing, base, reviewer)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	svc.Register(mux)
	path := "/api/v1/filings/" + filing + "/prechecks/" + base + "/visual-recheck"
	post := func(at string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]string{
			"attachmentId": filing, "fileName": "合成报告.docx", "scopeId": "classification_report", "location": at,
		})
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		writer := httptest.NewRecorder()
		mux.ServeHTTP(writer, req)
		return writer
	}
	if rejected := post(location + " 其他位置"); rejected.Code != http.StatusConflict {
		t.Fatalf("不能补审原批不存在的裁切，实际 %d：%s", rejected.Code, rejected.Body)
	}
	accepted := post(location)
	if accepted.Code != http.StatusAccepted {
		t.Fatalf("应受理已登记的准确图像范围，实际 %d：%s", accepted.Code, accepted.Body)
	}
	var queued Job
	if err := json.Unmarshal(accepted.Body.Bytes(), &queued); err != nil {
		t.Fatal(err)
	}
	if queued.ID == "" || queued.ID == base || queued.Status != "queued" ||
		len(queued.Checks) != 2 || queued.Checks[0].Message != checks[0].Message {
		t.Fatalf("补审应是继承原结论的新批次：%+v", queued)
	}
	var parent string
	if err := pool.QueryRow(t.Context(), `SELECT visual_recheck->>'baseJobId' FROM filing_prechecks WHERE id=$1`,
		queued.ID).Scan(&parent); err != nil || parent != base {
		t.Fatalf("应持久保存准确的父批次和范围：parent=%q，%v", parent, err)
	}
	var inheritedVersion int
	var inheritedRemark string
	err = pool.QueryRow(t.Context(), `SELECT version,remark FROM filing_precheck_issue_reviews
		WHERE filing_id=$1 AND job_id=$2`, filing, queued.ID).Scan(&inheritedVersion, &inheritedRemark)
	if err != nil || inheritedVersion != 4 || inheritedRemark != "人工已确认既有缺陷" {
		t.Fatalf("新批次须继承此前的人工复核：%q，%v", inheritedRemark, err)
	}
	again := post(location)
	var same Job
	if err := json.Unmarshal(again.Body.Bytes(), &same); again.Code != http.StatusAccepted ||
		err != nil || same.ID != queued.ID {
		t.Fatalf("重复请求应复用原子批次：%d %s", again.Code, again.Body)
	}
	if err := svc.runOne(t.Context(), filing); err != nil {
		t.Fatal(err)
	}
	completed, err := svc.Get(t.Context(), filing, queued.ID)
	if err != nil || completed.Status != "succeeded" || completed.Coverage == nil ||
		len(completed.Coverage.Gaps) != 1 || completed.Coverage.Gaps[0].Reason != "其他原始缺口" ||
		len(completed.MaterialReviews) != 2 || completed.MaterialReviewTotal != 2 || completed.MaterialReviews[1].AttachmentID != "parent-b" ||
		calls != 1 || completed.Checks[1].Message != checks[1].Message ||
		completed.Checks[0].Status != "fail" || completed.Checks[0].Message != checks[0].Message ||
		!strings.Contains(completed.Fallback, "原有跨材料待核说明") {
		t.Fatalf("只应执行一次单图补审，其他确认、待核和覆盖均保留：%+v，%v", completed, err)
	}
	archived, err := svc.Get(t.Context(), filing, base)
	if err != nil || archived.Status != "succeeded" || archived.Coverage.Status != "partial" {
		t.Fatalf("原批次应保留可回读：%+v，%v", archived, err)
	}
}

// TestVisualRecheckFallbackCanClose 用途 验证同一图像第一次失败后的提示可在下一轮闭合。
// 参数 t 为补审成功、失败和全案既有提示的合成上下文。
// 返回值 无，若陈旧提示残留或丢了其他业务提示则失败。
func TestVisualRecheckFallbackCanClose(t *testing.T) {
	const base = "其他规则仍有待核内容"
	failed := contentResult{fallback: addVisualRecheckNotice(base, visualRecheckNoEvidence)}
	if !strings.Contains(failed.fallback, visualRecheckNoEvidence) {
		t.Fatalf("第一次失败应有明确提示：%q", failed.fallback)
	}
	if got := inheritedVisualRecheckFallback(failed.fallback); got != base {
		t.Fatalf("再次补审应只继承全案提示：%q", got)
	}
}
