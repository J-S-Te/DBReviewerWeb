package operator

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"grade-business/internal/access"
	"grade-business/internal/httpx"
)

// FilingWiki 仅访问同机知识库的填报主题、本地问答、本人引用和反馈。
type FilingWiki struct {
	baseURL   string
	token     string
	client    *http.Client
	principal func(context.Context) (access.Principal, bool)
}

// NewFilingWiki 用途 校验同机服务地址与专用令牌，禁止代理和自动跳转。
// 参数 baseURL 为回环地址和端口，token 为 64 位小写十六进制令牌。
// 返回值 知识服务客户端和配置错误，两项均空时返回 nil、nil 表示未启用。
func NewFilingWiki(baseURL, token string) (*FilingWiki, error) {
	if baseURL == "" && token == "" {
		return nil, nil
	}
	baseURL = strings.TrimSuffix(baseURL, "/")
	port, ok := strings.CutPrefix(baseURL, "http://127.0.0.1:")
	number, err := strconv.ParseUint(port, 10, 16)
	if !ok || err != nil || number == 0 {
		return nil, errors.New("请将 FILING_WIKI_URL 配置为 http://127.0.0.1 加有效端口")
	}
	if !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(token) {
		return nil, errors.New("请配置 64 位小写十六进制 FILING_WIKI_TOKEN")
	}
	return &FilingWiki{
		baseURL: baseURL, token: token, principal: access.Current,
		client: &http.Client{
			Timeout:       10 * time.Second,
			Transport:     &http.Transport{IdleConnTimeout: 30 * time.Second},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

var (
	wikiUUID        = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	wikiOperationID = regexp.MustCompile(`^[a-zA-Z0-9._:-]{8,100}$`)
	wikiPageKey     = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,79}$`)
)

type wikiQuestionInput struct {
	OperationID string `json:"operationId"`
	Question    string `json:"question"`
	FieldID     string `json:"fieldId,omitempty"`
}

type wikiFeedbackInput struct {
	OperationID string `json:"operationId"`
	Kind        string `json:"kind"`
	Detail      string `json:"detail"`
	PageKey     string `json:"pageKey,omitempty"`
	Revision    int    `json:"revision,omitempty"`
	ClauseID    string `json:"clauseId,omitempty"`
	ReleaseID   string `json:"releaseId,omitempty"`
}

// 用途 校验单行问题与可选字段标识。
// 参数 in 为运营者本次提问。
// 返回值 操作号、问题和字段符合知识服务限制时为真。
func (in wikiQuestionInput) valid() bool {
	return wikiOperationID.MatchString(in.OperationID) && in.Question != "" &&
		in.Question == strings.TrimSpace(in.Question) && utf8.RuneCountInString(in.Question) <= 500 &&
		!strings.ContainsFunc(in.Question, unicode.IsControl) &&
		in.FieldID == strings.TrimSpace(in.FieldID) && utf8.RuneCountInString(in.FieldID) <= 160 &&
		!strings.ContainsFunc(in.FieldID, unicode.IsControl)
}

// 用途 限制反馈类型、说明长度和可选的知识版本定位。
// 参数 in 为运营者本次反馈。
// 返回值 仅符合知识反馈契约的请求返回真。
func (in wikiFeedbackInput) valid() bool {
	switch in.Kind {
	case "no_answer", "wrong_citation", "outdated", "missing", "conflict", "other":
	default:
		return false
	}
	hasControl := strings.ContainsFunc(in.Detail, func(c rune) bool {
		return unicode.IsControl(c) && c != '\n' && c != '\t'
	})
	if hasControl || in.Detail == "" || in.Detail != strings.TrimSpace(in.Detail) ||
		utf8.RuneCountInString(in.Detail) > 500 {
		return false
	}
	return wikiOperationID.MatchString(in.OperationID) &&
		(in.PageKey == "" || wikiPageKey.MatchString(in.PageKey)) &&
		in.Revision >= 0 && in.Revision <= 1000000 && (in.Revision == 0 || in.PageKey != "") &&
		(in.ClauseID == "" || wikiUUID.MatchString(in.ClauseID)) &&
		(in.ReleaseID == "" || wikiUUID.MatchString(in.ReleaseID))
}

// 用途 复用平台的严格 JSON 校验并限制知识请求规模。
// 参数 w 为平台响应，r 为请求，input 为提问或反馈的闭合字段集。
// 返回值 输入合法时返回真，否则写入业务错误并返回假。
func decodeWiki(w http.ResponseWriter, r *http.Request, input interface{ valid() bool }) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 12<<10)
	err := httpx.Decode(w, r, input)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		httpx.Error(w, 413, "too_large", "知识请求不能超过 12 KiB。")
		return false
	}
	if err != nil || !input.valid() {
		httpx.Error(w, 400, "invalid_input", "请检查问题、反馈说明或引用信息。")
		return false
	}
	return true
}

// Register 用途 挂载平台会话保护下的固定知识接口，未启用时保留降级响应。
// 参数 f 为可选的同机知识服务，mux 为平台路由表。
// 返回值 无。
func (f *FilingWiki) Register(mux *http.ServeMux) {
	mux.HandleFunc(access.AssistantFilingTopics, f.serve)
	mux.HandleFunc(access.AssistantKnowledgeAnswers, f.serve)
	mux.HandleFunc(access.AssistantKnowledgeCitation, f.serve)
	mux.HandleFunc(access.AssistantKnowledgeFeedback, f.serve)
}

// 用途 按会话身份和固定路由构造最小知识请求，不接收浏览器指定的问答模式或身份。
// 参数 f 为同机知识服务，w 为平台响应，r 为通过权限策略的请求。
// 返回值 无，配置、权限或输入有误时只返回平台业务错误。
func (f *FilingWiki) serve(w http.ResponseWriter, r *http.Request) {
	if f == nil {
		httpx.Error(w, 503, "knowledge_disabled", "知识服务未启用，可继续填报。")
		return
	}
	actor, ok := f.principal(r.Context())
	if !ok || actor.Role != access.Operator || actor.ID == "" || actor.SubjectID == "" {
		httpx.Error(w, 403, "permission_denied", "当前账号无权访问此业务。")
		return
	}
	switch r.Pattern {
	case access.AssistantFilingTopics:
		if r.Method != http.MethodGet || r.ContentLength != 0 || r.URL.RawQuery != "" {
			httpx.Error(w, 400, "invalid_input", "填报主题不接收查询参数或草稿。")
			return
		}
		f.send(w, r, actor, "/filing-topics", nil)
	case access.AssistantKnowledgeCitation:
		id := r.PathValue("id")
		if r.Method != http.MethodGet || !wikiUUID.MatchString(id) {
			httpx.Error(w, 404, "citation_unavailable", "无法核验该引用，请重新提问。")
			return
		}
		if r.ContentLength != 0 {
			httpx.Error(w, 400, "invalid_input", "回查引用仅需引用编号。")
			return
		}
		f.send(w, r, actor, "/citations/"+id, nil)
	case access.AssistantKnowledgeAnswers:
		var input wikiQuestionInput
		if !decodeWiki(w, r, &input) {
			return
		}
		f.send(w, r, actor, "/answers", struct {
			wikiQuestionInput
			Action string `json:"action"`
			Mode   string `json:"mode"`
		}{input, "filing", "local"})
	case access.AssistantKnowledgeFeedback:
		var input wikiFeedbackInput
		if !decodeWiki(w, r, &input) {
			return
		}
		f.send(w, r, actor, "/feedback", input)
	}
}

// 用途 使用专用令牌和按账号、单位隔离的身份摘要访问同机 Wiki。
// 参数 f 为客户端，w 为平台响应，r 提供请求上下文，actor 为会话账号和单位。
// 参数 path 为已校验的 Wiki 路径，payload 为限定的业务字段，引用回查时为 nil。
// 返回值 无，上游失败时不回显内部地址、响应或凭据。
func (f *FilingWiki) send(w http.ResponseWriter, r *http.Request,
	actor access.Principal, path string, payload any,
) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			httpx.Error(w, 400, "invalid_input", "知识请求格式有误。")
			return
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, f.baseURL+"/api/v1/wiki"+path, body)
	if err != nil {
		httpx.Error(w, 503, "knowledge_unavailable", "知识服务暂不可用。")
		return
	}
	mac := hmac.New(sha256.New, []byte(f.token))
	mac.Write([]byte(actor.ID + ":" + actor.SubjectID))
	req.Header.Set("X-KW-Operator", hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("Authorization", "Bearer "+f.token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := f.client.Do(req)
	if err != nil {
		wikiError(w, 0, err)
		return
	}
	defer response.Body.Close()
	writeWikiResponse(w, response, r.Pattern)
}

// 用途 校验知识服务的状态、类型及体积，只回传完整 JSON 对象。
// 参数 w 为平台响应，response 为同机服务响应，pattern 为允许的业务路由。
// 返回值 无，超限、截断及非业务响应会转换为平台错误。
func writeWikiResponse(w http.ResponseWriter, response *http.Response, pattern string) {
	want := http.StatusOK
	if pattern == access.AssistantKnowledgeFeedback {
		want = http.StatusCreated
	}
	if response.StatusCode != want {
		wikiError(w, response.StatusCode, nil)
		return
	}
	const limit = 1 << 20
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || response.ContentLength > limit {
		wikiError(w, 0, err)
		return
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(data) > limit || !utf8.Valid(data) || !json.Valid(data) ||
		!bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		wikiError(w, 0, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(want)
	if _, err := w.Write(data); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// 用途 转换知识服务错误，避免将内部认证失败误认为平台会话过期。
// 参数 w 为平台响应，status 是下游状态码，err 是网络或读取错误。
// 返回值 无，对外仅返回可处理的业务提示。
func wikiError(w http.ResponseWriter, status int, err error) {
	switch status {
	case 400:
		httpx.Error(w, 400, "invalid_input", "请检查问题、反馈说明或引用信息。")
	case 404:
		httpx.Error(w, 404, "knowledge_not_found", "知识依据已不可用，请重新提问。")
	case 409:
		httpx.Error(w, 409, "knowledge_conflict", "知识版本或请求已变化，请重新提交。")
	case 429:
		httpx.Error(w, 429, "knowledge_busy", "知识服务请求频繁，请稍后重试。")
	default:
		if errors.Is(err, context.DeadlineExceeded) {
			httpx.Error(w, 504, "knowledge_timeout", "知识服务响应超时，请稍后重试。")
			return
		}
		httpx.Error(w, 502, "knowledge_unavailable", "知识服务暂不可用，可继续填报。")
	}
}
