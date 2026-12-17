package localwork

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestHeavySemaphoreBoundsAndHonorsCancellation 用途 验证重型子进程槽位独立、可按上下文取消、释放幂等。
// 参数 t 记录本用例的断言和失败。
// 返回值无。
func TestHeavySemaphoreBoundsAndHonorsCancellation(t *testing.T) {
	gate := NewSemaphore(1)
	release, err := gate.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := gate.Acquire(wait); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("满载等待应在期限取消：%v", err)
	}
	release()
	release()
	again, err := gate.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	again()
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := gate.Acquire(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消上下文不应取得槽位：%v", err)
	}
	if cap(heavyGate.slots) != DefaultHeavyConcurrency || cap(heavyGate.slots) == 0 {
		t.Fatalf("默认重型槽位应独立为 %d，实际 %d", DefaultHeavyConcurrency, cap(heavyGate.slots))
	}
}
