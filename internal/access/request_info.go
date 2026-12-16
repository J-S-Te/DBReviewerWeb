package access

import (
	"context"
	"net/http"
	"strings"

	useragent "github.com/mssola/user_agent"
)

// RequestInfo 是请求入口解析出的可信客户端信息，供认证审计和系统操作审计复用。
type RequestInfo struct {
	ClientIP       string
	UserAgent      string
	BrowserName    string
	BrowserVersion string
	OSName         string
	DeviceType     string
}

type requestInfoKey struct{}

// RequestInfoFromContext 读取由认证网关在最外层解析的请求信息。
func RequestInfoFromContext(ctx context.Context) (RequestInfo, bool) {
	info, ok := ctx.Value(requestInfoKey{}).(RequestInfo)
	return info, ok
}

// withRequestInfo 将当前请求的客户端信息挂入上下文，供后续认证和审计读取。
func (s *Service) withRequestInfo(ctx context.Context, r *http.Request) context.Context {
	return context.WithValue(ctx, requestInfoKey{}, s.requestInfo(r))
}

// requestInfo 从可信代理配置和 User-Agent 解析登录来源；不信任任意客户端自报的转发头。
func (s *Service) requestInfo(r *http.Request) RequestInfo {
	raw := strings.TrimSpace(r.UserAgent())
	if len(raw) > 512 {
		raw = raw[:512]
	}
	info := RequestInfo{ClientIP: s.authSource(r), UserAgent: raw, DeviceType: "unknown"}
	if raw == "" {
		return info
	}
	parsed := useragent.New(raw)
	info.BrowserName, info.BrowserVersion = parsed.Browser()
	osInfo := parsed.OSInfo()
	info.OSName = strings.TrimSpace(strings.TrimSpace(osInfo.Name) + " " + strings.TrimSpace(osInfo.Version))
	if strings.Contains(strings.ToLower(raw), "iphone") || strings.Contains(strings.ToLower(raw), "ipad") {
		info.OSName = "iOS"
		if version := strings.TrimSpace(osInfo.Version); version != "" {
			info.OSName += " " + version
		}
	}
	info.DeviceType = deviceType(parsed, raw)
	return info
}

// deviceType 将 User-Agent 归为 PC、手机、平板或机器人，便于审计列表筛选。
func deviceType(parsed *useragent.UserAgent, raw string) string {
	if parsed.Bot() {
		return "bot"
	}
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "ipad") || strings.Contains(lower, "tablet") {
		return "tablet"
	}
	if parsed.Mobile() {
		return "mobile"
	}
	if strings.Contains(lower, "android") && !strings.Contains(lower, "mobile") {
		return "tablet"
	}
	return "pc"
}
