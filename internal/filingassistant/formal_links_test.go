package filingassistant

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"grade-business/internal/access"
)

const formalOrgA = "甲大学"

func linkActor(owner, unit, subject string) access.Principal {
	return access.Principal{ID: owner, Role: access.Operator, SubjectID: unit, Subject: subject}
}
func formalPath(taskID string) string {
	return "/api/operator/filing-assistant/tasks/" + taskID + "/formal-links"
}
func formalBody(t *testing.T, index int, filingID string, note *string) string {
	t.Helper()
	payload := map[string]any{"objectIndex": index, "filingId": filingID}
	if note != nil {
		payload["note"] = *note
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
func decodeFormalLink(t *testing.T, raw []byte) formalLink {
	t.Helper()
	var link formalLink
	if err := json.Unmarshal(raw, &link); err != nil {
		t.Fatal(err)
	}
	return link
}
func decodeFormalLinks(t *testing.T, raw []byte) []formalLink {
	t.Helper()
	var page formalLinkPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	if page.Items == nil {
		t.Fatal("items必须为非null数组")
	}
	return page.Items
}

func seedMemoryFormal(h *testHarness) {
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	h.store.formalFilings["f1111111-1111-4111-8111-111111111111"] = memoryFormalFiling{ID: "f1111111-1111-4111-8111-111111111111", Kind: "filing", SystemName: "教务系统正式件", OrganizationName: formalOrgA, Status: "draft"}
	h.store.formalFilings["f2222222-2222-4222-8222-222222222222"] = memoryFormalFiling{ID: "f2222222-2222-4222-8222-222222222222", Kind: "filing", SystemName: "教务系统第二正式件", OrganizationName: formalOrgA, Status: "returned"}
	h.store.formalFilings["f3333333-3333-4333-8333-333333333333"] = memoryFormalFiling{ID: "f3333333-3333-4333-8333-333333333333", Kind: "filing", SystemName: "外单位正式件", OrganizationName: "乙大学", Status: "approved"}
	h.store.formalFilings["f4444444-4444-4444-8444-444444444444"] = memoryFormalFiling{ID: "f4444444-4444-4444-8444-444444444444", Kind: "report", SystemName: "报告不是办件", OrganizationName: formalOrgA, Status: "approved"}
	h.store.formalFilings["f5555555-5555-4555-8555-555555555555"] = memoryFormalFiling{ID: "f5555555-5555-4555-8555-555555555555", Kind: "filing", SystemName: "同单位另一系统", OrganizationName: formalOrgA, Status: "approved"}
}

func TestFormalLinksMemoryBindIdempotentConflictListAndMetadata(t *testing.T) {
	h := newTestHarness(t)
	seedMemoryFormal(h)
	h.setActor(linkActor(ownerA, unitA, formalOrgA))
	created := h.create(t, "op-link-memory-create", "关联测试", generationContent, generationRV)
	path := formalPath(created.TaskID)
	note := "用户注记：用于内部核对关联"
	createdResp := h.do(http.MethodPost, path, formalBody(t, 0, "f1111111-1111-4111-8111-111111111111", &note))
	if createdResp.Code != http.StatusCreated || createdResp.Header().Get("X-Filing-Link-Created") != "true" {
		t.Fatalf("创建链接失败: %d %s", createdResp.Code, createdResp.Body.String())
	}
	link := decodeFormalLink(t, createdResp.Body.Bytes())
	if !uuidRE.MatchString(link.LinkID) || link.TaskID != created.TaskID || link.ObjectIndex != 0 || link.FilingID != "f1111111-1111-4111-8111-111111111111" || link.SystemName != "教务系统正式件" || link.OrganizationName != formalOrgA || link.Status != "draft" || link.Note != note || link.CreatedBy != ownerA || link.CreatedAt.IsZero() {
		t.Fatalf("链接字段错误: %+v", link)
	}
	otherNote := "再次提交不同注记不得更新"
	again := h.do(http.MethodPost, path, formalBody(t, 0, "f1111111-1111-4111-8111-111111111111", &otherNote))
	if again.Code != http.StatusOK || again.Header().Get("X-Filing-Link-Created") != "false" {
		t.Fatalf("幂等重复应200原link: %d %s", again.Code, again.Body.String())
	}
	same := decodeFormalLink(t, again.Body.Bytes())
	if same.LinkID != link.LinkID || same.Note != note || !same.CreatedAt.Equal(link.CreatedAt) {
		t.Fatal("幂等重复改写了原link/note/时间")
	}
	conflict := h.do(http.MethodPost, path, formalBody(t, 0, "f2222222-2222-4222-8222-222222222222", nil))
	assertCode(t, conflict, http.StatusConflict, "link_exists")
	if len(decodeFormalLinks(t, h.do(http.MethodGet, path, "").Body.Bytes())) != 1 {
		t.Fatal("冲突不得静默覆盖或新增链接")
	}
	second := h.do(http.MethodPost, path, formalBody(t, 0, "f2222222-2222-4222-8222-222222222222", nil))
	_ = second // 同一对象仍冲突
	// 以不同任务验证另一filing可独立绑定，列表仅返回本任务。
	created2 := h.create(t, "op-link-memory-second", "另一任务", generationContent, generationRV)
	p2 := formalPath(created2.TaskID)
	resp2 := h.do(http.MethodPost, p2, formalBody(t, 0, "f2222222-2222-4222-8222-222222222222", nil))
	if resp2.Code != http.StatusCreated {
		t.Fatalf("不同任务应可绑定第二正式件: %d %s", resp2.Code, resp2.Body.String())
	}
	listResp := h.do(http.MethodGet, path, "")
	if listResp.Code != http.StatusOK || listResp.Header().Get("Cache-Control") != "no-store" || listResp.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("列表响应/安全头错误")
	}
	items := decodeFormalLinks(t, listResp.Body.Bytes())
	if len(items) != 1 || items[0].LinkID != link.LinkID {
		t.Fatal("列表未返回当前任务原链接")
	}
	raw := listResp.Body.String()
	for _, forbidden := range []string{"assessment_org", "assessmentOrg", "审核意见", "attachment", "file_key", "filing_form", "draftContent", "content_ciphertext", generationContent} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("公开链接列表泄漏内部字段/正文: %s", forbidden)
		}
	}
	// 正式元数据变化实时反映，但不删历史link、不改ID/注记/创建者/时间。
	h.store.mu.Lock()
	fixture := h.store.formalFilings[link.FilingID]
	fixture.SystemName = "正式系统改名"
	fixture.Status = "approved"
	h.store.formalFilings[link.FilingID] = fixture
	beforeFormal := len(h.store.formalFilings)
	h.store.mu.Unlock()
	updated := decodeFormalLinks(t, h.do(http.MethodGet, path, "").Body.Bytes())
	if len(updated) != 1 || updated[0].LinkID != link.LinkID || updated[0].SystemName != "正式系统改名" || updated[0].Status != "approved" || updated[0].Note != note || !updated[0].CreatedAt.Equal(link.CreatedAt) {
		t.Fatalf("正式元数据变化后历史链接不符: %+v", updated)
	}
	if len(h.store.formalFilings) != beforeFormal {
		t.Fatal("链接读取不得改正式案件集合")
	}
	// 保存推进草稿修订后链接完全不变，任务内容/修订可变化。
	saved := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+created.TaskID+"/save", saveBody(t, "op-link-memory-save", 1, contentC, "manual", "推进后链接不变", generationRV))
	if saved.Code != http.StatusOK {
		t.Fatalf("推进失败: %d %s", saved.Code, saved.Body.String())
	}
	afterSave := decodeFormalLinks(t, h.do(http.MethodGet, path, "").Body.Bytes())
	if len(afterSave) != 1 || afterSave[0].LinkID != link.LinkID || afterSave[0].FilingID != link.FilingID || !afterSave[0].CreatedAt.Equal(link.CreatedAt) {
		t.Fatal("修订推进改变了关联")
	}
	if h.getTask(t, created.TaskID).CurrentRevision != 2 {
		t.Fatal("任务修订未推进")
	}
}

func TestFormalLinksMemoryOwnershipValidationArchiveAndReadOnly(t *testing.T) {
	h := newTestHarness(t)
	seedMemoryFormal(h)
	h.setActor(linkActor(ownerA, unitA, formalOrgA))
	created := h.create(t, "op-link-memory-validation", "校验测试", generationContent, generationRV)
	path := formalPath(created.TaskID)
	good := "f1111111-1111-4111-8111-111111111111"
	bad := []string{`{"objectIndex":0}`, `{"filingId":"` + good + `"}`, `{"objectIndex":0,"filingId":"` + good + `","extra":1}`, `{"objectIndex":-1,"filingId":"` + good + `"}`, `{"objectIndex":1.0,"filingId":"` + good + `"}`, `{"objectIndex":"0","filingId":"` + good + `"}`, `{"objectIndex":1000001,"filingId":"` + good + `"}`, `{"objectIndex":0,"filingId":"bad"}`, `{"objectIndex":0,"filingId":"` + good + `","note":123}`, `{"objectIndex":0,"filingId":"` + good + `","note":"` + strings.Repeat("注", 201) + `"}`, `{"objectIndex":0,"filingId":"` + good + `","note":"bad\nline"}`, `[]`, `not-json`}
	for _, body := range bad {
		resp := h.do(http.MethodPost, path, body)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("非法body应400 %s => %d %s", body, resp.Code, resp.Body.String())
		}
		assertCode(t, resp, http.StatusBadRequest, "invalid_input")
	}
	assertCode(t, h.do(http.MethodPost, path+"?x=1", formalBody(t, 0, good, nil)), http.StatusBadRequest, "invalid_input")
	assertCode(t, h.do(http.MethodGet, path+"?x=1", ""), http.StatusBadRequest, "invalid_input")
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 99, good, nil)), http.StatusBadRequest, "invalid_input")
	// 外单位、错误kind、不存在统一404，绝不落link。
	for _, filingID := range []string{"f3333333-3333-4333-8333-333333333333", "f4444444-4444-4444-8444-444444444444", testUUID()} {
		assertCode(t, h.do(http.MethodPost, path, formalBody(t, 0, filingID, nil)), http.StatusNotFound, "not_found")
	}
	if len(decodeFormalLinks(t, h.do(http.MethodGet, path, "").Body.Bytes())) != 0 {
		t.Fatal("被拒绑定写入链接")
	}
	// 跨账号/跨单位不可读写任务；匿名401、非运营者403；缺可信Subject名称403。
	h.setActor(linkActor(ownerB, unitA, formalOrgA))
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 0, good, nil)), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, path, ""), http.StatusNotFound, "not_found")
	h.setActor(linkActor(ownerA, unitB, formalOrgA))
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 0, good, nil)), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, path, ""), http.StatusNotFound, "not_found")
	h.setActor(linkActor(ownerA, unitA, ""))
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 0, good, nil)), http.StatusForbidden, "permission_denied")
	h.setAnonymous()
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 0, good, nil)), http.StatusUnauthorized, "authentication_required")
	assertCode(t, h.do(http.MethodGet, path, ""), http.StatusUnauthorized, "authentication_required")
	h.setActor(access.Principal{ID: ownerA, Role: access.Regulator, SubjectID: unitA, Subject: formalOrgA})
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 0, good, nil)), http.StatusForbidden, "permission_denied")
	h.setActor(linkActor(ownerA, unitA, formalOrgA))
	assertCode(t, h.do(http.MethodGet, "/api/operator/filing-assistant/tasks/not-a-uuid/formal-links", ""), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodGet, formalPath(testUUID()), ""), http.StatusNotFound, "not_found")
	// 归档任务：已有链接只读可GET，重复同filing幂等不写；新绑定/替换409 task_archived。
	bind := h.do(http.MethodPost, path, formalBody(t, 0, good, nil))
	if bind.Code != http.StatusCreated {
		t.Fatal("归档前绑定失败")
	}
	orig := decodeFormalLink(t, bind.Body.Bytes())
	archivedAt := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	h.store.mu.Lock()
	archiveMemoryTask(h.store.tasks[created.TaskID], archivedAt)
	h.store.mu.Unlock()
	got := decodeFormalLinks(t, h.do(http.MethodGet, path, "").Body.Bytes())
	if len(got) != 1 || got[0].LinkID != orig.LinkID {
		t.Fatal("归档任务历史链接应可读")
	}
	idem := h.do(http.MethodPost, path, formalBody(t, 0, good, nil))
	if idem.Code != http.StatusOK || decodeFormalLink(t, idem.Body.Bytes()).LinkID != orig.LinkID {
		t.Fatal("归档任务幂等重复原链接应只读成功")
	}
	assertCode(t, h.do(http.MethodPost, path, formalBody(t, 0, "f2222222-2222-4222-8222-222222222222", nil)), http.StatusConflict, "task_archived")
	created2 := h.create(t, "op-link-memory-archived-new", "归档新绑定", generationContent, generationRV)
	h.store.mu.Lock()
	archiveMemoryTask(h.store.tasks[created2.TaskID], archivedAt)
	h.store.mu.Unlock()
	assertCode(t, h.do(http.MethodPost, formalPath(created2.TaskID), formalBody(t, 0, good, nil)), http.StatusConflict, "task_archived")
	if len(decodeFormalLinks(t, h.do(http.MethodGet, path, "").Body.Bytes())) != 1 {
		t.Fatal("归档拒绝/幂等读取改动了关联")
	}
}
