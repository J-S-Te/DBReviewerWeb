package filingassistant

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestStorageQuotasPostgresTasksAndConcurrentCreate(t *testing.T) {
	h, pool := newPostgresHarness(t)
	base := "/api/operator/filing-assistant/tasks"
	firstBody := createBody(t, "op-pg-task-quota-0", "配额任务0", generationContent, generationRV)
	first := h.do(http.MethodPost, base, firstBody)
	if first.Code != http.StatusCreated {
		t.Fatalf("准备配额任务失败: %d %s", first.Code, first.Body.String())
	}
	for index := 1; index < maxTasksPerOwner-1; index++ {
		response := h.do(http.MethodPost, base, createBody(t, fmt.Sprintf("op-pg-task-quota-%d", index), fmt.Sprintf("配额任务%d", index), generationContent, generationRV))
		if response.Code != http.StatusCreated {
			t.Fatalf("第%d个任务未达到边界前即被拒绝: %d %s", index+1, response.Code, response.Body.String())
		}
	}
	// 已有99个；两个不同操作并发创建，必须只放行一个并达到100。
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	payloads := []string{
		createBody(t, "op-pg-task-quota-race-a", "并发配额甲", generationContent, generationRV),
		createBody(t, "op-pg-task-quota-race-b", "并发配额乙", contentB, generationRV),
	}
	var wait sync.WaitGroup
	for _, payload := range payloads {
		wait.Add(1)
		go func(body string) {
			defer wait.Done()
			<-start
			responses <- h.do(http.MethodPost, base, body)
		}(payload)
	}
	close(start)
	wait.Wait()
	close(responses)
	successes, rejected := 0, 0
	var successfulBody string
	var successfulReceipt Receipt
	for response := range responses {
		if response.Code == http.StatusCreated {
			successes++
			if err := json.Unmarshal(response.Body.Bytes(), &successfulReceipt); err != nil {
				t.Fatal(err)
			}
			for _, candidate := range payloads {
				if strings.Contains(candidate, "并发配额甲") && successfulReceipt.TaskID != "" {
					var probe Receipt
					// 用后续重放确定胜出负载，不依赖 map 遍历或调度顺序。
					for _, body := range payloads {
						replay := h.do(http.MethodPost, base, body)
						if replay.Code == http.StatusCreated {
							_ = json.Unmarshal(replay.Body.Bytes(), &probe)
							if probe == successfulReceipt {
								successfulBody = body
							}
						}
					}
				}
			}
			continue
		}
		rejected++
		assertQuotaResponse(t, response, quotaDimensionTasks, maxTasksPerOwner)
	}
	if successes != 1 || rejected != 1 || successfulBody == "" {
		t.Fatalf("并发边界应恰一成功一配额拒绝: 成功%d 拒绝%d body=%q", successes, rejected, successfulBody)
	}
	var count int64
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_tasks WHERE unit_id=$1 AND owner_user_id=$2`, unitA, ownerA).Scan(&count); err != nil || count != maxTasksPerOwner {
		t.Fatalf("并发创建后任务数必须恰为100: %d %v", count, err)
	}
	// 配额满时幂等创建重放仍返回原回执；同号异请求仍是操作冲突，不消耗新操作号。
	replay := h.do(http.MethodPost, base, successfulBody)
	if replay.Code != http.StatusCreated {
		t.Fatalf("满额时创建重放被误拒: %d %s", replay.Code, replay.Body.String())
	}
	var replayReceipt Receipt
	_ = json.Unmarshal(replay.Body.Bytes(), &replayReceipt)
	if replayReceipt != successfulReceipt {
		t.Fatalf("满额创建重放回执不同: %+v / %+v", replayReceipt, successfulReceipt)
	}
	winnerOp := "op-pg-task-quota-race-a"
	if successfulBody == payloads[1] {
		winnerOp = "op-pg-task-quota-race-b"
	}
	assertCode(t, h.do(http.MethodPost, base, createBody(t, winnerOp, "篡改重放标题", generationContent, generationRV)), http.StatusConflict, "operation_conflict")
	overflow := h.do(http.MethodPost, base, createBody(t, "op-pg-task-quota-overflow", "超限", generationContent, generationRV))
	assertQuotaResponse(t, overflow, quotaDimensionTasks, maxTasksPerOwner)
	var overflowRequests int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_requests WHERE unit_id=$1 AND operator_id=$2 AND operation_id=$3`, unitA, ownerA, "op-pg-task-quota-overflow").Scan(&overflowRequests); err != nil || overflowRequests != 0 {
		t.Fatalf("被配额拒绝的创建不应留下操作号或回执: %d %v", overflowRequests, err)
	}
	// 跨账号、跨单位独立；已有任务保存、读取不消耗任务数量配额。
	h.setActor(accessPrincipal(ownerB, unitA))
	otherOwner := h.create(t, "op-pg-task-quota-owner-b", "另一账号", generationContent, generationRV)
	h.setActor(accessPrincipal(ownerA, unitB))
	h.create(t, "op-pg-task-quota-unit-b", "另一单位", generationContent, generationRV)
	h.setActor(accessPrincipal(ownerA, unitA))
	if list := h.do(http.MethodGet, base+"?limit=100", ""); list.Code != http.StatusOK {
		t.Fatalf("配额满时读取任务列表不应被拒: %d %s", list.Code, list.Body.String())
	}
	var firstReceipt Receipt
	_ = json.Unmarshal(first.Body.Bytes(), &firstReceipt)
	if saved := h.do(http.MethodPost, base+"/"+firstReceipt.TaskID+"/save", saveBody(t, "op-pg-task-quota-existing-save", 1, contentB, "manual", "已有任务保存", generationRV)); saved.Code != http.StatusOK {
		t.Fatalf("已有任务保存被任务数配额误拒: %d %s", saved.Code, saved.Body.String())
	}
	var otherOwnerCount int64
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_tasks WHERE unit_id=$1 AND owner_user_id=$2`, unitA, ownerB).Scan(&otherOwnerCount); err != nil || otherOwnerCount != 1 || otherOwner.TaskID == "" {
		t.Fatal("另一账号任务配额应独立")
	}
}

func seedRevisionsTo(t *testing.T, pool *pgxpool.Pool, taskID string, to int64) {
	t.Helper()
	if to < 1 || to > maxRevisionsPerTask {
		t.Fatalf("非法种子修订目标 %d", to)
	}
	var contentText string
	var digest []byte
	var unitID, ownerID string
	if err := pool.QueryRow(t.Context(), `SELECT r.content::text, r.content_digest, t.unit_id::text, t.owner_user_id::text
		FROM filing_tasks t JOIN filing_task_revisions r ON r.task_id=t.id AND r.revision=1 WHERE t.id=$1`, taskID).Scan(&contentText, &digest, &unitID, &ownerID); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	for revision := int64(2); revision <= to; revision++ {
		if _, err := tx.Exec(t.Context(), `INSERT INTO filing_task_revisions
			(task_id, revision, parent_revision, actor, source, change_summary, content, content_digest, unit_id, owner_user_id)
			VALUES($1,$2,$3,$4,'manual','配额边界测试种子',$5::jsonb,$6,$7,$8)`,
			taskID, revision, revision-1, ownerID, contentText, digest, unitID, ownerID); err != nil {
			t.Fatalf("写入种子修订%d失败: %v", revision, err)
		}
	}
	if _, err := tx.Exec(t.Context(), `UPDATE filing_tasks SET current_revision=$2, updated_at=clock_timestamp() WHERE id=$1`, taskID, to); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestStorageQuotasPostgresRevisionsAcrossMutations(t *testing.T) {
	h, pool := newPostgresHarness(t)
	created := h.create(t, "op-pg-rev-quota-create", "修订配额", generationContent, generationRV)
	seedRevisionsTo(t, pool, created.TaskID, maxRevisionsPerTask-1)
	base := "/api/operator/filing-assistant/tasks/" + created.TaskID
	content300 := strings.Replace(generationContent, "教务系统", "教务系统第三百版", 1)
	save300Body := saveBody(t, "op-pg-rev-quota-save300", 299, content300, "manual", "第三百版", generationRV)
	saved := h.do(http.MethodPost, base+"/save", save300Body)
	if saved.Code != http.StatusOK {
		t.Fatalf("第300个修订应允许: %d %s", saved.Code, saved.Body.String())
	}
	var receipt Receipt
	_ = json.Unmarshal(saved.Body.Bytes(), &receipt)
	if receipt.Revision != maxRevisionsPerTask {
		t.Fatalf("边界保存回执错误: %+v", receipt)
	}
	// 实际新增第301版被拒且不写入请求/审计/修订。
	overflowBody := saveBody(t, "op-pg-rev-quota-overflow", 300, strings.Replace(generationContent, "教务系统", "教务系统第三百零一版", 1), "manual", "超限", generationRV)
	assertQuotaResponse(t, h.do(http.MethodPost, base+"/save", overflowBody), quotaDimensionRevisions, maxRevisionsPerTask)
	var count, current int64
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID).Scan(&count); err != nil || count != maxRevisionsPerTask {
		t.Fatalf("超限保存写了修订: %d %v", count, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT current_revision FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&current); err != nil || current != maxRevisionsPerTask {
		t.Fatalf("超限保存推进了当前修订: %d %v", current, err)
	}
	var overflowRequests int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_requests WHERE operator_id=$1 AND operation_id=$2`, ownerA, "op-pg-rev-quota-overflow").Scan(&overflowRequests); err != nil || overflowRequests != 0 {
		t.Fatalf("超限保存不得占用操作号: %d %v", overflowRequests, err)
	}
	// 幂等重放与无变化保存不新增修订，均不得被修订配额误拒。
	replay := h.do(http.MethodPost, base+"/save", save300Body)
	if replay.Code != http.StatusOK || replay.Body.String() != saved.Body.String() {
		t.Fatalf("满额时保存重放被误拒: %d %s", replay.Code, replay.Body.String())
	}
	noop := h.do(http.MethodPost, base+"/save", saveBody(t, "op-pg-rev-quota-noop", 300, content300, "manual", "没有修改", generationRV))
	if noop.Code != http.StatusOK {
		t.Fatalf("满额时无变化保存被误拒: %d %s", noop.Code, noop.Body.String())
	}
	_ = json.Unmarshal(noop.Body.Bytes(), &receipt)
	if receipt.Revision != maxRevisionsPerTask {
		t.Fatalf("无变化保存应回执当前300: %+v", receipt)
	}
	var noopRequests int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_requests WHERE operation_id=$1 AND action='save' AND result_revision=300`, "op-pg-rev-quota-noop").Scan(&noopRequests); err != nil || noopRequests != 1 {
		t.Fatalf("无变化保存应保留自己的幂等回执: %d %v", noopRequests, err)
	}
	// 恢复、导入采纳在满额时拒绝，均不得写修订、批次或请求。
	assertQuotaResponse(t, h.do(http.MethodPost, base+"/restore", restoreBody(t, "op-pg-rev-quota-restore", 300, 1)), quotaDimensionRevisions, maxRevisionsPerTask)
	reviewer := newFakeReviewer(t)
	assistant := newFakeAssistant(t)
	assistant.rawProposal = importTestProposals(t, generationRV)
	h.service.reviewer = reviewer.client()
	h.service.assistant = assistant.client()
	imported := mustImportView(t, uploadImport(t, h, created.TaskID, importRequestJSON(300, "filing_form", nil), "at-limit.docx", testDOCX(t, "limit-import")))
	assertQuotaResponse(t, postImportAction(t, h, created.TaskID, imported.ImportID, "apply", applyRequestBody(t, 300, "op-pg-rev-quota-apply", "p-data-name", 0)), quotaDimensionRevisions, maxRevisionsPerTask)
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_revisions WHERE task_id=$1`, created.TaskID).Scan(&count); err != nil || count != maxRevisionsPerTask {
		t.Fatalf("超限恢复或采纳写了修订: %d %v", count, err)
	}
	var applications, restoreRequests int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_import_applications WHERE task_id=$1`, created.TaskID).Scan(&applications); err != nil || applications != 0 {
		t.Fatal("满额采纳不得留下批次")
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_requests WHERE operator_id=$1 AND operation_id IN ('op-pg-rev-quota-restore','op-pg-rev-quota-apply')`, ownerA).Scan(&restoreRequests); err != nil || restoreRequests != 0 {
		t.Fatal("满额恢复或采纳不得占用操作号")
	}
	// 另一任务在299处允许采纳产生第300版，但第300版上的撤销要生成第301版，必须被拒。
	second := h.create(t, "op-pg-rev-quota-create-2", "撤销配额", generationContent, generationRV)
	seedRevisionsTo(t, pool, second.TaskID, maxRevisionsPerTask-1)
	secondImport := mustImportView(t, uploadImport(t, h, second.TaskID, importRequestJSON(299, "filing_form", nil), "undo-limit.docx", testDOCX(t, "undo-limit")))
	applyBoundary := postImportAction(t, h, second.TaskID, secondImport.ImportID, "apply", applyRequestBody(t, 299, "op-pg-rev-quota-apply300", "p-data-name", 0))
	if applyBoundary.Code != http.StatusOK {
		t.Fatalf("第300版采纳应允许: %d %s", applyBoundary.Code, applyBoundary.Body.String())
	}
	assertQuotaResponse(t, postImportAction(t, h, second.TaskID, secondImport.ImportID, "undo", mustEncode(t, map[string]any{"expectedRevision": 300, "operationId": "op-pg-rev-quota-undo-overflow"})), quotaDimensionRevisions, maxRevisionsPerTask)
	var undoneIsNull bool
	if err := pool.QueryRow(t.Context(), `SELECT undone_at IS NULL FROM filing_task_import_applications WHERE import_id=$1`, secondImport.ImportID).Scan(&undoneIsNull); err != nil || !undoneIsNull {
		t.Fatalf("满额撤销不得将批次标成已撤销: null=%v err=%v", undoneIsNull, err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT current_revision FROM filing_tasks WHERE id=$1`, second.TaskID).Scan(&current); err != nil || current != maxRevisionsPerTask {
		t.Fatalf("满额撤销推进了任务修订: %d %v", current, err)
	}
}

func seedLargeImport(t *testing.T, pool *pgxpool.Pool, taskID string, original []byte) {
	t.Helper()
	digest := sha256.Sum256(original)
	if _, err := pool.Exec(t.Context(), `INSERT INTO filing_task_imports
		(task_id, unit_id, owner_user_id, revision, object_index, material_kind, file_name, file_digest, original_bytes,
		 extraction_status, extraction, proposal, counts, resource_version, guide_version, mapping_version, reviewer_revision)
		VALUES($1,$2,$3,1,0,'filing_form','quota-seed.docx',$4,$5,'extracted','{}'::jsonb,'{}'::jsonb,'{}'::jsonb,$6,'quota-guide','quota-map','quota-rev')`,
		taskID, unitA, ownerA, digest[:], original, generationRV); err != nil {
		t.Fatalf("写入配额种子导入失败: %v", err)
	}
}

func TestStorageQuotasPostgresImportsCountConcurrencyAndBytes(t *testing.T) {
	h, pool := newPostgresHarness(t)
	reviewer := newFakeReviewer(t)
	assistant := newFakeAssistant(t)
	assistant.rawProposal = importTestProposals(t, generationRV)
	h.service.reviewer = reviewer.client()
	h.service.assistant = assistant.client()
	created := h.create(t, "op-pg-import-quota-create", "导入配额", generationContent, generationRV)
	original := testDOCX(t, "quota-small")
	for index := 0; index < maxImportsPerTask-1; index++ {
		view := mustImportView(t, uploadImport(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), fmt.Sprintf("quota-%d.docx", index), original))
		if view.ImportID == "" {
			t.Fatal("准备导入未返回编号")
		}
	}
	// 已有29个导入：两个并发上传都可通过早期门禁，但任务行锁下只允许一个归档为第30个。
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	var wait sync.WaitGroup
	for _, name := range []string{"concurrent-a.docx", "concurrent-b.docx"} {
		wait.Add(1)
		go func(fileName string) {
			defer wait.Done()
			<-start
			responses <- uploadImport(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), fileName, original)
		}(name)
	}
	close(start)
	wait.Wait()
	close(responses)
	successes, rejected := 0, 0
	for response := range responses {
		if response.Code == http.StatusCreated {
			successes++
		} else {
			rejected++
			assertQuotaResponse(t, response, quotaDimensionImports, maxImportsPerTask)
		}
	}
	if successes != 1 || rejected != 1 {
		t.Fatalf("并发第30个导入应只成功一个: %d/%d", successes, rejected)
	}
	var count int64
	var totalBytes int64
	if err := pool.QueryRow(t.Context(), `SELECT count(*), COALESCE(sum(octet_length(original_bytes)),0)::bigint FROM filing_task_imports WHERE task_id=$1`, created.TaskID).Scan(&count, &totalBytes); err != nil || count != maxImportsPerTask || totalBytes != int64(maxImportsPerTask)*int64(len(original)) {
		t.Fatalf("第30个导入后应恰有30行且总字节准确: count=%d bytes=%d %v", count, totalBytes, err)
	}
	// 已满时再次上传必须由上传前门禁直接拒绝，不调用审核/助手，也不留孤儿行。
	reviewerCalls := reviewer.count()
	proposalCalls := len(assistant.recorded(http.MethodPost, "/v1/documents/extraction-proposals"))
	assertQuotaResponse(t, uploadImport(t, h, created.TaskID, importRequestJSON(1, "filing_form", nil), "over-count.docx", original), quotaDimensionImports, maxImportsPerTask)
	if reviewer.count() != reviewerCalls || len(assistant.recorded(http.MethodPost, "/v1/documents/extraction-proposals")) != proposalCalls {
		t.Fatal("导入次数已满应在调用提供方前拒绝")
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_imports WHERE task_id=$1`, created.TaskID).Scan(&count); err != nil || count != maxImportsPerTask {
		t.Fatalf("被拒导入留下孤儿行: %d %v", count, err)
	}
	// 另一任务独立；累计容量测试使用新任务和真实 bytea 归档列。
	second := h.create(t, "op-pg-import-quota-create-2", "原件容量配额", generationContent, generationRV)
	independent := mustImportView(t, uploadImport(t, h, second.TaskID, importRequestJSON(1, "filing_form", nil), "independent.docx", original))
	if independent.TaskID != second.TaskID {
		t.Fatal("另一任务的导入配额应独立")
	}
	third := h.create(t, "op-pg-import-quota-create-3", "原件容量边界", generationContent, generationRV)
	block := make([]byte, maxOriginalDocumentBytes)
	for range 9 {
		seedLargeImport(t, pool, third.TaskID, block)
	}
	remaining := int64(maxImportBytesPerTask) - 9*int64(maxOriginalDocumentBytes) - int64(len(original))
	if remaining <= 0 || remaining > maxOriginalDocumentBytes {
		t.Fatalf("测试种子剩余容量计算无效: %d", remaining)
	}
	seedLargeImport(t, pool, third.TaskID, block[:remaining])
	if err := pool.QueryRow(t.Context(), `SELECT count(*), COALESCE(sum(octet_length(original_bytes)),0)::bigint FROM filing_task_imports WHERE task_id=$1`, third.TaskID).Scan(&count, &totalBytes); err != nil || count != 10 || totalBytes != int64(maxImportBytesPerTask)-int64(len(original)) {
		t.Fatalf("容量边界种子不符: count=%d bytes=%d %v", count, totalBytes, err)
	}
	beforeReviewer := reviewer.count()
	allowed := uploadImport(t, h, third.TaskID, importRequestJSON(1, "filing_form", nil), "fills-to-limit.docx", original)
	mustImportView(t, allowed)
	if reviewer.count() != beforeReviewer+1 {
		t.Fatal("未超限的第11个导入应正常进入审核")
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*), COALESCE(sum(octet_length(original_bytes)),0)::bigint FROM filing_task_imports WHERE task_id=$1`, third.TaskID).Scan(&count, &totalBytes); err != nil || count != 11 || totalBytes != int64(maxImportBytesPerTask) {
		t.Fatalf("第11个导入后应恰等于200MiB: count=%d bytes=%d %v", count, totalBytes, err)
	}
	beforeReviewer = reviewer.count()
	assertQuotaResponse(t, uploadImport(t, h, third.TaskID, importRequestJSON(1, "filing_form", nil), "over-byte.docx", original), quotaDimensionImportBytes, maxImportBytesPerTask)
	if reviewer.count() != beforeReviewer {
		t.Fatal("累计原件容量已满时应在调用提供方前拒绝")
	}
	var thirdCount int64
	var thirdBytes int64
	if err := pool.QueryRow(t.Context(), `SELECT count(*), COALESCE(sum(octet_length(original_bytes)),0)::bigint FROM filing_task_imports WHERE task_id=$1`, third.TaskID).Scan(&thirdCount, &thirdBytes); err != nil || thirdCount != 11 || thirdBytes != int64(maxImportBytesPerTask) {
		t.Fatalf("拒绝后不应留下文件行或改变累计容量: %d %d %v", thirdCount, thirdBytes, err)
	}
	// 直接绕过早期门禁调用权威 createImport：事务内锁后仍拒绝，且不留行。
	cmd := createImportCommand{TaskID: third.TaskID, Revision: 1, ObjectIndex: 0, MaterialKind: "filing_form", FileName: "authoritative.docx",
		FileDigest: sha256.Sum256(original), OriginalBytes: original, ExtractionStatus: "extracted", ResourceVersion: generationRV,
		GuideVersion: "2026.2", MappingVersion: "2026.12.1", Extraction: []byte(`{}`), Proposal: []byte(`{}`), Counts: []byte(`{}`)}
	_, err := h.service.store.createImport(t.Context(), unitA, ownerA, cmd)
	var exceeded *quotaExceeded
	if !errors.As(err, &exceeded) || exceeded.Dimension != quotaDimensionImportBytes || exceeded.Limit != maxImportBytesPerTask {
		t.Fatalf("权威导入事务必须拒绝超限，实际 %v", err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM filing_task_imports WHERE task_id=$1`, third.TaskID).Scan(&thirdCount); err != nil || thirdCount != 11 {
		t.Fatalf("权威拒绝后不应留下导入行: %d %v", thirdCount, err)
	}
}
