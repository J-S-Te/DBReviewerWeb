package knowledge

import (
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"grade-business/internal/access"
	"grade-business/internal/httpx"
)

// NewWikiManagement 用途 为登录后的维护人员提供同机知识管理入口，不转交浏览器凭据。
// 参数 address 为知识服务回环根地址，key 为专用维护凭据，operatorKey 为不能混用的运营者凭据。
// 返回值 受限处理器，未配置时为 nil，配置不完整或冲突时返回错误。
func NewWikiManagement(address, key, operatorKey string) (http.Handler, error) {
	if key == "" {
		return nil, nil
	}
	address = strings.TrimSuffix(address, "/")
	port, ok := strings.CutPrefix(address, "http://127.0.0.1:")
	n, err := strconv.ParseUint(port, 10, 16)
	if !ok || err != nil || n == 0 || key == operatorKey || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(key) {
		return nil, errors.New("知识维护需要同机地址与独立的 64 位小写十六进制凭据")
	}
	target, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	proxy := wikiProxy(target, key)
	mux := http.NewServeMux()
	for _, name := range []string{"app.js", "management.js", "wiki.js", "audit.js", "feedback.js", "answers.js", "style.css"} {
		mux.Handle("GET /"+name, proxy)
	}
	mux.HandleFunc("GET /manage", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "platform" {
			http.Redirect(w, r, access.WikiPrefix+"manage?platform", http.StatusSeeOther)
			return
		}
		proxy.ServeHTTP(w, r)
	})
	mux.Handle("GET /api/v1/", proxy)
	mux.HandleFunc("POST /api/v1/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Wiki-Request") != "1" {
			httpx.Error(w, 403, "invalid_request", "请从知识管理端发起操作。")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 17<<20)
		proxy.ServeHTTP(w, r)
	})
	return http.NewCrossOriginProtection().Handler(mux), nil
}

// 用途 固定下游主机和身份，只传平台校验的账号、角色与必要内容头。
// 参数 target 为本机受信 Wiki，key 为仅用于维护会话的内部凭据。
// 返回值 禁止重定向、改写 Cookie 或透传浏览器授权头的代理。
func wikiProxy(target *url.URL, key string) http.Handler {
	return &httputil.ReverseProxy{
		Transport: &http.Transport{IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 60 * time.Second},
		Rewrite: func(p *httputil.ProxyRequest) {
			actor, _ := access.Current(p.In.Context())
			p.SetURL(target)
			p.Out.Header = make(http.Header)
			p.Out.Header.Set("Authorization", "Bearer "+key)
			p.Out.Header.Set("X-KW-Account", actor.ID)
			p.Out.Header.Set("X-KW-Role", string(actor.Role))
			for _, name := range []string{"Content-Type", "X-Wiki-Request"} {
				if value := p.In.Header.Get(name); value != "" {
					p.Out.Header.Set(name, value)
				}
			}
			p.Out.Trailer = nil
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode >= 300 && resp.StatusCode < 400 {
				return errors.New("拒绝知识服务跳转")
			}
			resp.Header.Del("Set-Cookie")
			resp.Header.Del("Location")
			resp.Header.Del("Cache-Control")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			httpx.Error(w, 502, "wiki_unavailable", "暂时无法连接知识服务，请稍后重试。")
		},
	}
}
