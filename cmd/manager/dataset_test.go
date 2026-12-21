package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"grade-business/internal/access"
	"grade-business/internal/cases"
	"grade-business/internal/precheck"
	"grade-business/migrations"
)

// TestDatasetOnIsolatedDB 验证管理员跨两类审核采样、分区、改判失效和导出边界。
func TestDatasetOnIsolatedDB(t *testing.T) {
	dsn := os.Getenv("GRADE_ACCESS_TEST_DSN")
	if dsn == "" {
		t.Skip("需要独立测试库 GRADE_ACCESS_TEST_DSN")
	}
	ctx := t.Context()
	db := accessTestSchema(t, dsn)
	if err := migrations.Apply(ctx, db); err != nil {
		t.Fatal(err)
	}
	unit, _, org, _ := accessSubjects(t, db)
	filing := accessFiling(t, db, "数据集测试", "权限单位甲", "权限机构甲", unit, org)
	records, err := cases.New(db, t.TempDir(), "数据集测试")
	if err != nil {
		t.Fatal(err)
	}
	hit := accessRequest(t, routes(settings{address: "127.0.0.1:18549"}, db, records, precheck.New(db, materialSource(records)), http.NotFoundHandler()))
	login := func(name, area string) *http.Cookie {
		role := access.SystemAdmin
		if area != "" {
			role = access.Regulator
		}
		if _, err := access.Provision(ctx, db, access.AccountInput{Role: role, Username: name, Name: name, PersonKey: name, AreaCode: area, Password: testInitialPassword}); err != nil {
			t.Fatal(err)
		}
		return accessLogin(t, hit, name, area)
	}
	admin := login("sample-admin", "")
	regulator := login("sample-reg", "331002")
	const api = "/api/v1/admin/dataset/"
	hit(nil, "GET", api+"sources", nil, 401)
	hit(regulator, "GET", api+"sources", nil, 403)
	hit(regulator, "POST", api+"batches", map[string]any{}, 403)
	hit(regulator, "GET", api+"releases/invalid/export", nil, 403)
	var job, upload, run, owner string
	if err := db.QueryRow(ctx, `INSERT INTO filing_prechecks(filing_id,revision,materials,status,audit_coverage,audit_issues)
 VALUES($1,0,'[]','succeeded','{"conclusions":[{"id":"C1","ruleIds":["carried_data"],"title":"存储位置","conclusion":"defect","reason":"机器判断","evidence":[{"attachmentId":"a","location":"表六","quote":"单位名称：隐私演示公司，备份"},{"attachmentId":"b","location":"R04","quote":"数据存储在云平台"}]}]}','[]') RETURNING id::text`, filing).Scan(&job); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT id::text FROM access_accounts WHERE role_code='ROLE_SYS_ADMIN' LIMIT 1`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `INSERT INTO report_ai_review_uploads(id,owner_id,request_id,file_name,source_sha256,source_bytes) VALUES(gen_random_uuid(),$1,gen_random_uuid(),'demo.pdf',repeat('a',64),123) RETURNING id::text`, owner).Scan(&upload); err != nil {
		t.Fatal(err)
	}
	raw := map[string]any{"contract": "dbdr-review-v2", "run": map[string]any{"run_id": "demo", "status": "COMPLETED", "tenant_id": "grade-business", "input_contract": "dbdp-report-v2", "input_sha256": strings.Repeat("b", 64), "access_scope": "report/" + upload + "/source/" + strings.Repeat("a", 64), "source_sha256": strings.Repeat("a", 64)}, "issues": []any{map[string]any{"issue_id": "1", "title": "隐藏的机器结论", "code": "CHECK", "evidences": []any{map[string]any{"pages": []int{1}, "quote": "系统仅限内部使用。"}}}}, "ledger": []any{map[string]any{"unit_id": "D1", "status": "NO_FINDING", "pages": []int{1}}}}
	if err := db.QueryRow(ctx, `INSERT INTO report_ai_review_runs(id,upload_id,requested_by,idempotency_key,request_sha256,attachment_id,file_name,source_sha256,source_bytes,material_revision,pages,mode,profile,status,publication_sha256,result)
 VALUES(gen_random_uuid(),$1,$2,gen_random_uuid(),repeat('a',64),$1,'demo.pdf',repeat('a',64),123,0,'1','DETERMINISTIC','test','COMPLETED',repeat('b',64),$3) RETURNING id::text`, upload, owner, raw).Scan(&run); err != nil {
		t.Fatal(err)
	}
	post := func(path string, v any, want int) string {
		return strings.TrimSpace(hit(admin, "POST", api+path, v, want).Body.String())
	}
	get := func(path string) string { return hit(admin, "GET", api+path, nil, 200).Body.String() }
	if !strings.Contains(get("sources"), job) {
		t.Fatal("未读取成功批次")
	}
	p := map[string]any{"kind": "filing", "job": job, "partition": "train", "authorized": false}
	post("batches", p, 400)
	p["authorized"] = true
	b := strings.Trim(post("batches", p, 200), "\"")
	if strings.Trim(post("batches", p, 200), "\"") != b {
		t.Fatal("重复创建")
	}
	p["partition"] = "blind"
	post("batches", p, 409)
	first := func(batch string) string {
		var rows []struct{ ID string }
		if err := json.Unmarshal([]byte(get("batches/"+batch+"/tasks")), &rows); err != nil || len(rows) == 0 {
			t.Fatalf("任务未生成 %v", err)
		}
		return "tasks/" + rows[0].ID
	}
	path := first(b)
	if !strings.Contains(get(path), "隐私演示公司") {
		t.Fatal("未提取证据")
	}
	// 现有业务意见精确对齐批次及修订，撤回再同步后不再带出备注。
	if _, err = db.Exec(ctx, `INSERT INTO filing_precheck_conclusion_reviews(filing_id,job_id,conclusion_id,material_revision,version,decision,remark,reviewer_id,reviewer_name)
 VALUES($1,$2,'C1',0,1,'dismissed','业务意见不可外发',$3,'样例')`, filing, job, owner); err != nil {
		t.Fatal(err)
	}
	syncPath := "batches/" + b + "/feedback"
	post(syncPath, nil, 200)
	if !strings.Contains(get(path), "业务意见不可外发") || !strings.Contains(get("batches/"+b+"/tasks?lane=verify"), strings.TrimPrefix(path, "tasks/")) {
		t.Fatal("历史意见未关联")
	}
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Messages []struct{ Content string } }
		if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Messages) != 2 || strings.Contains(in.Messages[1].Content, "业务意见不可外发") || strings.Contains(in.Messages[1].Content, "机器判断") {
			t.Error("教师输入污染")
			w.WriteHeader(400)
			return
		}
		v := `{"verdict":"clear","reason":"事实相容","citations":[{"id":0,"quote":"隐私演示公司"}]}`
		if count.Add(1) == 2 {
			v = `{"verdict":"review","reason":"疑点待核","citations":[]}`
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": v}}}})
	}))
	defer server.Close()
	t.Setenv("DATASET_TEACHER_ENABLED", "true")
	t.Setenv("DATASET_TEACHER_URL", server.URL)
	t.Setenv("DATASET_TEACHER_MODEL", "test")
	t.Setenv("DATASET_TEACHER_KEY", "")
	teach := "batches/" + b + "/teach"
	post(teach, map[string]bool{"authorized": false}, 400)
	post(teach, map[string]bool{"authorized": true}, 200)
	post(teach, map[string]bool{"authorized": true}, 200)
	if !strings.Contains(get(path), `"disputed":true`) || count.Load() != 2 || !strings.Contains(get(path), `"stage":"open"`) {
		t.Fatal("预标注未保留分歧或重复提交")
	}
	if _, err = db.Exec(ctx, "DELETE FROM filing_precheck_conclusion_reviews WHERE job_id=$1", job); err != nil {
		t.Fatal(err)
	}
	post(syncPath, nil, 200)
	if strings.Contains(get(path), "业务意见不可外发") || strings.Contains(get(path), "dismissed") {
		t.Fatal("旧意见撤销未生效")
	}
	l := map[string]any{"version": 0, "verdict": "clear", "reason": "用途或角色不同", "selected": []int{8}, "approved": true, "notes": "管理员内部备注"}
	post(path+"/labels", l, 400)
	l["sameBasis"] = true
	l["selected"] = []int{0}
	post(path+"/labels", l, 400)
	l["selected"] = []int{0, 1}
	post(path+"/labels", l, 200)
	post(path+"/labels", l, 409)
	for _, f := range []string{"sft", "dpo"} {
		release := strings.Trim(post("batches/"+b+"/releases", map[string]any{"format": f, "authorized": true}, 200), "\"")
		file := "releases/" + release + "/export"
		data := get(file)
		members := get("releases/" + release + "/members")
		if !strings.Contains(members, strings.TrimPrefix(path, "tasks/")) || !strings.Contains(members, `"line":1`) || strings.Contains(members, "隐私演示公司") {
			t.Fatal("版本行号和任务映射错误")
		}
		if !strings.Contains(data, "NO_FINDING") || !strings.Contains(data, "隐私演示公司") || strings.Contains(data, "管理员内部备注") {
			t.Fatalf("导出内容错误 %s", data)
		}
		if f == "dpo" {
			post(path+"/labels", map[string]any{"version": 1, "verdict": "reopen", "reason": "撤回重审"}, 200)
			hit(admin, "GET", api+file, nil, 404)
			if strings.Contains(get("releases/"+release+"/members"), "task") {
				t.Fatal("旧版仍能查看成员")
			}
		}
	}
	claim := map[string]any{"tasks": []string{strings.TrimPrefix(path, "tasks/")}, "title": "复核原文冲突"}
	claimID := post("batches/"+b+"/claims", claim, 200)
	if post("batches/"+b+"/claims", claim, 200) != claimID {
		t.Fatal("补录重复")
	}
	if !strings.Contains(get("tasks/"+strings.Trim(claimID, "\"")), "复核原文冲突") {
		t.Fatal("未保留补录")
	}
	rec := map[string]any{"section_code": "D.1", "security_category": "安全计算环境"}
	for _, field := range []string{"requirement_set", "target_object", "control_point", "indicator", "result_record", "compliance"} {
		rec[field] = map[string]any{"status": "OK", "value": "合成附录原文" + field, "pages": []int{1}}
	}
	snapshot := map[string]any{"contract": "dbdp-report-v2", "meta": map[string]any{"contract_version": "2.3", "source_sha256": strings.Repeat("a", 64), "total_physical_pages": 1}, "item_records": []any{rec}}
	if _, err = db.Exec(ctx, "UPDATE report_ai_review_runs SET appendix_d_snapshot=$2 WHERE id=$1", run, snapshot); err != nil {
		t.Fatal(err)
	}
	p["kind"] = "report"
	p["job"] = run
	batch := strings.Trim(post("batches", p, 200), "\"")
	post("batches/"+batch+"/teach", map[string]bool{"authorized": true}, 404)
	post("batches/"+batch+"/feedback", nil, 404)
	var tasks []struct{ ID string }
	if err := json.Unmarshal([]byte(get("batches/"+batch+"/tasks")), &tasks); err != nil {
		t.Fatal(err)
	}
	foundAppendix := false
	blind := ""
	for _, row := range tasks {
		detail := get("tasks/" + row.ID)
		if strings.Contains(detail, "合成附录原文compliance") && strings.Contains(detail, `"requireAll":true`) {
			foundAppendix = true
		}
		if strings.Contains(detail, "系统仅限内部使用") {
			blind = "tasks/" + row.ID
		}
	}
	if !foundAppendix {
		t.Fatal("未接入当前正式解析的附录记录")
	}
	if blind == "" {
		t.Fatal("盲审缺任务")
	}
	if data := get(blind); strings.Contains(data, "隐藏的机器结论") || !strings.Contains(data, "系统仅限内部使用") {
		t.Fatalf("盲审信息错误 %s", data)
	}
	l["selected"] = []int{0}
	l["sameBasis"] = false
	l["notes"] = "独立首审"
	post(blind+"/labels", l, 200)
	l["version"] = 1
	post(blind+"/labels", l, 409)
	second := login("other-admin", "")
	if strings.Contains(hit(second, "GET", api+blind, nil, 200).Body.String(), "独立首审") {
		t.Fatal("泄露首审结果")
	}
	if got := hit(second, "POST", api+blind+"/labels", l, 200).Body.String(); !strings.Contains(got, "ready") {
		t.Fatal(got)
	}
	if !strings.Contains(get("batches"), batch) || !strings.Contains(get("releases"), "sft") {
		t.Fatal("缺少标注统计")
	}
	// 首轮双审一致后冻结盲测集。重开后失效，第二轮引入分歧，验证仲裁隔离。
	gold := map[string]any{"format": "gold", "authorized": true}
	post("batches/"+batch+"/releases", map[string]any{"format": "sft", "authorized": true}, 400)
	freeze := func() string {
		return "releases/" + strings.Trim(post("batches/"+batch+"/releases", gold, 200), "\"") + "/export"
	}
	file := freeze()
	if file != freeze() || !strings.Contains(get(file), "expected") {
		t.Fatal("盲测冻结不稳定")
	}
	post(blind+"/labels", map[string]any{"version": 2, "verdict": "reopen", "reason": "撤回重审"}, 200)
	hit(admin, "GET", api+file, nil, 404)
	l["version"] = 3
	post(blind+"/labels", l, 200)
	l["version"] = 4
	l["verdict"] = "issue"
	l["reason"] = "原文支持该问题"
	if result := hit(second, "POST", api+blind+"/labels", l, 200).Body.String(); !strings.Contains(result, "arbitrate") {
		t.Fatal(result)
	}
	l["version"] = 5
	post(blind+"/labels", l, 409)
	hit(second, "POST", api+blind+"/labels", l, 409)
	third := login("third-admin", "")
	if !strings.Contains(hit(third, "GET", api+blind, nil, 200).Body.String(), "独立首审") {
		t.Fatal("仲裁缺少意见")
	}
	hit(third, "POST", api+blind+"/labels", l, 200)
	next := freeze()
	if file == next || strings.Contains(get(next), "隐藏的机器结论") {
		t.Fatal("仲裁结果或机器结论泄漏")
	}
	post("batches/"+batch+"/revoke", map[string]bool{"confirmed": true}, 200)
	hit(admin, "GET", api+next, nil, 404)
	post("batches", p, 409)
	hit(admin, "GET", api+blind, nil, 404)
}
