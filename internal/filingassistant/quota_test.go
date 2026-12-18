package filingassistant

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestImportQuotaArithmeticBoundaries(t *testing.T) {
	limit := int64(maxImportBytesPerTask)
	for _, tc := range []struct {
		name                   string
		count, bytes, incoming int64
		dimension              string
	}{
		{"第30个导入可进入容量判断", 29, 0, 1, ""},
		{"已有30个导入拒绝", 30, 0, 1, quotaDimensionImports},
		{"超过30个导入也按导入次数拒绝", 31, limit, 1, quotaDimensionImports},
		{"累计恰等于200MiB可进入归档", 10, limit - 1024, 1024, ""},
		{"累计超过200MiB一字节拒绝", 10, limit - 1024, 1025, quotaDimensionImportBytes},
		{"新增本身超过200MiB拒绝", 1, 0, limit + 1, quotaDimensionImportBytes},
		{"零字节计算不溢出", 1, limit, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := importQuotaError(tc.count, tc.bytes, tc.incoming)
			if tc.dimension == "" {
				if err != nil {
					t.Fatalf("不应超限，实际 %v", err)
				}
				return
			}
			var exceeded *quotaExceeded
			if !errors.As(err, &exceeded) || exceeded.Dimension != tc.dimension {
				t.Fatalf("超限维度错误: %v", err)
			}
			if exceeded.Dimension == quotaDimensionImports && exceeded.Limit != maxImportsPerTask ||
				exceeded.Dimension == quotaDimensionImportBytes && exceeded.Limit != maxImportBytesPerTask {
				t.Fatalf("固定上限错误: %+v", exceeded)
			}
		})
	}
}

func assertQuotaResponse(t *testing.T, response *httptest.ResponseRecorder, dimension string, limit int64) {
	t.Helper()
	body := assertCode(t, response, http.StatusConflict, "quota_exceeded")
	if len(body) != 4 || body["dimension"] != dimension || body["limit"].(float64) != float64(limit) || body["message"] != quotaMessage(dimension) {
		t.Fatalf("配额错误只能含固定 code/message/dimension/limit: %v", body)
	}
}

func TestTaskQuotaInMemoryHandlerAndReplay(t *testing.T) {
	h := newTestHarness(t)
	firstBody := createBody(t, "op-quota-create-0", "任务0", generationContent, generationRV)
	first := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks", firstBody)
	if first.Code != http.StatusCreated {
		t.Fatal(first.Code, first.Body.String())
	}
	for index := 1; index < maxTasksPerOwner; index++ {
		h.create(t, fmt.Sprintf("op-quota-create-%d", index), fmt.Sprintf("任务%d", index), generationContent, generationRV)
	}
	if len(h.store.tasks) != maxTasksPerOwner {
		t.Fatalf("边界前应有%d项: %d", maxTasksPerOwner, len(h.store.tasks))
	}
	// 幂等创建重放不受任务配额影响；同号异请求仍为操作冲突。
	replay := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks", firstBody)
	if replay.Code != http.StatusCreated || replay.Body.String() != first.Body.String() {
		t.Fatalf("配额已满时创建重放被误拒: %d %s", replay.Code, replay.Body.String())
	}
	assertCode(t, h.do(http.MethodPost, "/api/operator/filing-assistant/tasks", createBody(t, "op-quota-create-0", "另一标题", generationContent, generationRV)), http.StatusConflict, "operation_conflict")
	response := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks", createBody(t, "op-quota-create-overflow", "超限任务", generationContent, generationRV))
	assertQuotaResponse(t, response, quotaDimensionTasks, maxTasksPerOwner)
	if len(h.store.tasks) != maxTasksPerOwner {
		t.Fatal("拒绝创建后任务数量或记录发生变化")
	}
	if _, recorded := h.store.requests[opKey(unitA, ownerA, "op-quota-create-overflow")]; recorded {
		t.Fatal("被配额拒绝的创建不应占用操作号")
	}
	// 同单位其他账号、同账号其他单位分别独立；已有任务保存不使用任务数配额。
	h.setActor(accessPrincipal(ownerB, unitA))
	h.create(t, "op-quota-other-owner", "另一账号任务", generationContent, generationRV)
	h.setActor(accessPrincipal(ownerA, unitB))
	h.create(t, "op-quota-other-unit", "另一单位任务", generationContent, generationRV)
	h.setActor(accessPrincipal(ownerA, unitA))
	var existingID string
	for id := range h.store.tasks {
		if h.store.tasks[id].ownerID == ownerA && h.store.tasks[id].unitID == unitA {
			existingID = id
			break
		}
	}
	if response := h.do(http.MethodPost, "/api/operator/filing-assistant/tasks/"+existingID+"/save", saveBody(t, "op-quota-existing-save", 1, contentB, "manual", "已有任务保存", generationRV)); response.Code != http.StatusOK {
		t.Fatalf("已有任务保存被任务数配额误拒: %d %s", response.Code, response.Body.String())
	}
}
