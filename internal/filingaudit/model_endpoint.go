package filingaudit

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
)

// ModelEndpoint 只包含可参与档案指纹的模型配置，密钥不进入配置或检查点。
type ModelEndpoint struct {
	Provider     string `json:"provider"`
	BaseURL      string `json:"base_url"`
	Model        string `json:"model"`
	JSONMode     bool   `json:"json_mode,omitempty"`
	Seed         bool   `json:"supports_seed,omitempty"`
	OmitSampling bool   `json:"omit_sampling,omitempty"`
	TokenField   string `json:"token_field,omitempty"`
}

// 模型协议负责请求字段与响应信封，授权、计量、重试与业务证据核对由共享链路执行。
type modelProtocol interface {
	encode([]byte, ModelEndpoint) ([]byte, error)
	decode(io.Reader, *Usage, string) ([]byte, error)
}
type chatCompletions struct{}
type modelRoute struct {
	endpoint ModelEndpoint
	key      string
	protocol modelProtocol
}

// newRoute 用途 解析部署方指定的 Chat Completions 路由，严格隔离供应商密钥。
// 参数 ep 为不含密钥的端点，env 为该通道的环境变量名称。
// 返回值 规范化通道或不包含配置原文的错误。
func newRoute(ep ModelEndpoint, env string) (*modelRoute, error) {
	if ep.Provider != "openai-compatible" && ep.Provider != "deepseek" {
		return nil, errors.New("不支持的模型协议")
	}
	ep.Model = strings.TrimSpace(ep.Model)
	if ep.Model == "" || strings.EqualFold(ep.Model, "off") || strings.ContainsAny(ep.Model, "\r\n\x00") {
		return nil, errors.New("模型名无效")
	}
	if ep.TokenField != "" && ep.TokenField != "max_tokens" && ep.TokenField != "max_completion_tokens" {
		return nil, errors.New("不支持的输出额度字段")
	}
	u, err := url.Parse(ep.BaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("模型端点必须是无凭据、查询串和片段的服务地址")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()) {
		return nil, errors.New("仅回环 IP 可使用 HTTP，其他模型端点须使用 HTTPS")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, "/chat/completions") {
		u.Path += "/chat/completions"
	}
	ep.BaseURL = u.String()
	key := strings.TrimSpace(os.Getenv(env))
	if key == "" || strings.ContainsAny(key, "\r\n\x00") {
		return nil, errors.New("请单独配置有效的 " + env)
	}
	return &modelRoute{ep, key, chatCompletions{}}, nil
}

// routedModel 用途 组装通用模型客户端，禁止混用旧凭据、服务地址及默认视觉模型。
// 参数 file 为已完成预算、时限和视觉区域校验的配置。
// 返回值 共享并发控制器的客户端或配置错误。
func routedModel(file deepSeekFile) (*ModelClient, error) {
	if file.Text == nil || file.APIKey != "" || file.VisionModel != "" {
		return nil, errors.New("双通道配置必须提供 text 且不得混入旧密钥或视觉模型")
	}
	text, err := newRoute(*file.Text, "REVIEW_TEXT_API_KEY")
	if err != nil {
		return nil, err
	}
	cfg := file.DeepSeekConfig
	cfg.Model = text.endpoint.Model
	cfg.BaseURL = text.endpoint.BaseURL
	cfg.Text = &text.endpoint
	var vision *modelRoute
	if cfg.IncludeImages {
		if cfg.Vision == nil {
			return nil, errors.New("开启图像核验须显式配置 vision")
		}
		vision, err = newRoute(*cfg.Vision, "REVIEW_VISION_API_KEY")
		if err != nil {
			return nil, err
		}
		cfg.Vision = &vision.endpoint
		cfg.VisionModel = vision.endpoint.Model
	}
	client := newDeepSeek(cfg, text.key)
	client.route = text
	client.visionRoute = vision
	if vision != nil && vision.key != text.key {
		client.visionCatalog = &deepSeekCatalog{}
	}
	return client, nil
}

// encode 用途 保留原始消息和多模态内容，只发送部署端明确支持的可选字段。
// 参数 body 为引擎生成的审核请求，ep 为目标模型能力。
// 返回值 实际发送的请求体或编码错误。
func (chatCompletions) encode(body []byte, ep ModelEndpoint) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return nil, modelInvalid
	}
	fields["model"], _ = json.Marshal(ep.Model)
	if ep.Provider != "deepseek" {
		delete(fields, "thinking")
		delete(fields, "reasoning_effort")
	}
	if !ep.JSONMode {
		delete(fields, "response_format")
	}
	if ep.OmitSampling {
		delete(fields, "temperature")
		delete(fields, "top_p")
	}
	if ep.Seed {
		fields["seed"] = json.RawMessage("42")
	} else {
		delete(fields, "seed")
	}
	if ep.TokenField == "max_completion_tokens" {
		fields[ep.TokenField] = fields["max_tokens"]
		delete(fields, "max_tokens")
	}
	return json.Marshal(fields)
}

// decode 用途 按 Chat Completions 信封解析模型正文、缓存用量和截断标记。
// 参数 body 为限长响应流，usage 为单次计量，key 仅用于回执脱敏。
// 返回值 已校验的响应内容或标准模型错误。
func (chatCompletions) decode(body io.Reader, usage *Usage, key string) ([]byte, error) {
	return readDeepSeekCompletion(body, usage, key)
}

// requestClient 用途 为单个请求选择路由，不改变并发执行中的其他请求。
// 参数 stage 为审核阶段，body 为原始请求。
// 返回值 请求专属客户端、实际协议负载或错误。
func (d *ModelClient) requestClient(stage string, body []byte) (*ModelClient, []byte, error) {
	if d.route == nil {
		return d, body, nil
	}
	route := d.route
	if stage == ObservingImages {
		route = d.visionRoute
		if route == nil {
			return nil, nil, modelUnavailable
		}
	}
	local := *d
	local.route = route
	if route == d.visionRoute && d.visionCatalog != nil {
		local.catalog = d.visionCatalog
	}
	local.config.Model = route.endpoint.Model
	local.endpoint = route.endpoint.BaseURL
	local.key = route.key
	wire, err := route.protocol.encode(body, route.endpoint)
	return &local, wire, err
}
