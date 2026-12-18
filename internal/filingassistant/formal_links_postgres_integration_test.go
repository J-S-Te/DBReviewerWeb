package filingassistant

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func insertPGFormalCase(t *testing.T, pool *pgxpool.Pool, id, kind, number, system, org, status, filingID string) {
	t.Helper()
	var err error
	if kind == "filing" {
		_, err = pool.Exec(t.Context(), `INSERT INTO business_cases(id,kind,number,system_name,organization_name,assessment_org,level,status) VALUES($1,'filing',$2,$3,$4,'测试评估机构','1',$5)`, id, number, system, org, status)
	} else {
		_, err = pool.Exec(t.Context(), `INSERT INTO business_cases(id,kind,number,system_name,organization_name,assessment_org,level,filing_id,risk,status) VALUES($1,'report',$2,$3,$4,'测试评估机构','',$5,'low',$6)`, id, number, system, org, filingID, status)
	}
	if err != nil {
		t.Fatalf("插入正式案件夹具失败: %v", err)
	}
}
func formalSnapshot(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var raw string
	if err := pool.QueryRow(t.Context(), `SELECT COALESCE(jsonb_agg(to_jsonb(c) ORDER BY c.id),'[]'::jsonb)::text FROM business_cases c`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestFormalLinksPostgresBindIdempotentConflictMetadataRevisionAndNoFormalWrites(t *testing.T) {
	h, pool := newPostgresHarness(t)
	h.setActor(linkActor(ownerA, unitA, formalOrgA))
	assistant := newFakeAssistant(t)
	h.service.assistant = assistant.client()
	created := h.create(t, "op-pg-link-create", "真实正式链接", generationContent, generationRV)
	path := formalPath(created.TaskID)
	f1, f2, foreign, space, report := testUUID(), testUUID(), testUUID(), testUUID(), testUUID()
	insertPGFormalCase(t, pool, f1, "filing", "FORMAL-001", "正式系统一", formalOrgA, "draft", "")
	insertPGFormalCase(t, pool, f2, "filing", "FORMAL-002", "正式系统二", formalOrgA, "returned", "")
	insertPGFormalCase(t, pool, foreign, "filing", "FORMAL-003", "外单位系统", "乙大学", "approved", "")
	insertPGFormalCase(t, pool, space, "filing", "FORMAL-004", "尾空格单位系统", formalOrgA+" ", "approved", "")
	insertPGFormalCase(t, pool, report, "report", "REPORT-001", "报告", formalOrgA, "approved", f1)
	note := "用户登记关联注记"
	resp := h.do(http.MethodPost, path, formalBody(t, 0, f1, &note))
	if resp.Code != http.StatusCreated || resp.Header().Get("X-Filing-Link-Created") != "true" {
		t.Fatalf("PG创建链接失败: %d %s", resp.Code, resp.Body.String())
	}
	link := decodeFormalLink(t, resp.Body.Bytes())
	if !uuidRE.MatchString(link.LinkID) || link.TaskID != created.TaskID || link.ObjectIndex != 0 || link.FilingID != f1 || link.SystemName != "正式系统一" || link.OrganizationName != formalOrgA || link.Status != "draft" || link.Note != note || link.CreatedBy != ownerA || link.CreatedAt.IsZero() {
		t.Fatalf("PG链接返回字段错误: %+v", link)
	}
	var storedTask, storedUnit, storedOwner, storedFiling, storedBy, storedNote string
	var storedObject int
	if err := pool.QueryRow(t.Context(), `SELECT task_id::text,unit_id::text,owner_user_id::text,object_index,filing_id::text,note,created_by::text FROM filing_task_formal_links WHERE id=$1`, link.LinkID).Scan(&storedTask, &storedUnit, &storedOwner, &storedObject, &storedFiling, &storedNote, &storedBy); err != nil {
		t.Fatal(err)
	}
	if storedTask != created.TaskID || storedUnit != unitA || storedOwner != ownerA || storedObject != 0 || storedFiling != f1 || storedNote != note || storedBy != ownerA {
		t.Fatalf("PG持久链接归属/字段错误: %s %s %s %d %s %q %s", storedTask, storedUnit, storedOwner, storedObject, storedFiling, storedNote, storedBy)
	}
	otherNote := "绝不能覆盖"
	again := h.do(http.MethodPost, path, formalBody(t, 0, f1, &otherNote))
	if again.Code != http.StatusOK || again.Header().Get("X-Filing-Link-Created") != "false" {
		t.Fatalf("PG幂等重复应200: %d %s", again.Code, again.Body.String())
	}
	dup := decodeFormalLink(t, again.Body.Bytes())
	if dup.LinkID != link.LinkID || dup.Note != note || !dup.CreatedAt.Equal(link.CreatedAt) {
		t.Fatal("PG幂等重复改写了原link")
	}
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 0, f2, nil)), http.StatusConflict, "link_exists")
	if retentionCount(t, pool, `SELECT count(*) FROM filing_task_formal_links WHERE task_id=$1`, created.TaskID) != 1 {
		t.Fatal("PG冲突/幂等后link数量不为1")
	}
	invalidTask := h.create(t, "op-pg-link-invalid-task", "校验非法归属不落链接", generationContent, generationRV)
	for _, filingID := range []string{foreign, space, report, testUUID()} {
		assertCode(t, h.do(http.MethodPost, formalPath(invalidTask.TaskID), formalBody(t, 0, filingID, nil)), http.StatusNotFound, "not_found")
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_task_formal_links WHERE task_id=$1`, created.TaskID) != 1 || retentionCount(t, pool, `SELECT count(*) FROM filing_task_formal_links WHERE task_id=$1`, invalidTask.TaskID) != 0 {
		t.Fatal("PG非法归属/kind/不存在请求写入了链接")
	}
	baseline := formalSnapshot(t, pool)
	list := h.do(http.MethodGet, path, "")
	if list.Code != http.StatusOK {
		t.Fatalf("PG列表失败: %d %s", list.Code, list.Body.String())
	}
	items := decodeFormalLinks(t, list.Body.Bytes())
	if len(items) != 1 || items[0].LinkID != link.LinkID || items[0].SystemName != "正式系统一" || items[0].Status != "draft" {
		t.Fatalf("PG列表当前链接错误: %+v", items)
	}
	for _, forbidden := range []string{"assessmentOrg", "assessment_org", "审核意见", "attachment", "file_key", "content_ciphertext", generationContent} {
		if strings.Contains(list.Body.String(), forbidden) {
			t.Fatalf("PG公开链接泄漏内部信息: %s", forbidden)
		}
	}
	// 只改正式案件当前名称/状态，历史链接仍可用并反映新公开元数据，不删link也不修改正式表版本/时间以外的任何业务内容。
	if _, err := pool.Exec(t.Context(), `UPDATE business_cases SET system_name='正式系统更名',status='approved' WHERE id=$1`, f1); err != nil {
		t.Fatal(err)
	}
	baseline = formalSnapshot(t, pool)
	updated := decodeFormalLinks(t, h.do(http.MethodGet, path, "").Body.Bytes())
	if len(updated) != 1 || updated[0].LinkID != link.LinkID || updated[0].SystemName != "正式系统更名" || updated[0].Status != "approved" || updated[0].Note != note || !updated[0].CreatedAt.Equal(link.CreatedAt) {
		t.Fatalf("PG正式元数据变化后历史link异常: %+v", updated)
	}
	// 任务草稿推进到修订2，link完全不变；重复原filing仍幂等（不校验已改名org，因为历史link身份已绑定）。
	if saved := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/save", saveBody(t, "op-pg-link-save", 1, contentC, "manual", "推进后保留正式链接", generationRV)); saved.Code != http.StatusOK {
		t.Fatalf("PG推进任务失败: %d %s", saved.Code, saved.Body.String())
	}
	after := decodeFormalLinks(t, h.do(http.MethodGet, path, "").Body.Bytes())
	if len(after) != 1 || after[0].LinkID != link.LinkID || after[0].FilingID != f1 || !after[0].CreatedAt.Equal(link.CreatedAt) {
		t.Fatal("PG修订推进改变/删除链接")
	}
	if h.getTask(t, created.TaskID).CurrentRevision != 2 {
		t.Fatal("PG任务修订未推进")
	}
	if formalSnapshot(t, pool) != baseline {
		t.Fatal("PG链接绑定/幂等/冲突/列表/修订推进修改了正式business_cases")
	}
	if assistant.count(http.MethodGet, "/v1/resources") != 0 || assistant.count(http.MethodPost, "/v1/documents/export") != 0 {
		t.Fatal("链接操作不得调用助手/导出")
	}
	_ = assistant
}

func TestFormalLinksPostgresConcurrentIdempotentOwnershipAndArchiveReadOnly(t *testing.T) {
	h, pool := newPostgresHarness(t)
	h.setActor(linkActor(ownerA, unitA, formalOrgA))
	assistant := newFakeAssistant(t)
	h.service.assistant = assistant.client()
	f1, f2 := testUUID(), testUUID()
	insertPGFormalCase(t, pool, f1, "filing", "CONCURRENT-001", "并发正式件", formalOrgA, "approved", "")
	insertPGFormalCase(t, pool, f2, "filing", "CONCURRENT-002", "归档替换件", formalOrgA, "returned", "")
	created := h.create(t, "op-pg-link-concurrent", "真实并发链接", generationContent, generationRV)
	path := formalPath(created.TaskID)
	start := make(chan struct{})
	results := make(chan *httptestResponse, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r := h.do(http.MethodPost, path, formalBody(t, 0, f1, nil))
			results <- &httptestResponse{code: r.Code, body: append([]byte(nil), r.Body.Bytes()...), created: r.Header().Get("X-Filing-Link-Created")}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	codes := []int{}
	linkIDs := []string{}
	for item := range results {
		codes = append(codes, item.code)
		link := decodeFormalLink(t, item.body)
		linkIDs = append(linkIDs, link.LinkID)
		if item.code == http.StatusCreated && item.created != "true" || item.code == http.StatusOK && item.created != "false" {
			t.Fatal("并发created头不符")
		}
	}
	sort.Ints(codes)
	if codes[0] != 200 || codes[1] != 201 || linkIDs[0] != linkIDs[1] {
		t.Fatalf("并发同filing必须恰好一创建一幂等同ID: codes%v ids%v", codes, linkIDs)
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_task_formal_links WHERE task_id=$1`, created.TaskID) != 1 {
		t.Fatal("并发绑定产生重复链接")
	}
	linkID := linkIDs[0]
	baseline := formalSnapshot(t, pool)
	// 跨任务/账号/单位隔离：另一账号或单位不能读写本任务；跨任务使用本任务路径不泄露。
	h.setActor(linkActor(ownerB, unitA, formalOrgA))
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 0, f1, nil)), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, path, ""), http.StatusNotFound, "not_found")
	h.setActor(linkActor(ownerA, unitB, formalOrgA))
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 0, f1, nil)), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, path, ""), http.StatusNotFound, "not_found")
	h.setActor(linkActor(ownerA, unitA, formalOrgA))
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 1, f1, nil)), http.StatusBadRequest, "invalid_input")
	// 归档：已有链接与幂等重复可只读；新/替换绑定409 task_archived；无链接归档任务也不可新绑定。
	if _, err := pool.Exec(t.Context(), `UPDATE filing_tasks SET status='archived',archived_at=clock_timestamp() WHERE id=$1`, created.TaskID); err != nil {
		t.Fatal(err)
	}
	archivedList := decodeFormalLinks(t, h.do(http.MethodGet, path, "").Body.Bytes())
	if len(archivedList) != 1 || archivedList[0].LinkID != linkID {
		t.Fatal("PG归档任务历史链接不可读")
	}
	idem := h.do(http.MethodPost, path, formalBody(t, 0, f1, nil))
	if idem.Code != http.StatusOK || decodeFormalLink(t, idem.Body.Bytes()).LinkID != linkID {
		t.Fatal("PG归档任务同filing幂等读取失败")
	}
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 0, f2, nil)), http.StatusConflict, "task_archived")
	created2 := h.create(t, "op-pg-link-archived-new", "归档后新绑定", generationContent, generationRV)
	if _, err := pool.Exec(t.Context(), `UPDATE filing_tasks SET status='archived',archived_at=clock_timestamp() WHERE id=$1`, created2.TaskID); err != nil {
		t.Fatal(err)
	}
	assertCode(t, h.do(http.MethodPost, formalPath(created2.TaskID), formalBody(t, 0, f1, nil)), http.StatusConflict, "task_archived")
	if retentionCount(t, pool, `SELECT count(*) FROM filing_task_formal_links WHERE task_id=$1`, created2.TaskID) != 0 {
		t.Fatal("PG归档拒绝写入链接")
	}
	if formalSnapshot(t, pool) != baseline {
		t.Fatal("PG并发/越权/归档测试修改了正式案件")
	}
	if assistant.count(http.MethodGet, "/v1/resources") != 0 || assistant.count(http.MethodPost, "/v1/documents/export") != 0 {
		t.Fatal("PG链接并发/归档流程调用了助手")
	}
	_ = assistant
}

type httptestResponse struct {
	code    int
	body    []byte
	created string
}
