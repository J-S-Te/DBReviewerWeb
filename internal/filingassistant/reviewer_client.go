package filingassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	maxReviewerExtractionResponseBytes = 1 << 20
	maxReviewerErrorBytes              = 64 << 10
	maxReviewerConcurrency             = 4
)

var (
	errReviewerBusy          = errors.New("reviewer extraction busy")
	errExtractionUnavailable = errors.New("reviewer extraction unavailable")
	errExtractionTimeout     = errors.New("reviewer extraction timeout")
	errExtractionFailed      = errors.New("reviewer extraction failed")
	errInvalidDocument       = errors.New("invalid original document")
	importObjectHintPattern  = regexp.MustCompile(`^object:[0-9]{1,6}$`)
)

// reviewerGateway 只提供一次性只读取证，不接受审核、审批、回执或任意目标地址。
type reviewerGateway interface {
	extract(ctx context.Context, materialKind, fileName string, original []byte, objectRef, objectName string) (reviewerExtractionResult, error)
}

type reviewerExtractionResult struct {
	Raw              []byte
	ReviewerRevision string
}

type reviewerClient struct {
	baseURL     string
	token       string
	client      *http.Client
	slots       chan struct{}
	auditClient *http.Client
	auditSlots  chan struct{}
}

// newReviewerClient 只接受固定 HTTP(S) 源和内部服务令牌；不安装 Cookie Jar，也不跟随重定向。
func newReviewerClient(baseURL, token string) reviewerGateway {
	target, err := url.Parse(strings.TrimSpace(baseURL))
	credential := strings.TrimSpace(token)
	if err != nil || target.Hostname() == "" || target.User != nil || target.RawQuery != "" || target.ForceQuery ||
		target.Fragment != "" || (target.Scheme != "http" && target.Scheme != "https") ||
		credential == "" || strings.ContainsAny(credential, " \t\r\n") {
		return nil
	}
	return &reviewerClient{
		baseURL: strings.TrimRight(target.String(), "/"), token: credential,
		client: &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		slots: make(chan struct{}, maxReviewerConcurrency),
		auditClient: &http.Client{Timeout: deepCheckOperationTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		auditSlots: make(chan struct{}, maxDeepReviewConcurrency),
	}
}

// reviewerRequest 是 extraction.v1 的唯一受支持请求外壳；objectHints 只是所选对象的宿主线索。
type reviewerRequest struct {
	ContractVersion string               `json:"contractVersion"`
	MaterialKind    string               `json:"materialKind"`
	FormatScope     string               `json:"formatScope"`
	ObjectHints     []reviewerObjectHint `json:"objectHints,omitempty"`
}

type reviewerObjectHint struct {
	Ref  string `json:"ref"`
	Name string `json:"name,omitempty"`
}

func reviewerStatusError(status int) error {
	switch status {
	case http.StatusTooManyRequests:
		return errReviewerBusy
	case http.StatusServiceUnavailable:
		return errExtractionUnavailable
	case http.StatusGatewayTimeout:
		return errExtractionTimeout
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		return errInvalidDocument
	default:
		return errExtractionFailed
	}
}

// extract 将原件和受控参数组成 multipart；令牌只放在平台到审核服务的出站头，不写入日志或响应。
func (client *reviewerClient) extract(ctx context.Context, materialKind, fileName string, original []byte, objectRef, objectName string) (reviewerExtractionResult, error) {
	var empty reviewerExtractionResult
	if len(original) == 0 || len(original) > maxOriginalDocumentBytes || !importMaterialKinds[materialKind] || !importObjectHintPattern.MatchString(objectRef) {
		return empty, errInvalidDocument
	}
	select {
	case client.slots <- struct{}{}:
		defer func() { <-client.slots }()
	default:
		return empty, errReviewerBusy
	}
	requestParameters, err := json.Marshal(reviewerRequest{ContractVersion: importExtractionContract, MaterialKind: materialKind,
		FormatScope: importExtractionFormat, ObjectHints: []reviewerObjectHint{{Ref: objectRef, Name: objectName}}})
	if err != nil || len(requestParameters) > maxImportRequestPartBytes {
		return empty, errInvalidDocument
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("request", string(requestParameters)); err != nil {
		return empty, errExtractionFailed
	}
	part, err := writer.CreateFormFile("original", fileName)
	if err != nil {
		return empty, errExtractionFailed
	}
	if _, err := part.Write(original); err != nil {
		return empty, errExtractionFailed
	}
	if err := writer.Close(); err != nil {
		return empty, errExtractionFailed
	}
	if body.Len() > maxImportMultipartBytes {
		return empty, errInvalidDocument
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, client.baseURL+"/v1/extractions", bytes.NewReader(body.Bytes()))
	if err != nil {
		return empty, errExtractionUnavailable
	}
	httpRequest.Header.Set("Authorization", "Bearer "+client.token)
	httpRequest.Header.Set("Content-Type", writer.FormDataContentType())
	httpRequest.Header.Set("Accept", "application/json")
	response, err := client.client.Do(httpRequest)
	if err != nil {
		if isTimeoutError(err) {
			return empty, errExtractionTimeout
		}
		return empty, errExtractionUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = readAssistantLimited(response.Body, maxReviewerErrorBytes)
		return empty, reviewerStatusError(response.StatusCode)
	}
	if assistantMediaType(response.Header.Get("Content-Type")) != "application/json" {
		return empty, errExtractionFailed
	}
	if response.ContentLength > maxReviewerExtractionResponseBytes {
		return empty, errExtractionFailed
	}
	raw, err := readAssistantLimited(response.Body, maxReviewerExtractionResponseBytes)
	if err != nil {
		if errors.Is(err, errAssistantProtocol) {
			return empty, errExtractionFailed
		}
		if isTimeoutError(err) {
			return empty, errExtractionTimeout
		}
		return empty, errExtractionUnavailable
	}
	revision := strings.TrimSpace(response.Header.Get("X-Reviewer-Revision"))
	if len(revision) > 256 || strings.ContainsAny(revision, "\x00\r\n") {
		return empty, errExtractionFailed
	}
	return reviewerExtractionResult{Raw: raw, ReviewerRevision: revision}, nil
}
