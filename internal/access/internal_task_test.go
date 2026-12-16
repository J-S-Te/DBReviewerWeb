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
