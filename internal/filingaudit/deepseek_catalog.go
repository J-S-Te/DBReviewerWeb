package filingaudit

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	deepSeekFlashName               = "DeepSeek-V4.1-Flash"
	deepSeekModelsURL               = "https://api.deepseek.com/models"
	catalogUnavailable modelFailure = "无法读取 DeepSeek 官方模型列表，请检查连接及查询权限"
	catalogMismatch    modelFailure = "DeepSeek 官方模型列表中未找到唯一有效的 " + deepSeekFlashName + " 标识"
)

// 每个账号仅缓存指定全名对应的 ID。并发审核和客户端副本共享同一次目录读取。
type deepSeekCatalog struct {
	mu      sync.Mutex
	expires time.Time
	id      string
	err     error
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

// flashID 用途 合并并发查询，短暂缓存目录错误以避免并发窗口反复访问故障端点。
// 参数 ctx 是请求期限，client 是禁止重定向的通道客户端，key 是该通道的运行时密钥。
// 返回值 官方目录返回的模型标识，或不含密钥与响应正文的错误。
func (c *deepSeekCatalog) flashID(ctx context.Context, client *http.Client, key string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if time.Now().Before(c.expires) {
		return c.id, c.err
	}
	id, err := fetchFlashID(ctx, client, key)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	lifetime := time.Hour
	if err != nil {
		lifetime = 5 * time.Second
	}
	c.id, c.err, c.expires = id, err, time.Now().Add(lifetime)
	return id, err
}

// fetchFlashID 用途 从官方模型列表按完整名称唯一匹配，不按列表顺序或前缀猜测。
// 参数 ctx 为请求上下文，client 为通道 HTTP 客户端，key 为该通道的鉴权密钥。
// 返回值 唯一匹配的非空 ID，或固定的目录访问、格式或匹配错误。
func fetchFlashID(ctx context.Context, client *http.Client, key string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, deepSeekModelsURL, nil)
	if err != nil {
		return "", catalogUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		return "", catalogUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", catalogUnavailable
	}
	var models struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	const maxBytes = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(raw) > maxBytes || json.Unmarshal(raw, &models) != nil {
		return "", catalogUnavailable
	}
	var id string
	for _, item := range models.Data {
		if item.Name != deepSeekFlashName {
			continue
		}
		if id != "" || item.ID == "" || strings.ContainsAny(item.ID, " \r\n\t\x00") {
			return "", catalogMismatch
		}
		id = item.ID
	}
	if id == "" {
		return "", catalogMismatch
	}
	return id, nil
}
