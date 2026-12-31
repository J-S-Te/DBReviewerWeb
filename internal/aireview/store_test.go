package aireview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestReviewLeaseRetryStaysWithinLastAcknowledgement 核对超时不能延长租约或覆盖明确撤权。
func TestReviewLeaseRetryStaysWithinLastAcknowledgement(t *testing.T) {
	start := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	deadline := start.Add(reviewLeaseTTL)
	timeout := fmt.Errorf("数据库请求：%w", context.DeadlineExceeded)
	for _, test := range []struct {
		name string
		err  error
		wait time.Duration
		want bool
	}{
		{"短暂超时", timeout, 15 * time.Second, true},
		{"租约已到期", timeout, reviewLeaseTTL, false},
		{"明确撤权", errReviewRevoked, 15 * time.Second, false},
		{"任务已失去租约", errReviewLeaseLost, 15 * time.Second, false},
		{"外部取消", context.Canceled, 15 * time.Second, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := canRetryReviewLease(test.err, start.Add(test.wait), deadline); got != test.want {
				t.Fatalf("是否允许复查 = %t，期望 %t", got, test.want)
			}
		})
	}
}

// TestOpenVerifiedFileCachesRangeReadsAndDetectsTampering 验证 Range 读取复用验签元数据，文件篡改与强检均能拦截。
func TestOpenVerifiedFileCachesRangeReadsAndDetectsTampering(t *testing.T) {
	root := t.TempDir()
	runID := "00000000-0000-0000-0000-000000000099"
	dir := filepath.Join(root, runID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	payload := []byte("%PDF-1.4\nsynthetic-archived-original\n%%EOF\n")
	pdfPath := filepath.Join(dir, "original.pdf")
	if err := os.WriteFile(pdfPath, payload, 0600); err != nil {
		t.Fatal(err)
	}
	svc := &Service{root: root}
	job := Job{ID: runID, SourceSHA256: hashBytes(payload), SourceBytes: int64(len(payload))}

	// 首次强制校验（模拟 HEAD）后写入验签缓存。
	f1, err := svc.openVerifiedFile(job, true)
	if err != nil {
		t.Fatalf("首次验签失败：%v", err)
	}
	got, _ := io.ReadAll(f1)
	f1.Close()
	if string(got) != string(payload) {
		t.Fatalf("读取内容不符：%q", got)
	}
	info, err := os.Stat(pdfPath)
	if err != nil || !svc.originalCacheHit(runID, job.SourceSHA256, info) {
		t.Fatal("首次验签后应命中元信息缓存")
	}

	// 非强制读取（模拟 Range GET）直接复用缓存并返回位于文件头的句柄。
	f2, err := svc.openVerifiedFile(job, false)
	if err != nil {
		t.Fatalf("缓存读取失败：%v", err)
	}
	got, _ = io.ReadAll(f2)
	f2.Close()
	if string(got) != string(payload) {
		t.Fatalf("缓存读取内容不符：%q", got)
	}

	// 文件等长原地篡改且更新时间戳：缓存失效，强制重算后拒绝。
	tampered := []byte("%PDF-1.4\nsynthetic-TAMPERED-original\n%%EOF\n")
	if len(tampered) != len(payload) {
		t.Fatal("测试样本长度应一致")
	}
	if err := os.WriteFile(pdfPath, tampered, 0600); err != nil {
		t.Fatal(err)
	}
	future := info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(pdfPath, future, future); err != nil {
		t.Fatal(err)
	}
	if f3, err := svc.openVerifiedFile(job, false); !errors.Is(err, ErrConflict) {
		if f3 != nil {
			f3.Close()
		}
		t.Fatalf("篡改文件未返回 ErrConflict：%v", err)
	}

	// 即使时间戳被伪造回原值，HEAD 强制校验仍应拒绝。
	svc.recordOriginalVerified(runID, job.SourceSHA256, info)
	if err := os.Chtimes(pdfPath, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if f4, err := svc.openVerifiedFile(job, true); !errors.Is(err, ErrConflict) {
		if f4 != nil {
			f4.Close()
		}
		t.Fatalf("强制校验未拦截图谋回滚时间戳的篡改文件：%v", err)
	}
}
