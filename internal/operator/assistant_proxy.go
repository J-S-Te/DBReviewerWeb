// Package operator 提供经平台运营者会话授权的填报助手代理。
package operator

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"grade-business/internal/access"
	"grade-business/internal/httpx"
)

type AssistantProxy struct {
	baseURL  string
	apiToken string
	client   *http.Client
}

// NewAssistantProxy 用途 为固定的服务端目标构造代理，拒绝凭据随重定向外发。
// 参数 baseURL 为服务根地址，apiToken 为内部服务令牌。
// 返回值 可注册的代理，配置不完整或不合法时按未启用处理。
func NewAssistantProxy(baseURL, apiToken string) *AssistantProxy {
	p := &AssistantProxy{client: &http.Client{
		Timeout:       45 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	target, err := url.Parse(strings.TrimSpace(baseURL))
	token := strings.TrimSpace(apiToken)
	if err != nil || target.Hostname() == "" || target.User != nil || target.RawQuery != "" || target.ForceQuery ||
		target.Fragment != "" || (target.Scheme != "http" && target.Scheme != "https") ||
		token == "" || strings.ContainsAny(token, " \t\r\n") {
		return p
	}
	p.baseURL = strings.TrimRight(target.String(), "/")
	p.apiToken = token
	return p
}

// Register 用途 注册运营者权限策略识别的固定路由。
// 参数 p 为填报服务代理，mux 为随后由 access.Protect 包装的业务路由表。
// 返回值 无。
func (p *AssistantProxy) Register(mux *http.ServeMux) {
	for pattern, path := range map[string]string{
		access.AssistantGuides:    "/v1/guides",
		access.AssistantResources: "/v1/resources",
		access.AssistantValidate:  "/v1/fields/validate",
		access.AssistantAssist:    "/v1/fields/assist",
		access.AssistantPreflight: "/v1/documents/preflight",
		access.AssistantExport:    "/v1/documents/export",
		access.AssistantPreview:   "/v1/documents/preview",
		access.AssistantImport:    "/v1/documents/import",
		access.AssistantOCR:       "/v1/documents/ocr",
	} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			p.forward(w, r, pattern, path)
		})
	}
}

// 用途 将提交内容限制为单次服务允许的体积，拒绝不完整请求。
// 参数 w 为前端响应，r 为当前已认证请求，pattern 为已登记的代理路由。
// 返回值 为下游准备的请求体与是否可继续转发。
func readBody(w http.ResponseWriter, r *http.Request, pattern string) (io.Reader, bool) {
	if r.Method == http.MethodGet {
		return nil, true
	}
	limit := int64(1 << 20)
	switch pattern {
	case access.AssistantExport, access.AssistantPreview:
		limit = 4 << 20
	case access.AssistantOCR:
		limit = 2 << 20
	case access.AssistantImport:
		limit = 12 << 20
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err == nil {
		return bytes.NewReader(data), true
	}
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		httpx.Error(w, 413, "too_large", "填报请求过大，导入限 12 MiB，导出和预览限 4 MiB，图片识别限 2 MiB，其他请求限 1 MiB")
	} else {
		httpx.Error(w, 400, "invalid_body", "无法读取填报内容")
	}
	return nil, false
}

// 用途 仅转发业务字段和确认标记，隔离浏览器 Cookie、平台凭据及任意目标路径。
// 参数 p 为服务端配置，w 和 r 为同源请求响应，pattern 为固定操作，path 为固定下游路径。
// 返回值 无，失败时写入可展示的状态，取消会传递给下游。
func (p *AssistantProxy) forward(w http.ResponseWriter, r *http.Request, pattern, path string) {
	w.Header().Set("Cache-Control", "no-store")
	if p.baseURL == "" {
		httpx.JSON(w, 503, map[string]string{"error": "备案填报智能体服务未启用"})
		return
	}
	if pattern == access.AssistantAssist && !access.AssistantConsent(r) {
		httpx.Error(w, 403, "external_consent_required", "请先确认本次填报文本外发授权")
		return
	}
	body, ok := readBody(w, r, pattern)
	if !ok {
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, p.baseURL+path, body)
	if err != nil {
		httpx.Error(w, 503, "assistant_unavailable", "填报服务地址不可用")
		return
	}
	req.Header.Set("Authorization", "Bearer "+p.apiToken)
	if pattern == access.AssistantGuides || pattern == access.AssistantPreview {
		req.URL.RawQuery = r.URL.RawQuery
	}
	if pattern == access.AssistantImport {
		req.Header.Set("Content-Type", "application/octet-stream")
	} else if pattern != access.AssistantGuides {
		req.Header.Set("Content-Type", "application/json")
	}
	if pattern == access.AssistantAssist {
		req.Header.Set(access.ExternalProcessingHeader, "true")
	}
	p.relay(w, req)
}

// 用途 流式回传 JSON、PDF 或 ZIP，保留原错误状态并限制响应头范围。
// 参数 p 为固定客户端，w 为调用方响应，req 为已授权的下游请求。
// 返回值 无，开始发送后流中断时终止响应，避免把残缺 ZIP 当作完整下载。
func (p *AssistantProxy) relay(w http.ResponseWriter, req *http.Request) {
	res, err := p.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			httpx.Error(w, 504, "assistant_timeout", "备案填报智能体响应超时")
		} else {
			httpx.Error(w, 502, "assistant_unreachable", "暂时无法连接备案填报智能体")
		}
		return
	}
	defer res.Body.Close()
	for _, header := range []string{"Content-Type", "Content-Disposition", "X-Layout-Warnings"} {
		for _, value := range res.Header.Values(header) {
			w.Header().Add(header, value)
		}
	}
	w.WriteHeader(res.StatusCode)
	if _, err = io.Copy(w, res.Body); err != nil {
		slog.Warn("备案填报响应中断", "route", req.URL.Path)
		panic(http.ErrAbortHandler)
	}
}
