package filingassistant

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/internal/cases"
)

// newHistoryImportHarness 用途 连接隔离库、独立原件目录和真实运营者权限网关。
// 参数 t 为测试上下文，审核取证与助手映射使用本地 HTTP 替身。
// 返回值 已登录的加密导入环境、测试连接池、合成原件与审核替身。
func newHistoryImportHarness(t *testing.T) (*testHarness, *pgxpool.Pool, []byte, *fakeReviewer) {
	t.Helper()
	h, pool, reviewer, _, original := newPGImportJobHarness(t, true)
	dir := t.TempDir()
	records, err := cases.New(pool, dir, "合成资料")
	if err != nil {
		t.Fatal(err)
	}
	seedHistoryImport(t, pool, dir, original)
	mux := http.NewServeMux()
	h.service.principal = access.Current
	WithHistoryMaterials(records)(h.service)
	h.service.Register(mux)
	records.RegisterOperatorFilingRoutes(mux)
	handler := access.New(pool).Protect(mux)
	session := historyOperatorSession(t, pool, handler)
	h.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(session)
		handler.ServeHTTP(w, r)
	})
	return h, pool, original, reviewer
}

// historyOperatorSession 用途 经账号开通、首次登录和改密取得测试运营者的有效会话。
// 参数 t 为测试上下文，pool 为隔离库，handler 为本地权限网关。
// 返回值 正式签发的测试会话，开通、改密或登录失败时终止测试。
func historyOperatorSession(t *testing.T, pool *pgxpool.Pool, handler http.Handler) *http.Cookie {
	t.Helper()
	name := "history-fixture"
	initial, next := "Aa1!"+testUUID(), "Bb2!"+testUUID()
	if _, err := access.Provision(t.Context(), pool, access.AccountInput{
		Username: name, Name: "历史材料测试", Role: access.Operator, SubjectID: unitA, Password: initial,
	}); err != nil {
		t.Fatal(err)
	}
	login := func(password string) *http.Cookie {
		h := &testHarness{handler: handler}
		resp := h.do(http.MethodPost, "/api/v1/auth/login", mustEncode(t, map[string]string{
			"username": name, "password": password, "cityCode": "331000",
		}))
		if resp.Code != 200 || len(resp.Result().Cookies()) != 1 {
			t.Fatalf("登录失败 %d %s", resp.Code, resp.Body.String())
		}
		return resp.Result().Cookies()[0]
	}
	session := login(initial)
	h := &testHarness{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(session)
		handler.ServeHTTP(w, r)
	})}
	resp := h.do(http.MethodPost, "/api/v1/auth/password", mustEncode(t, map[string]string{
		"currentPassword": initial, "newPassword": next,
	}))
	if resp.Code != 204 {
		t.Fatalf("改密失败 %d %s", resp.Code, resp.Body.String())
	}
	return login(next)
}

const (
	historyFilingID     = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	historyAttachmentID = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
)

// seedHistoryImport 用途 构造已通过的正式备案以及同内容的受控 DOCX 原件。
// 参数 t 为测试上下文，pool 为临时模式，dir 为隔离附件目录，original 为合成 DOCX。
// 返回值 无，建档失败时终止测试。
func seedHistoryImport(t *testing.T, pool *pgxpool.Pool, dir string, original []byte) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO directory_parties
		(id,kind,scope_name,name,code,district) VALUES
		($1,'unit','测试单位','测试单位','913310020000000027','椒江区'),
		($2,'unit','其他单位','其他单位','913310020000000035','椒江区')`, unitA, unitB); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO business_cases
		(id,kind,number,system_name,organization_name,assessment_org,level,status,directory_unit_id)
		VALUES ($1,'filing','历史来源','历史系统','测试单位','','2','approved',$2)`,
		historyFilingID, unitA); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("a", 48)
	if err := os.WriteFile(filepath.Join(dir, key), original, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO case_attachments
		(id,case_id,kind,file_name,file_key,size_bytes,upload_digest)
		VALUES ($1,$2,'filing_form','正式来源.docx',$3,$4,$5)`,
		historyAttachmentID, historyFilingID, key, len(original), digestBytes(original)); err != nil {
		t.Fatal(err)
	}
}

// TestHistoryImportPostgresLifecycle 用途 验证来源持久化、去重、加密、候选显式采纳和撤销。
// 参数 t 为真实隔离 PostgreSQL 与会话测试上下文。
// 返回值 无，来源丢失、擅自写入草稿或失效来源仍可采纳时失败。
func TestHistoryImportPostgresLifecycle(t *testing.T) {
	h, pool, original, reviewer := newHistoryImportHarness(t)
	task := h.create(t, "op-history-task", "复用材料", importTaskContent, generationRV)
	path := importJobPath(task.TaskID)
	catalog := h.do(http.MethodGet, "/api/v1/operator/filings/"+historyFilingID+"/attachments", "")
	if catalog.Code != 200 || decodeMap(t, catalog)["materialRevision"] != float64(0) {
		t.Fatalf("运营者附件目录缺少材料版本 %d %s", catalog.Code, catalog.Body.String())
	}
	resp := h.do(http.MethodPost, path, historyImportRequest)
	if resp.Code != 202 || resp.Header().Get("X-Filing-Job-Created") != "true" {
		t.Fatalf("未受理历史来源 %d %s", resp.Code, resp.Body.String())
	}
	job := decodeImportJobResp(t, resp.Body.Bytes())
	source := job.HistorySource
	if source == nil || source.FilingID != historyFilingID || source.AttachmentID != historyAttachmentID ||
		source.MaterialRevision != 0 || source.SelectedAt.IsZero() || source.SelectedAt.After(time.Now()) ||
		job.FileDigest != digestBytes(original) || job.FileName != "正式来源.docx" || job.MaterialKind != "filing_form" {
		t.Fatalf("未保留受信身份或内容 %s", resp.Body.String())
	}
	dup := h.do(http.MethodPost, path, historyImportRequest)
	if dup.Header().Get("X-Filing-Job-Created") != "false" || decodeImportJobResp(t, dup.Body.Bytes()).ID != job.ID {
		t.Fatal("同一历史来源重试没有复用原作业")
	}
	upload := uploadImportJob(t, h, task.TaskID, importRequestJSON(1, "filing_form", nil), "自传.docx", original)
	other := decodeImportJobResp(t, upload.body)
	if upload.created != "true" || other.ID == job.ID || other.HistorySource != nil || reviewer.count() != 0 {
		t.Fatal("同摘要的自传材料丢失来源隔离或在入队阶段执行了取证")
	}
	if res := h.do(http.MethodPost, path+"/"+other.ID+"/cancel", ""); res.Code != 200 {
		t.Fatalf("取消自传作业失败 %d", res.Code)
	}
	if !processOneImportJob(t, h) || reviewer.count() != 1 || !bytes.Equal(reviewer.recorded()[0].Original, original) {
		t.Fatal("作业未使用正式原件取证")
	}
	done := decodeImportJobResp(t, h.do(http.MethodGet, path+"/"+job.ID, "").Body.Bytes())
	if done.ImportID == nil || done.HistorySource == nil || *done.HistorySource != *source {
		t.Fatalf("来源归档错误 %+v", done)
	}
	checkHistoryImportArchive(t, h, pool, task.TaskID, *done.ImportID, source)
}

// checkHistoryImportArchive 用途 核验加密存档、来源可见性、重新鉴权和显式采纳撤销。
// 参数 t、h 和 pool 为测试环境，taskID、importID 定位草稿与归档，source 为最初的受信来源。
// 返回值 无，归档不一致或采纳权限失效时终止测试。
func checkHistoryImportArchive(t *testing.T, h *testHarness, pool *pgxpool.Pool, taskID, importID string, source *historySource) {
	t.Helper()
	list := "/api/operator/filing-assistant/tasks/" + taskID + "/imports"
	path := list + "/" + importID
	for _, target := range []string{list, path} {
		r := h.do(http.MethodGet, target, "")
		if r.Code != 200 || !strings.Contains(r.Body.String(), mustEncode(t, source)) {
			t.Fatalf("导入详情或摘要未保留来源 %d %s", r.Code, r.Body.String())
		}
	}
	if h.getTask(t, taskID).CurrentRevision != 1 || retentionCount(t, pool, `SELECT count(*) FROM filing_task_imports
		WHERE id=$1 AND original_bytes IS NULL AND original_bytes_ciphertext IS NOT NULL
		AND proposal IS NULL AND proposal_ciphertext IS NOT NULL`, importID) != 1 {
		t.Fatal("历史取证不应自动写入或绕过原件、候选加密")
	}
	body := applyRequestBody(t, 1, "op-history-apply", "p-object")
	if _, err := pool.Exec(t.Context(), `UPDATE business_cases SET cancelled_at=now() WHERE id=$1`, historyFilingID); err != nil {
		t.Fatal(err)
	}
	assertCode(t, h.do(http.MethodPost, path+"/apply", body), 404, "not_found")
	assertCode(t, h.do(http.MethodGet, path+"/original", ""), 404, "not_found")
	assertCode(t, h.do(http.MethodGet, path, ""), 404, "not_found")
	if _, err := pool.Exec(t.Context(), `UPDATE business_cases SET cancelled_at=NULL WHERE id=$1`, historyFilingID); err != nil {
		t.Fatal(err)
	}
	applied := h.do(http.MethodPost, path+"/apply", body)
	detail, content := decodeTaskContent(t, h, taskID)
	if applied.Code != 200 || detail.CurrentRevision != 2 || content.Objects[0].Values["form_t2_01_system_name"] != "智慧教务系统" {
		t.Fatalf("显式采纳失败 %s", applied.Body.String())
	}
	undo := h.do(http.MethodPost, path+"/undo", `{"expectedRevision":2,"operationId":"op-history-undo"}`)
	detail, content = decodeTaskContent(t, h, taskID)
	if undo.Code != 200 || detail.CurrentRevision != 3 || content.Objects[0].Values["form_t2_01_system_name"] != "教务系统" {
		t.Fatalf("撤销未恢复原字段 %s", undo.Body.String())
	}
}

// TestHistoryImportPostgresRejectsUnavailable 用途 拒绝伪造归属、陈旧版本、已替换附件及不支持的类型。
// 参数 t 为真实权限网关与 PostgreSQL 测试环境。
// 返回值 无，拒绝错误或遗留作业、取证、草稿变动时失败。
func TestHistoryImportPostgresRejectsUnavailable(t *testing.T) {
	h, pool, _, reviewer := newHistoryImportHarness(t)
	task := h.create(t, "op-history-denied", "来源范围", importTaskContent, generationRV)
	path := importJobPath(task.TaskID)
	for _, request := range []string{
		strings.Replace(historyImportRequest, historyFilingID, testUUID(), 1),
		strings.Replace(historyImportRequest, historyAttachmentID, testUUID(), 1),
		strings.Replace(historyImportRequest, `"materialRevision":0`, `"materialRevision":1`, 1),
	} {
		assertCode(t, h.do(http.MethodPost, path, request), 404, "not_found")
	}
	for _, change := range []string{
		`directory_unit_id='` + unitB + `'`, `directory_unit_id=NULL`, `organization_name='其他单位'`,
		`status='draft'`, `cancelled_at=now()`, `material_revision=2`,
	} {
		if _, err := pool.Exec(t.Context(), `UPDATE business_cases SET `+change+` WHERE id=$1`, historyFilingID); err != nil {
			t.Fatal(err)
		}
		assertCode(t, h.do(http.MethodPost, path, historyImportRequest), 404, "not_found")
		if _, err := pool.Exec(t.Context(), `UPDATE business_cases SET directory_unit_id=$1,
			organization_name='测试单位',status='approved',cancelled_at=NULL,material_revision=0
			WHERE id=$2`, unitA, historyFilingID); err != nil {
			t.Fatal(err)
		}
	}
	checkHistoryAttachmentDenials(t, h, pool, path)
	if reviewer.count() != 0 || h.getTask(t, task.TaskID).CurrentRevision != 1 ||
		retentionCount(t, pool, `SELECT count(*) FROM filing_task_import_jobs`) != 0 {
		t.Fatal("无效来源不得创建作业、取证或修改草稿")
	}
}

// checkHistoryAttachmentDenials 用途 验证正式附件的替换、移交、损坏和格式边界。
// 参数 t 和 h 为 HTTP 测试环境，pool 为临时模式，path 为任务的作业入口。
// 返回值 无，任一异常材料通过校验时失败。
func checkHistoryAttachmentDenials(t *testing.T, h *testHarness, pool *pgxpool.Pool, path string) {
	t.Helper()
	for _, item := range []struct {
		change string
		status int
		code   string
	}{
		{`superseded_at=now()`, 404, "not_found"},
		{`merge_history_scope='测试单位'`, 404, "not_found"},
		{`upload_digest=repeat('0',64)`, 404, "not_found"},
		{`kind='supporting'`, 400, "invalid_document"},
		{`file_name='扫描件.pdf'`, 400, "invalid_document"},
	} {
		if _, err := pool.Exec(t.Context(), `UPDATE case_attachments SET superseded_at=NULL,
			merge_history_scope=NULL,upload_digest=NULL,kind='filing_form',file_name='正式来源.docx'
			WHERE id=$1`, historyAttachmentID); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), `UPDATE case_attachments SET `+item.change+` WHERE id=$1`, historyAttachmentID); err != nil {
			t.Fatal(err)
		}
		assertCode(t, h.do(http.MethodPost, path, historyImportRequest), item.status, item.code)
	}
}

// TestHistoryImportPostgresExpiry 用途 验证台账过期阻止入队，来源在领取前失效时不发出取证请求。
// 参数 t 为真实权限网关和独立数据库测试环境。
// 返回值 无，使用过期材料、创建归档或残留原件时失败。
func TestHistoryImportPostgresExpiry(t *testing.T) {
	h, pool, _, reviewer := newHistoryImportHarness(t)
	task := h.create(t, "op-history-expiry", "正式材料有效期", importTaskContent, generationRV)
	path := importJobPath(task.TaskID)
	_, err := pool.Exec(t.Context(), `INSERT INTO material_expiry_records
		(request_id,request_digest,filing_id,case_id,case_kind,source_attachment_id,attachment_kind,
		number,system_name,organization_name,institution_name,valid_until,warning_days,evidence)
		VALUES(gen_random_uuid(),repeat('a',64),$1,$1,'filing',$2,'filing_form','历史来源',
		'历史系统','测试单位','',(now() AT TIME ZONE 'Asia/Shanghai')::date-1,7,'合成凭证')`,
		historyFilingID, historyAttachmentID)
	if err != nil {
		t.Fatal(err)
	}
	assertCode(t, h.do(http.MethodPost, path, historyImportRequest), 404, "not_found")
	if _, err := pool.Exec(t.Context(), `UPDATE material_expiry_records
		SET valid_until=(now() AT TIME ZONE 'Asia/Shanghai')::date WHERE source_attachment_id=$1`,
		historyAttachmentID); err != nil {
		t.Fatal(err)
	}
	resp := h.do(http.MethodPost, path, historyImportRequest)
	if resp.Code != 202 {
		t.Fatalf("当日有效材料应可受理 %d %s", resp.Code, resp.Body.String())
	}
	job := decodeImportJobResp(t, resp.Body.Bytes())
	if _, err := pool.Exec(t.Context(), `UPDATE case_attachments SET superseded_at=now()
		WHERE id=$1`, historyAttachmentID); err != nil {
		t.Fatal(err)
	}
	if !processOneImportJob(t, h) || reviewer.count() != 0 {
		t.Fatal("材料已被替换，不应调用审核取证")
	}
	done := decodeImportJobResp(t, h.do(http.MethodGet, path+"/"+job.ID, "").Body.Bytes())
	if done.Status != importJobFailed || done.ErrorCode != "task_unavailable" || done.ImportID != nil ||
		retentionCount(t, pool, `SELECT count(*) FROM filing_task_import_jobs
		WHERE id=$1 AND original_bytes IS NULL AND original_bytes_ciphertext IS NULL`, job.ID) != 1 {
		t.Fatalf("无效来源必须按失败收尾并释放原件 %+v", done)
	}
}

// TestHistoryImportPostgresVersionAndRevocation 用途 核实同一附件跨版本保留独立作业并在停权后停止取证。
// 参数 t 为真实权限网关及隔离数据库测试环境。
// 返回值 无，跨版本误复用或失效账号继续取证时失败。
func TestHistoryImportPostgresVersionAndRevocation(t *testing.T) {
	h, pool, _, reviewer := newHistoryImportHarness(t)
	task := h.create(t, "op-history-versions", "历史材料版本", importTaskContent, generationRV)
	path := importJobPath(task.TaskID)
	if _, err := pool.Exec(t.Context(), `UPDATE case_attachments SET kind='classification_report'
		WHERE id=$1`, historyAttachmentID); err != nil {
		t.Fatal(err)
	}
	first := h.do(http.MethodPost, path, historyImportRequest)
	if _, err := pool.Exec(t.Context(), `UPDATE business_cases SET material_revision=1
		WHERE id=$1`, historyFilingID); err != nil {
		t.Fatal(err)
	}
	current := strings.Replace(historyImportRequest, `"materialRevision":0`, `"materialRevision":1`, 1)
	second := h.do(http.MethodPost, path, current)
	before := decodeImportJobResp(t, first.Body.Bytes())
	after := decodeImportJobResp(t, second.Body.Bytes())
	if first.Code != 202 || second.Code != 202 || before.ID == after.ID ||
		before.FileDigest != after.FileDigest || after.MaterialKind != "classification_report" ||
		after.HistorySource == nil || after.HistorySource.MaterialRevision != 1 {
		t.Fatal("同摘要的不同来源版本必须保留各自的作业")
	}
	if _, err := pool.Exec(t.Context(), `UPDATE access_accounts SET enabled=false
		WHERE subject_id=$1`, unitA); err != nil {
		t.Fatal(err)
	}
	if !processOneImportJob(t, h) || !processOneImportJob(t, h) || reviewer.count() != 0 ||
		retentionCount(t, pool, `SELECT count(*) FROM filing_task_import_jobs WHERE task_id=$1
			AND status='failed' AND error_code='task_unavailable' AND import_id IS NULL`, task.TaskID) != 2 {
		t.Fatal("材料版本失效或账号停用后不得取证或归档")
	}
}
