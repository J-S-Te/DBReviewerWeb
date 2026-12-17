package access

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

// TestRequestInfoUsesTrustedProxyAndParsesDevice 验证审计来源 IP 只信任配置代理，并解析浏览器与终端类型。
func TestRequestInfoUsesTrustedProxyAndParsesDevice(t *testing.T) {
	service := New(nil, Options{TrustedProxy: netip.MustParseAddr("127.0.0.1")})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/x", nil)
	request.RemoteAddr = "127.0.0.1:54321"
	request.Header.Set("X-Real-IP", "203.0.113.8")
	request.Header.Set("X-Forwarded-For", "198.51.100.1")
	request.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	info := service.requestInfo(request)
	if info.ClientIP != "203.0.113.8" || info.BrowserName != "Chrome" || info.BrowserVersion != "131.0.0.0" ||
		info.OSName != "Windows 10" || info.DeviceType != "pc" {
		t.Fatalf("PC 请求信息解析错误: %+v", info)
	}
	request.RemoteAddr = "192.0.2.10:54321"
	request.Header.Set("X-Real-IP", "203.0.113.8")
	if got := service.requestInfo(request); got.ClientIP != "192.0.2.10" {
		t.Fatalf("非代理来源不应信任 X-Real-IP: %+v", got)
	}
	phones := []struct{ ua, browser, device, os string }{
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Safari", "mobile", "iOS 18.1"},
		{"Mozilla/5.0 (iPad; CPU OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Safari", "tablet", "iOS 18.1"},
		{"Googlebot/2.1 (+http://www.google.com/bot.html)", "Googlebot", "bot", ""},
	}
	for _, phone := range phones {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/x", nil)
		request.Header.Set("User-Agent", phone.ua)
		got := service.requestInfo(request)
		if got.DeviceType != phone.device || got.BrowserName != phone.browser || phone.os != "" && got.OSName != phone.os {
			t.Errorf("设备解析错误 UA=%q: %+v", phone.ua, got)
		}
	}
}
