package filingassistant

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
)

var (
	refreshLatestRV = "rv1-" + strings.Repeat("d", 64)
	refreshNextRV   = "rv1-" + strings.Repeat("c", 64)
)

func refreshResourcePath(taskID string) string {
	return "/api/operator/filing-assistant/tasks/" + taskID + "/refresh-resource-version"
}

func refreshBody(t *testing.T, expected int64, operationID string) string {
	t.Helper()
	return mustEncode(t, map[string]any{"expectedRevision": expected, "operationId": operationID})
}

func decodeRefreshResponse(t *testing.T, code int, raw []byte, want resourceRefreshResult) {
	t.Helper()
	if code != http.StatusOK {
		t.Fatalf("刷新资源版本期望200，实际%d: %s", code, raw)
	}
	var got resourceRefreshResult
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("刷新响应不符: got %+v want %+v", got, want)
	}
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil || len(rawMap) != 5 {
		t.Fatalf("刷新回执必须恰5字段: %s", raw)
	}
	for _, key := range []string{"taskId", "revision", "previousResourceVersion", "resourceVersion", "changed"} {
		if _, ok := rawMap[key]; !ok {
			t.Fatalf("刷新回执缺%s: %s", key, raw)
		}
	}
}

func TestRefreshResourceVersionSuccessNoChangeIdempotencyAndContentPreserved(t *testing.T) {
	h := newTestHarness(t)
	fake := newFakeAssistant(t)
	h.service.assistant = fake.client()
	// 旧任务固定旧版本；助手当前发布刷新版本。
	created := h.create(t, "op-refresh-create", "刷新任务", factRichContent(t), generationRVOld)
	before := h.getTask(t, created.TaskID)
	base := refreshResourcePath(created.TaskID)
	fake.currentRV = refreshLatestRV
	requestBody := refreshBody(t, 1, "op-refresh-v1")
	response := h.do(http.MethodPost, base, requestBody)
	want := resourceRefreshResult{TaskID: created.TaskID, Revision: 2, PreviousResourceVersion: generationRVOld, ResourceVersion: refreshLatestRV, Changed: true}
	decodeRefreshResponse(t, response.Code, response.Body.Bytes(), want)
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("刷新响应应禁止缓存/嗅探")
	}
	after := h.getTask(t, created.TaskID)
	if after.CurrentRevision != 2 || after.ResourceVersion != refreshLatestRV || after.ContentDigest != before.ContentDigest || !reflect.DeepEqual(before.Content, after.Content) {
		t.Fatalf("刷新必须只绑定新版本、保留内容和原摘要: before=%+v after=%+v", before, after)
	}
	task := h.store.tasks[created.TaskID]
	if len(task.revisions) != 2 || len(task.digests) != 2 || task.digests[1] != task.digests[0] {
		t.Fatal("刷新应生成一个同摘要新修订并保留旧修订")
	}
	latest := task.revisions[1]
	if latest.Revision != 2 || latest.ParentRevision == nil || *latest.ParentRevision != 1 || latest.Source != sourceResourceRefresh || latest.ChangeSummary != refreshSummary || latest.Actor != ownerA || !reflect.DeepEqual(latest.Content, task.revisions[0].Content) {
		t.Fatalf("刷新修订来源/parent/内容错误: %+v", latest)
	}
	stored := h.store.requests[opKey(unitA, ownerA, "op-refresh-v1")]
	if stored.action != actionSave || stored.revision != 2 || !stored.refreshChanged || stored.refreshNewVersion != refreshLatestRV || stored.refreshPreviousVersion != generationRVOld {
		t.Fatalf("刷新操作回执错误: %+v", stored)
	}
	resources := fake.recorded(http.MethodGet, "/v1/resources")
	guides := fake.recorded(http.MethodGet, "/v1/guides")
	if len(resources) != 1 || len(guides) != 1 {
		t.Fatalf("刷新应各调用一次resources/guides: %d/%d", len(resources), len(guides))
	}
	if len(resources[0].Header.Values(assistantResourceVersionHeader)) != 0 || resources[0].Header.Get("Authorization") != "Bearer "+generationToken || len(resources[0].Header.Values("Cookie")) != 0 {
		t.Fatalf("resources请求不应带旧版本或Cookie: %+v", resources[0].Header)
	}
	if guides[0].Header.Get(assistantResourceVersionHeader) != refreshLatestRV || guides[0].Header.Get("Authorization") != "Bearer "+generationToken || len(guides[0].Header.Values("Cookie")) != 0 {
		t.Fatal("guides必须用服务端最新资源版本确认可读，不传旧版本")
	}
	if len(fake.recorded(http.MethodPost, "/v1/documents/preflight")) != 0 || len(fake.recorded(http.MethodPost, "/v1/documents/export")) != 0 || fake.count(http.MethodPost, "/v1/fields/assist") != 0 {
		t.Fatal("刷新不调用模型/预检/导出")
	}
	// 助手之后又发布新版本，同操作号同请求仍重放原结果，不改为最新，也不写入。
	fake.currentRV = refreshNextRV
	replay := h.do(http.MethodPost, base, requestBody)
	decodeRefreshResponse(t, replay.Code, replay.Body.Bytes(), want)
	if len(task.revisions) != 2 || len(h.store.requests) != 2 || h.getTask(t, created.TaskID).ResourceVersion != refreshLatestRV {
		t.Fatal("旧刷新重放不得跟随助手再次更新或产生写入")
	}
	// 同号不同expectedRevision：operation_conflict，不推进。
	assertCode(t, h.do(http.MethodPost, base, refreshBody(t, 2, "op-refresh-v1")), http.StatusConflict, "operation_conflict")
	if len(task.revisions) != 2 || task.version != refreshLatestRV {
		t.Fatal("同号异请求不得写入")
	}
	// 新操作号刷新到下一版本：再次生成同摘要修订。
	nextResp := h.do(http.MethodPost, base, refreshBody(t, 2, "op-refresh-v2"))
	nextWant := resourceRefreshResult{TaskID: created.TaskID, Revision: 3, PreviousResourceVersion: refreshLatestRV, ResourceVersion: refreshNextRV, Changed: true}
	decodeRefreshResponse(t, nextResp.Code, nextResp.Body.Bytes(), nextWant)
	if len(task.revisions) != 3 || task.digests[2] != task.digests[0] || task.version != refreshNextRV || task.revisions[2].ParentRevision == nil || *task.revisions[2].ParentRevision != 2 {
		t.Fatal("第二次刷新未保留同内容/摘要或parent错误")
	}
	// 旧操作在任务已推进后仍原样重放。
	oldReplay := h.do(http.MethodPost, base, requestBody)
	decodeRefreshResponse(t, oldReplay.Code, oldReplay.Body.Bytes(), want)
	if len(task.revisions) != 3 || len(h.store.requests) != 3 {
		t.Fatal("任务推进后旧刷新重放不得新增记录")
	}
	// 当前版本已等于助手最新：新op成功changed=false，不增版、不写回执/审计，不刷新updatedAt。
	updatedBefore := task.updatedAt
	noChange := h.do(http.MethodPost, base, refreshBody(t, 3, "op-refresh-noop"))
	noopWant := resourceRefreshResult{TaskID: created.TaskID, Revision: 3, PreviousResourceVersion: refreshNextRV, ResourceVersion: refreshNextRV, Changed: false}
	decodeRefreshResponse(t, noChange.Code, noChange.Body.Bytes(), noopWant)
	if len(task.revisions) != 3 || task.current != 3 || task.version != refreshNextRV || task.updatedAt != updatedBefore || len(h.store.requests) != 3 {
		t.Fatal("已为最新版本时必须完全无写入")
	}
	if _, recorded := h.store.requests[opKey(unitA, ownerA, "op-refresh-noop")]; recorded {
		t.Fatal("无变化刷新不应写操作回执或占号")
	}
	// 同一个新op再次请求仍是无副作用changed=false。
	noChangeAgain := h.do(http.MethodPost, base, refreshBody(t, 3, "op-refresh-noop"))
	decodeRefreshResponse(t, noChangeAgain.Code, noChangeAgain.Body.Bytes(), noopWant)
	if len(task.revisions) != 3 || len(h.store.requests) != 3 {
		t.Fatal("重复无变化刷新不得写入")
	}
}

func TestRefreshResourceVersionSameFromStartAndBoundaryErrors(t *testing.T) {
	h := newTestHarness(t)
	fake := newFakeAssistant(t)
	h.service.assistant = fake.client()
	fake.currentRV = refreshLatestRV
	created := h.create(t, "op-refresh-same-create", "已是最新", generationContent, refreshLatestRV)
	base := refreshResourcePath(created.TaskID)
	task := h.store.tasks[created.TaskID]
	decodeRefreshResponse(t, h.do(http.MethodPost, base, refreshBody(t, 1, "op-same")).Code, h.do(http.MethodPost, base, refreshBody(t, 1, "op-same")).Body.Bytes(), resourceRefreshResult{TaskID: created.TaskID, Revision: 1, PreviousResourceVersion: refreshLatestRV, ResourceVersion: refreshLatestRV, Changed: false})
	if len(task.revisions) != 1 || len(h.store.requests) != 1 || task.updatedAt != task.createdAt {
		t.Fatal("起始已最新不得增版或写回执/审计")
	}
	// 畸形、额外字段、客户端版本注入、query全部400且不调用助手。
	resourceCalls := len(fake.recorded(http.MethodGet, "/v1/resources"))
	for _, raw := range []string{`{}`, `{"expectedRevision":1}`, `{"expectedRevision":0,"operationId":"op"}`, `{"expectedRevision":"1","operationId":"op"}`, `{"expectedRevision":1.2,"operationId":"op"}`, `{"expectedRevision":1,"operationId":"bad id"}`, `{"expectedRevision":1,"operationId":"op","resourceVersion":"rv1-injected"}`, `{"expectedRevision":1,"operationId":"op","extra":true}`, `{`, `[]`} {
		assertCode(t, h.do(http.MethodPost, base, raw), http.StatusBadRequest, "invalid_input")
	}
	assertCode(t, h.do(http.MethodPost, base+"?resourceVersion=evil", refreshBody(t, 1, "op-query")), http.StatusBadRequest, "invalid_input")
	if len(fake.recorded(http.MethodGet, "/v1/resources")) != resourceCalls || len(task.revisions) != 1 || len(h.store.requests) != 1 {
		t.Fatal("非法刷新输入不得调用助手或写入")
	}
	// 跨归属/不存在/匿名不得调用助手，不泄露版本或值。
	for _, actor := range []struct{ id, unit string }{{ownerB, unitA}, {ownerA, unitB}} {
		h.setActor(accessPrincipal(actor.id, actor.unit))
		assertCode(t, h.do(http.MethodPost, base, refreshBody(t, 1, "op-cross")), http.StatusNotFound, "not_found")
	}
	if len(fake.recorded(http.MethodGet, "/v1/resources")) != resourceCalls {
		t.Fatal("跨归属不得调用助手")
	}
	h.setAnonymous()
	assertCode(t, h.do(http.MethodPost, base, refreshBody(t, 1, "op-anon")), http.StatusUnauthorized, "authentication_required")
	h.setActor(accessPrincipal(ownerA, unitA))
	assertCode(t, h.do(http.MethodPost, refreshResourcePath(testUUID()), refreshBody(t, 1, "op-missing")), http.StatusNotFound, "not_found")
	assertCode(t, h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/bad-id/refresh-resource-version", refreshBody(t, 1, "op-bad-id")), http.StatusNotFound, "not_found")
	// 助手未配置503。
	h.service.assistant = nil
	assertCode(t, h.do(http.MethodPost, base, refreshBody(t, 1, "op-unconfigured")), http.StatusServiceUnavailable, "assistant_unavailable")
	h.service.assistant = fake.client()
	// 版本过期（即使助手最新与当前任务相同）明确revision_conflict且不写。
	assertCode(t, h.do(http.MethodPost, base, refreshBody(t, 99, "op-stale")), http.StatusConflict, "revision_conflict")
	if len(task.revisions) != 1 || len(h.store.requests) != 1 || task.version != refreshLatestRV {
		t.Fatal("过期刷新不得写入")
	}
}

// refreshRaceGateway 仅用于验证资源发现与guides之间发生热更新的相干重试，其余助手能力不由刷新路径调用。
type refreshRaceGateway struct {
	assistantGateway
	mu            sync.Mutex
	versions      []string
	resourceCalls int
	guideVersions []string
}

func (gateway *refreshRaceGateway) getResources(ctx context.Context) (assistantResourceInfo, error) {
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	index := gateway.resourceCalls
	gateway.resourceCalls++
	if index >= len(gateway.versions) {
		return assistantResourceInfo{}, errAssistantUnavailable
	}
	return assistantResourceInfo{GuideVersion: "2026.6", ResourceVersion: gateway.versions[index]}, nil
}
func (gateway *refreshRaceGateway) getGuides(ctx context.Context, resourceVersion string) ([]assistantGuide, error) {
	gateway.mu.Lock()
	gateway.guideVersions = append(gateway.guideVersions, resourceVersion)
	gateway.mu.Unlock()
	if resourceVersion == refreshLatestRV {
		return nil, errResourceVersionMismatch
	}
	return append([]assistantGuide(nil), generationGuides...), nil
}

func TestRefreshResourceVersionRetriesCoherentLatestAndProviderFailures(t *testing.T) {
	h := newTestHarness(t)
	created := h.create(t, "op-refresh-race-create", "热更新刷新", generationContent, generationRVOld)
	base := refreshResourcePath(created.TaskID)
	gateway := &refreshRaceGateway{versions: []string{refreshLatestRV, refreshNextRV}}
	h.service.assistant = gateway
	response := h.do(http.MethodPost, base, refreshBody(t, 1, "op-race-success"))
	decodeRefreshResponse(t, response.Code, response.Body.Bytes(), resourceRefreshResult{TaskID: created.TaskID, Revision: 2, PreviousResourceVersion: generationRVOld, ResourceVersion: refreshNextRV, Changed: true})
	if gateway.resourceCalls != 2 || !reflect.DeepEqual(gateway.guideVersions, []string{refreshLatestRV, refreshNextRV}) || h.store.tasks[created.TaskID].version != refreshNextRV {
		t.Fatalf("热更新应重新发现并绑定相干最新版本: calls=%d guides=%v", gateway.resourceCalls, gateway.guideVersions)
	}
	// 连续3次guides始终mismatch：不得绑定任何版本，返回503 assistant_unavailable而非409 mismatch。
	h2 := newTestHarness(t)
	old := h2.create(t, "op-refresh-race-fail-create", "持续切换", generationContent, generationRVOld)
	raced := &refreshRaceGateway{versions: []string{refreshLatestRV, refreshLatestRV, refreshLatestRV, refreshNextRV}}
	h2.service.assistant = raced
	assertCode(t, h2.do(http.MethodPost, refreshResourcePath(old.TaskID), refreshBody(t, 1, "op-race-fail")), http.StatusServiceUnavailable, "assistant_unavailable")
	if raced.resourceCalls != maxRefreshRaceRetries || len(raced.guideVersions) != maxRefreshRaceRetries || len(h2.store.tasks[old.TaskID].revisions) != 1 || h2.store.tasks[old.TaskID].version != generationRVOld || len(h2.store.requests) != 1 {
		t.Fatal("持续不一致必须零写入且不返回版本冲突")
	}
	// resources/guides故障、超时、协议、无效发布版本：相应502/503/504且不修改版本、不占号。
	h3 := newTestHarness(t)
	fake := newFakeAssistant(t)
	h3.service.assistant = fake.client()
	task := h3.create(t, "op-refresh-errors-create", "助手故障", generationContent, generationRVOld)
	base3 := refreshResourcePath(task.TaskID)
	for _, tc := range []struct {
		name, code string
		status     int
	}{{"resources unavailable", "assistant_unavailable", http.StatusServiceUnavailable}, {"resources timeout", "assistant_timeout", http.StatusGatewayTimeout}, {"resources failed", "assistant_failed", http.StatusBadGateway}} {
		t.Run(tc.name, func(t *testing.T) {
			fake.mu.Lock()
			fake.resourceStatus = tc.status
			fake.guideStatus = 0
			fake.rawResources = nil
			fake.currentRV = refreshLatestRV
			fake.mu.Unlock()
			assertCode(t, h3.do(http.MethodPost, base3, refreshBody(t, 1, "op-err-"+strings.ReplaceAll(tc.name, " ", "-"))), tc.status, tc.code)
		})
	}
	fake.mu.Lock()
	fake.resourceStatus = 0
	fake.rawResources = []byte(`{"resourceVersion":"bad","guideVersion":"2026.2"}`)
	fake.mu.Unlock()
	assertCode(t, h3.do(http.MethodPost, base3, refreshBody(t, 1, "op-bad-rv")), http.StatusBadGateway, "assistant_failed")
	fake.mu.Lock()
	fake.rawResources = nil
	fake.guideStatus = http.StatusServiceUnavailable
	fake.mu.Unlock()
	assertCode(t, h3.do(http.MethodPost, base3, refreshBody(t, 1, "op-guides-unavailable")), http.StatusServiceUnavailable, "assistant_unavailable")
	fake.mu.Lock()
	fake.guideStatus = http.StatusGatewayTimeout
	fake.mu.Unlock()
	assertCode(t, h3.do(http.MethodPost, base3, refreshBody(t, 1, "op-guides-timeout")), http.StatusGatewayTimeout, "assistant_timeout")
	fake.mu.Lock()
	fake.guideStatus = http.StatusInternalServerError
	fake.mu.Unlock()
	assertCode(t, h3.do(http.MethodPost, base3, refreshBody(t, 1, "op-guides-failed")), http.StatusBadGateway, "assistant_failed")
	fake.mu.Lock()
	fake.guideStatus = 0
	fake.guides = nil
	fake.mu.Unlock()
	assertCode(t, h3.do(http.MethodPost, base3, refreshBody(t, 1, "op-invalid-guides")), http.StatusBadGateway, "assistant_failed")
	if len(h3.store.tasks[task.TaskID].revisions) != 1 || h3.store.tasks[task.TaskID].version != generationRVOld || len(h3.store.requests) != 1 {
		t.Fatal("助手资源/指南失败不得修改任务版本、增版或占号")
	}
}

func TestRefreshResourceVersionQuotaAndSameVersionAtLimit(t *testing.T) {
	h := newTestHarness(t)
	fake := newFakeAssistant(t)
	h.service.assistant = fake.client()
	fake.currentRV = refreshLatestRV
	created := h.create(t, "op-refresh-quota-create", "刷新配额", generationContent, refreshLatestRV)
	task := h.store.tasks[created.TaskID]
	base := refreshResourcePath(created.TaskID)
	for len(task.revisions) < maxRevisionsPerTask {
		idx := len(task.revisions) + 1
		parent := task.current
		copyRev := task.revisions[len(task.revisions)-1]
		copyRev.Revision = int64(idx)
		copyRev.ParentRevision = &parent
		copyRev.Source = "manual"
		copyRev.ChangeSummary = "配额夹具"
		task.revisions = append(task.revisions, copyRev)
		task.digests = append(task.digests, task.digests[len(task.digests)-1])
		task.current = int64(idx)
	}
	// 相同当前版本：满额也不误拒、不写。
	noChange := h.do(http.MethodPost, base, refreshBody(t, maxRevisionsPerTask, "op-refresh-quota-same"))
	decodeRefreshResponse(t, noChange.Code, noChange.Body.Bytes(), resourceRefreshResult{TaskID: created.TaskID, Revision: maxRevisionsPerTask, PreviousResourceVersion: refreshLatestRV, ResourceVersion: refreshLatestRV, Changed: false})
	if task.current != maxRevisionsPerTask || len(task.revisions) != maxRevisionsPerTask || len(h.store.requests) != 1 {
		t.Fatal("满额同版本不得误拒或写入")
	}
	// 需要新修订时配额拒绝，409 quota_exceeded，不占号；同号之后仍可用于新版本。
	fake.mu.Lock()
	fake.currentRV = refreshNextRV
	fake.mu.Unlock()
	assertQuotaResponse(t, h.do(http.MethodPost, base, refreshBody(t, maxRevisionsPerTask, "op-refresh-quota-over")), quotaDimensionRevisions, maxRevisionsPerTask)
	if task.current != maxRevisionsPerTask || len(task.revisions) != maxRevisionsPerTask || len(h.store.requests) != 1 || task.version != refreshLatestRV {
		t.Fatal("配额拒绝不得写入或占号")
	}
}
