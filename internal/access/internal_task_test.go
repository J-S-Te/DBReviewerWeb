package access

import (
	"context"
	"testing"
)

// TestInternalTaskContextRestoresScopedWorkerScope 用途 验证无身份后台读取显式使用内部任务上下文后获得全量读取范围，默认拒绝仍保留。
func TestInternalTaskContextRestoresScopedWorkerScope(t *testing.T) {
	if got := Districts(context.Background()); got == nil || len(got) != 0 {
		t.Fatalf("无身份上下文必须保持非 nil 空范围默认拒绝，得到 %#v", got)
	}
	ctx := InternalTaskContext(context.Background())
	actor, ok := Current(ctx)
	if !ok || actor.Role != SystemAdmin {
		t.Fatalf("内部任务身份未绑定：%+v %v", actor, ok)
	}
	if got := Districts(ctx); got != nil {
		t.Fatalf("内部任务应获得全量读取范围（nil），得到 %#v", got)
	}
}

// TestReminderScope 用途 验证提醒任务只在内部启动时读取全部辖区，已有区县账号的范围不变。
// 参数 t 为测试上下文。
// 返回值 无，身份或范围与预期不符时失败。
func TestReminderScope(t *testing.T) {
	base := t.Context()
	worker := WithTaskDistrictScope(base)
	if _, human := Current(worker); human || Districts(worker) != nil || Districts(base) == nil {
		t.Fatal("定时任务和匿名请求的辖区范围未隔离")
	}
	actor := Principal{ID: "county", Role: Regulator, AreaCode: "330802"}
	county := context.WithValue(worker, principalKey{}, actor)
	if WithTaskDistrictScope(county) != county || len(Districts(county)) != 2 {
		t.Fatal("定时任务不能覆盖区县账号范围")
	}
}
