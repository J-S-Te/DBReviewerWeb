package localwork

import (
	"context"
	"sync"
)

// DefaultHeavyConcurrency 是与 HTTP 审核准入独立的本地重型子进程并发上限。
// 它保留原 LibreOffice 转换的三个并发名额，Poppler/Tesseract 与转换共享，而不是占满全部 HTTP 名额。
const DefaultHeavyConcurrency = 3

// Semaphore 是可按调用上下文等待的本机外部进程名额；释放函数是幂等的。
type Semaphore struct {
	slots chan struct{}
}

// NewSemaphore 用途 创建有界重型子进程信号量。
// 参数 limit 为并发名额，小于 1 时按 1 处理。
// 返回值 可在多个本地工具包之间共享的并发闸门。
func NewSemaphore(limit int) *Semaphore {
	if limit < 1 {
		limit = 1
	}
	return &Semaphore{slots: make(chan struct{}, limit)}
}

// Acquire 用途 在上下文期限内取得一个重型子进程名额。
// 参数 ctx 控制等待期限。
// 返回值为幂等的释放回调，或上下文取消错误。
func (s *Semaphore) Acquire(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case s.slots <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-s.slots }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// heavyGate 由 LibreOffice、Poppler 和 Tesseract 调用共享，避免纯 DOCX 文本任务与
// 重型外部进程争用同一个并发闸门。它独立于 HTTP 的 REVIEW_MAX_CONCURRENCY 准入槽。
var heavyGate = NewSemaphore(DefaultHeavyConcurrency)

// AcquireHeavy 用途 为即将运行的外部重型工具取得独立名额；无重型调用时不占用任何名额。
// 参数 ctx 控制任务期限。
// 返回值为必须执行的释放回调，或在等待期间被取消的错误。
func AcquireHeavy(ctx context.Context) (func(), error) {
	return heavyGate.Acquire(ctx)
}
