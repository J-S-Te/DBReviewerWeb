package filingaudit

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	deepSeekFlashName               = "DeepSeek-V4.1-Flash"
	deepSeekModelsURL               = "https://api.deepseek.com/models"
	catalogUnavailable modelFailure = "无法读取 DeepSeek 官方模型列表，请检查连接及查询权限"
	catalogMismatch    modelFailure = "DeepSeek 官方模型列表中未找到唯一有效的 " + deepSeekFlashName + " 标识"
	catalogTimeout                  = 5 * time.Second
	catalogRetryDelay               = 200 * time.Millisecond
)

// 每个账号仅缓存指定全名对应的 ID。并发审核和客户端副本共享同一次目录读取。
type deepSeekCatalog struct {
	mu      sync.Mutex
	expires time.Time
	current *catalogLookup
}

type catalogLookup struct {
	done      chan struct{}
	id        string
	failure   *catalogFailure
	abandoned bool
}

// 仅记录固定分类和数值，禁止保留供应商正文、请求地址或底层传输错误。
type catalogFailure struct {
	modelFailure
	status   int
	reason   string
	attempts int
	retry    bool
	retryAt  time.Time
}

// Unwrap 用途 让原有目录错误判断和模型提示读取继续识别细分错误。
// 参数 无。
// 返回值 可公开的模型提示及兼容错误，取消和超时保留上下文语义。
func (failure *catalogFailure) Unwrap() []error {
	if failure.modelFailure == catalogMismatch {
		return []error{catalogMismatch}
	}
	causes := []error{failure.modelFailure, catalogUnavailable}
	switch failure.reason {
	case "timeout":
		return append(causes, context.DeadlineExceeded)
	case "canceled":
		return append(causes, context.Canceled)
	}
	return causes
}

// catalogFailureDetails 用途 读取本次目录查询的脱敏诊断，区分目录读取与推理请求。
// 参数 err 为解析模型全名时返回的错误，可带上层包装。
// 返回值 目录 HTTP 状态、固定原因和本调用实际 GET 次数，非目录错误返回零值。
func catalogFailureDetails(err error) (int, string, int) {
	var failure *catalogFailure
	if !errors.As(err, &failure) || failure == nil {
		return 0, "", 0
	}
	return failure.status, failure.reason, failure.attempts
}

// officialDeepSeekEndpoint 用途 识别官方兼容路径，避免把私有网关密钥发往其他服务。
// 参数 endpoint 为已校验的推理地址，空值表示默认官方地址。
// 返回值 仅 HTTPS 官方主机的标准推理路径返回真。
func officialDeepSeekEndpoint(endpoint string) bool {
	if endpoint == "" || endpoint == deepSeekEndpoint {
		return true
	}
	u, err := url.Parse(endpoint)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), "api.deepseek.com") &&
		(u.Port() == "" || u.Port() == "443") &&
		(u.Path == "/chat/completions" || u.Path == "/v1/chat/completions")
}

// resolveFlashRequest 用途 仅在调用官方端点时，将配置全名映射为当前账号可用的 API 标识。
// 参数 ctx 为审核请求上下文，body 为路由已确定的请求正文。
// 返回值 仅替换顶层 model 的推理正文，或阻止发送的解析错误。
func (d *ModelClient) resolveFlashRequest(ctx context.Context, body []byte) ([]byte, error) {
	if d.config.Model != deepSeekFlashName ||
		d.route != nil && d.route.endpoint.Provider != "deepseek" {
		return body, nil
	}
	if !officialDeepSeekEndpoint(d.endpoint) {
		return body, nil
	}
	id, err := d.catalog.flashID(ctx, d.client, d.key)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		return nil, modelInvalid
	}
	fields["model"], _ = json.Marshal(id)
	return json.Marshal(fields)
}

// flashID 用途 共享同账号的目录查询，等待者保留各自的取消和截止时间。
// 参数 parent 是调用方上下文，client 是禁止重定向的通道客户端，key 是通道运行时密钥。
// 返回值 唯一模型标识或脱敏的目录错误，只有执行查询的一方计入 GET 次数。
func (c *deepSeekCatalog) flashID(parent context.Context, client *http.Client, key string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, catalogTimeout)
	defer cancel()
	for {
		if err := ctx.Err(); err != nil {
			return "", catalogTransportFailure(err)
		}
		c.mu.Lock()
		call := c.current
		if call == nil || !c.expires.IsZero() && !time.Now().Before(c.expires) {
			call = &catalogLookup{done: make(chan struct{})}
			c.current, c.expires = call, time.Time{}
			c.mu.Unlock()

			call.id, call.failure = fetchFlashID(ctx, client, key)
			call.abandoned = parent.Err() != nil
			c.mu.Lock()
			c.expires = call.expiration()
			close(call.done)
			c.mu.Unlock()
			if call.failure != nil {
				return "", call.failure
			}
			return call.id, nil
		}
		c.mu.Unlock()

		select {
		case <-ctx.Done():
			return "", catalogTransportFailure(ctx.Err())
		case <-call.done:
			if call.abandoned || ctx.Err() != nil {
				continue
			}
			if call.failure == nil {
				return call.id, nil
			}
			failure := *call.failure
			failure.attempts = 0
			return "", &failure
		}
	}
}

// expiration 用途 复用成功查询及短时确定性拒绝，不把瞬时故障扩散到下一轮。
// 参数 无。
// 返回值 缓存截止时间，服务端明确给出的重试时间优先于本地退避。
func (call *catalogLookup) expiration() time.Time {
	now := time.Now()
	switch {
	case call.abandoned:
		return now
	case call.failure == nil:
		return now.Add(time.Hour)
	case call.failure.retryAt.After(now):
		return call.failure.retryAt
	case call.failure.retry || call.failure.reason == "canceled":
		return now
	default:
		return now.Add(time.Second)
	}
}

// fetchFlashID 用途 在同一个目录查询期限内只对瞬时故障额外尝试一次。
// 参数 ctx 为查询总期限，client 为通道 HTTP 客户端，key 为该通道的鉴权密钥。
// 返回值 唯一匹配的非空 ID 或包含实际尝试次数的安全错误。
func fetchFlashID(ctx context.Context, client *http.Client, key string) (string, *catalogFailure) {
	deadline, _ := ctx.Deadline()
	var lastStatus int
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			failure := catalogTransportFailure(err)
			failure.status, failure.attempts = lastStatus, attempt-1
			return "", failure
		}
		id, failure := queryFlashID(ctx, client, key)
		lastStatus = http.StatusOK
		if failure != nil {
			lastStatus = failure.status
		}
		if err := ctx.Err(); err != nil {
			failure = catalogTransportFailure(err)
			failure.status, failure.attempts = lastStatus, attempt
			return "", failure
		}
		if failure == nil {
			return id, nil
		}
		failure.attempts = attempt
		delay := max(catalogRetryDelay, time.Until(failure.retryAt))
		if !failure.retry || attempt == 2 || time.Until(deadline) <= delay {
			return "", failure
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
	}
}

// queryFlashID 用途 读取一次有大小限制的官方目录，按完整名称唯一匹配。
// 参数 ctx 为本轮总期限，client 为通道客户端，key 为查询密钥。
// 返回值 唯一 API 标识或本次 GET 的脱敏诊断。
func queryFlashID(ctx context.Context, client *http.Client, key string) (string, *catalogFailure) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, deepSeekModelsURL, nil)
	if err != nil {
		return "", catalogTransportFailure(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		return "", catalogTransportFailure(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", catalogHTTPFailure(resp)
	}
	const maxBytes = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		failure := catalogTransportFailure(err)
		failure.status = resp.StatusCode
		return "", failure
	}
	if len(raw) > maxBytes {
		return "", &catalogFailure{status: resp.StatusCode, reason: "response_too_large",
			modelFailure: "DeepSeek 官方模型列表超过读取上限"}
	}
	return decodeFlashID(raw)
}

// decodeFlashID 用途 区分目录格式错误与无唯一有效标识，禁止以其他模型替代。
// 参数 raw 为通过大小校验的目录响应。
// 返回值 完全匹配的官方标识或不含响应正文的诊断。
func decodeFlashID(raw []byte) (string, *catalogFailure) {
	var models struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &models) != nil || models.Data == nil {
		return "", &catalogFailure{status: http.StatusOK, reason: "invalid_response",
			modelFailure: "DeepSeek 官方模型列表返回格式无效"}
	}
	var id string
	for _, item := range models.Data {
		if item.Name != deepSeekFlashName {
			continue
		}
		if id != "" || item.ID == "" || strings.ContainsAny(item.ID, " \r\n\t\x00") {
			id = ""
			break
		}
		id = item.ID
	}
	if id == "" {
		return "", &catalogFailure{status: http.StatusOK, reason: "model_mismatch", modelFailure: catalogMismatch}
	}
	return id, nil
}

// catalogHTTPFailure 用途 以官方目录状态码生成可公开的提示，遵守服务端重试时间。
// 参数 resp 为尚未读取正文的目录 HTTP 响应。
// 返回值 目录状态、原因和能否在剩余时限内重试的依据。
func catalogHTTPFailure(resp *http.Response) *catalogFailure {
	failure := &catalogFailure{status: resp.StatusCode, reason: "http_error"}
	issue := "访问失败"
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		failure.reason, issue = "unauthorized", "认证失败，请检查模型凭据"
	case http.StatusForbidden:
		failure.reason, issue = "forbidden", "拒绝访问，请检查查询权限"
	case http.StatusTooManyRequests:
		failure.reason, issue, failure.retry = "rate_limited", "查询限流，请稍后重试", true
	case http.StatusRequestTimeout:
		failure.reason, issue, failure.retry = "timeout", "查询超时", true
	default:
		if resp.StatusCode >= 500 && resp.StatusCode < 600 {
			failure.reason, issue = "server_error", "服务异常"
			switch resp.StatusCode {
			case 500, 502, 503, 504:
				failure.retry = true
			}
		}
	}
	failure.modelFailure = modelFailure(fmt.Sprintf("DeepSeek 官方模型列表%s（HTTP %d）", issue, resp.StatusCode))
	if value := strings.TrimSpace(resp.Header.Get("Retry-After")); failure.retry && value != "" {
		if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
			failure.retryAt = time.Now().Add(time.Duration(seconds) * time.Second)
		} else if at, err := http.ParseTime(value); err == nil {
			failure.retryAt = at
		}
	}
	return failure
}

// catalogTransportFailure 用途 识别目录请求的取消、超时、域名、证书和连接故障。
// 参数 err 为传输层或读取目录时的原始错误，可能含有凭据或地址。
// 返回值 只有白名单分类及提示的诊断，未识别的错误不自动重试。
func catalogTransportFailure(err error) *catalogFailure {
	var dns *net.DNSError
	var certificate *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var network net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return &catalogFailure{reason: "canceled", modelFailure: "DeepSeek 官方模型列表查询已取消"}
	case errors.As(err, &dns):
		return &catalogFailure{reason: "dns", modelFailure: "DeepSeek 官方模型列表 DNS 解析失败",
			retry: !dns.IsNotFound && (dns.IsTemporary || dns.IsTimeout)}
	case errors.As(err, &certificate), errors.As(err, &record), errors.As(err, &alert),
		errors.As(err, &authority), errors.As(err, &hostname), errors.As(err, &invalid):
		return &catalogFailure{reason: "tls", modelFailure: "DeepSeek 官方模型列表 TLS 握手或证书验证失败"}
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return &catalogFailure{reason: "timeout", modelFailure: "DeepSeek 官方模型列表查询超时", retry: true}
	}
	retry := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EPIPE)
	return &catalogFailure{reason: "network", modelFailure: "DeepSeek 官方模型列表网络连接异常", retry: retry}
}
