package filingaudit

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

const flashCatalogFixture = `{"data":[{"id":"resolved-id","name":"DeepSeek-V4.1-Flash"}]}`

// TestFlashCatalogRecovery 用途 验证仅瞬态故障重试，失败窗口过后不沿用过时错误。
// 参数 t 为内存传输和虚拟时钟测试上下文。
// 返回值 无，重试未生效、重试过量或成功未复用时失败。
func TestFlashCatalogRecovery(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail int
	}{
		{"首轮恢复", 1},
		{"下轮恢复", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls int
				client := &http.Client{Transport: catalogTransport(func(req *http.Request) (*http.Response, error) {
					calls++
					if calls <= tc.fail {
						return catalogResponse(503, "private"), nil
					}
					return catalogResponse(200, flashCatalogFixture), nil
				})}
				var catalog deepSeekCatalog
				id, err := catalog.flashID(t.Context(), client, "fixture")
				if calls != 2 || (err != nil) != (tc.fail == 2) || err == nil && id != "resolved-id" {
					t.Fatalf("首次读取结果不符，GET=%d，标识=%q，错误=%v", calls, id, err)
				}
				for range 2 {
					id, err = catalog.flashID(t.Context(), client, "fixture")
					if id != "resolved-id" || err != nil || calls != tc.fail+1 {
						t.Fatalf("没有重新取证并复用成功结果，GET=%d，错误=%v", calls, err)
					}
				}
			})
		})
	}
}

// TestFlashCatalogSafeFailures 用途 验证不同失败具有独立安全提示，只有瞬时网络和服务故障会重试。
// 参数 t 为隔离的目录响应及传输错误测试上下文。
// 返回值 无，错误分类不准、重试不当或泄露凭据和服务正文时失败。
func TestFlashCatalogSafeFailures(t *testing.T) {
	for _, tc := range []struct {
		name, hint string
		code, gets int
		body       string
		cause      error
	}{
		{"鉴权", "401", 401, 1, "private", nil},
		{"权限", "403", 403, 1, "private", nil},
		{"限流", "429", 429, 2, "private", nil},
		{"服务", "503", 503, 2, "private", nil},
		{"协议不支持", "501", 501, 1, "private", nil},
		{"无效格式", "格式", 200, 1, "private", nil},
		{"缺目录", "格式", 200, 1, `{"error":"private"}`, nil},
		{"过大", "上限", 200, 1, strings.Repeat("0", 1<<20+1), nil},
		{"查无此名", "唯一", 200, 1, `{"data":[]}`, nil},
		{"证书", "TLS", 0, 1, "", &tls.CertificateVerificationError{Err: errors.New("private")}},
		{"握手", "TLS", 0, 1, "", tls.AlertError(40)},
		{"域名", "DNS", 0, 1, "", &net.DNSError{Err: "private", IsNotFound: true}},
		{"临时域名故障", "DNS", 0, 2, "", &net.DNSError{Err: "private", IsTemporary: true}},
		{"连接重置", "网络", 0, 2, "", syscall.ECONNRESET},
		{"超时", "超时", 0, 2, "", context.DeadlineExceeded},
		{"未知网络错误", "网络", 0, 1, "", errors.New("private")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls int
				client := &http.Client{Transport: catalogTransport(func(*http.Request) (*http.Response, error) {
					calls++
					if tc.cause != nil {
						return nil, tc.cause
					}
					return catalogResponse(tc.code, tc.body), nil
				})}
				var catalog deepSeekCatalog
				id, err := catalog.flashID(t.Context(), client, "private")
				message := ModelFailureMessage(err)
				status, reason, attempts := catalogFailureDetails(err)
				if status != tc.code || reason == "" || attempts != tc.gets {
					t.Errorf("目录诊断不符，状态=%d，原因=%s，尝试次数=%d", status, reason, attempts)
				}
				if id != "" || err == nil || calls != tc.gets || !strings.Contains(message, tc.hint) ||
					strings.Contains(message+err.Error(), "private") {
					t.Fatalf("失败分类或重试次数不符，GET=%d，提示=%q", calls, message)
				}
			})
		})
	}
}

// TestFlashCatalogWaiterDeadline 用途 验证短期限调用可独立停止等待共享查询。
// 参数 t 为两个调用期限不同的内存传输测试上下文。
// 返回值 无，等待者阻塞到首个请求结束、额外发起查询或打断共享请求时失败。
func TestFlashCatalogWaiterDeadline(t *testing.T) {
	var catalog deepSeekCatalog
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	client := &http.Client{Transport: catalogTransport(func(req *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return catalogResponse(200, flashCatalogFixture), nil
	})}
	owner := make(chan error, 1)
	go func() {
		_, err := catalog.flashID(t.Context(), client, "fixture")
		owner <- err
	}()
	<-started
	waiter := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()
		_, err := catalog.flashID(ctx, client, "fixture")
		waiter <- err
	}()
	select {
	case err := <-waiter:
		status, reason, attempts := catalogFailureDetails(err)
		if !errors.Is(err, context.DeadlineExceeded) || reason != "timeout" || attempts != 0 || status != 0 {
			t.Errorf("未保留等待者的期限错误 %v", err)
		}
	case <-time.After(time.Second):
		t.Error("短期限调用被另一个调用的网络读取阻塞")
	}
	close(release)
	if err := <-owner; err != nil || calls.Load() != 1 {
		t.Fatalf("等待者影响了原始请求，GET=%d，错误=%v", calls.Load(), err)
	}
}

// TestFlashCatalogConcurrentRetry 用途 验证并发读取只产生一组有界重试。
// 参数 t 为同一账号的并发读取测试上下文。
// 返回值 无，目录查询随调用方数量放大时失败。
func TestFlashCatalogConcurrentRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var catalog deepSeekCatalog
		var calls atomic.Int32
		client := &http.Client{Transport: catalogTransport(func(*http.Request) (*http.Response, error) {
			calls.Add(1)
			time.Sleep(10 * time.Millisecond)
			return catalogResponse(502, "private"), nil
		})}
		var wg sync.WaitGroup
		var attempts atomic.Int32
		for range 12 {
			wg.Go(func() {
				_, err := catalog.flashID(t.Context(), client, "fixture")
				status, reason, count := catalogFailureDetails(err)
				attempts.Add(int32(count))
				if !errors.Is(err, catalogUnavailable) || status != 502 || reason != "server_error" {
					t.Errorf("原有目录访问错误不可识别 %v", err)
				}
			})
		}
		wg.Wait()
		if calls.Load() != 2 || attempts.Load() != 2 {
			t.Fatalf("同轮请求应合并且不重复计数，GET=%d，诊断次数=%d", calls.Load(), attempts.Load())
		}
	})
}

// TestFlashCatalogRetryAfter 用途 验证服务端退避跨越当前期限时不立即重发或重复计量。
// 参数 t 为目录限流响应和可控时钟测试上下文。
// 返回值 无，未按服务端期限恢复或缓存命中被重复计量时失败。
func TestFlashCatalogRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var catalog deepSeekCatalog
		var calls int
		client := &http.Client{Transport: catalogTransport(func(*http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				resp := catalogResponse(429, "private")
				resp.Header = http.Header{"Retry-After": []string{"9"}}
				return resp, nil
			}
			return catalogResponse(200, flashCatalogFixture), nil
		})}
		for _, want := range []int{1, 0} {
			_, err := catalog.flashID(t.Context(), client, "fixture")
			status, reason, attempts := catalogFailureDetails(err)
			if calls != 1 || status != 429 || reason != "rate_limited" || attempts != want {
				t.Fatalf("限流诊断不符，GET=%d，状态=%d，原因=%s，次数=%d", calls, status, reason, attempts)
			}
		}
		time.Sleep(9 * time.Second)
		if id, err := catalog.flashID(t.Context(), client, "fixture"); id != "resolved-id" || err != nil || calls != 2 {
			t.Fatalf("退避结束后未恢复，GET=%d，错误=%v", calls, err)
		}
	})
}

// TestFlashCatalogOverallDeadline 用途 验证退避和两次请求共享同一个五秒期限。
// 参数 t 为首轮繁忙、第二轮阻塞至超时的测试上下文。
// 返回值 无，过早重试、延长总时限或丢失失败归因时失败。
func TestFlashCatalogOverallDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var calls int
		client := &http.Client{Transport: catalogTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				resp := catalogResponse(503, "private")
				retry := start.Add(2 * time.Second).UTC().Format(http.TimeFormat)
				resp.Header = http.Header{"Retry-After": []string{retry}}
				return resp, nil
			}
			if time.Since(start) < 2*time.Second {
				t.Error("早于服务端给出的时间重试")
			}
			<-req.Context().Done()
			return nil, req.Context().Err()
		})}
		var catalog deepSeekCatalog
		_, err := catalog.flashID(t.Context(), client, "fixture")
		_, reason, attempts := catalogFailureDetails(err)
		if !errors.Is(err, context.DeadlineExceeded) || reason != "timeout" || attempts != 2 ||
			calls != 2 || time.Since(start) != 5*time.Second {
			t.Fatalf("目录请求未遵守统一期限，耗时=%v，GET=%d，错误=%v", time.Since(start), calls, err)
		}
	})
}

// TestFlashCatalogCanceledBackoff 用途 验证退避期间取消时保留已经收到的目录状态。
// 参数 t 为首轮服务繁忙、调用方在重试前主动取消的测试上下文。
// 返回值 无，取消后仍重试、泄露响应或丢失已知 HTTP 状态时失败。
func TestFlashCatalogCanceledBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var catalog deepSeekCatalog
		var calls int
		client := &http.Client{Transport: catalogTransport(func(*http.Request) (*http.Response, error) {
			calls++
			return catalogResponse(503, "private"), nil
		})}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Millisecond, cancel)
		_, err := catalog.flashID(ctx, client, "fixture")
		status, reason, attempts := catalogFailureDetails(err)
		if !errors.Is(err, context.Canceled) || status != 503 || reason != "canceled" ||
			attempts != 1 || calls != 1 || strings.Contains(err.Error(), "private") {
			t.Fatalf("取消诊断不符，状态=%d，原因=%s，尝试次数=%d", status, reason, attempts)
		}
	})
}

// TestFlashCatalogOwnerCancellation 用途 验证发起者取消时不把取消状态传给独立等待者。
// 参数 t 为首个查询中断、仍有合法查询等待的模拟传输上下文。
// 返回值 无，发起者取消归因丢失、后续调用失败或并发重复查询时失败。
func TestFlashCatalogOwnerCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var catalog deepSeekCatalog
		var calls atomic.Int32
		client := &http.Client{Transport: catalogTransport(func(req *http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				<-req.Context().Done()
				return nil, req.Context().Err()
			}
			return catalogResponse(200, flashCatalogFixture), nil
		})}
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() {
			_, err := catalog.flashID(ctx, client, "fixture")
			_, reason, attempts := catalogFailureDetails(err)
			if !errors.Is(err, context.Canceled) || reason != "canceled" || attempts != 1 {
				t.Errorf("取消诊断错误 %v", err)
			}
		})
		synctest.Wait()
		wg.Go(func() {
			if id, err := catalog.flashID(t.Context(), client, "fixture"); id != "resolved-id" || err != nil {
				t.Errorf("等待者应独立查询，实际 %q %v", id, err)
			}
		})
		synctest.Wait()
		cancel()
		wg.Wait()
		if calls.Load() != 2 {
			t.Fatalf("取消后查询次数错误 %d", calls.Load())
		}
	})
}
