package filingassistant

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	assistantResourceVersionHeader = "X-Assistant-Resource-Version"
	maxAssistantRequestBytes       = 4 << 20
	maxGuideResponseBytes          = 8 << 20
	maxPreflightResponseBytes      = 8 << 20
	maxProposalResponseBytes       = 8 << 20
	maxValidationResponseBytes     = 256 << 10
	maxResourceResponseBytes       = 1 << 20
	maxGuidanceResponseBytes       = 4 << 20
	maxGuidanceRequestBytes        = 1 << 20
	maxAssistantArchiveBytes       = 64 << 20
	maxAssistantErrorBytes         = 64 << 10
)

var (
	errAssistantUnavailable    = errors.New("filing assistant unavailable")
	errAssistantTimeout        = errors.New("filing assistant timeout")
	errAssistantProtocol       = errors.New("invalid filing assistant response")
	errResourceVersionMismatch = errors.New("filing assistant resource version mismatch")
)

// assistantGateway 是平台出站到固定填报资源服务的白名单能力，不提供任意路径、请求头或代理方法。
type assistantGateway interface {
	getResources(ctx context.Context) (assistantResourceInfo, error)
	getGuides(ctx context.Context, resourceVersion string) ([]assistantGuide, error)
	runGuidanceTurn(ctx context.Context, resourceVersion string, body []byte) (guidanceTurnResponse, error)
	runPreflight(ctx context.Context, resourceVersion string, body []byte) (preflightReport, error)
	validateField(ctx context.Context, resourceVersion, fieldID, value string) (assistantFieldValidation, error)
	runExtractionProposals(ctx context.Context, resourceVersion string, body []byte) ([]byte, error)
	runExport(ctx context.Context, resourceVersion string, body []byte) (*exportArtifact, error)
}

type assistantClient struct {
	baseURL string
	token   string
	client  *http.Client
}

// exportArtifact 是已完整校验并落临时文件的 ZIP；文件名由平台生成，不信任上游文件名。
type exportArtifact struct {
	file   *os.File
	size   int64
	digest string
}

// Close 删除临时文件；调用前后不得依赖其中内容作为持久化业务记录。
func (artifact *exportArtifact) Close() {
	if artifact == nil || artifact.file == nil {
		return
	}
	name := artifact.file.Name()
	_ = artifact.file.Close()
	_ = os.Remove(name)
}

// newAssistantClient 复用固定源、服务令牌和无重定向约束；不安装 Cookie Jar，也从不复制浏览器请求头。
func newAssistantClient(baseURL, token string) assistantGateway {
	target, err := url.Parse(strings.TrimSpace(baseURL))
	credential := strings.TrimSpace(token)
	if err != nil || target.Hostname() == "" || target.User != nil || target.RawQuery != "" || target.ForceQuery ||
		target.Fragment != "" || (target.Scheme != "http" && target.Scheme != "https") ||
		credential == "" || strings.ContainsAny(credential, " \t\r\n") {
		return nil
	}
	return &assistantClient{
		baseURL: strings.TrimRight(target.String(), "/"), token: credential,
		client: &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
}

type assistantProblem struct {
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

func readAssistantLimited(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errAssistantProtocol
	}
	return data, nil
}

func assistantMediaType(header string) string {
	media, _, err := mime.ParseMediaType(header)
	if err != nil {
		return ""
	}
	return strings.ToLower(media)
}

func isTimeoutError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func assistantStatusError(status int, body []byte) error {
	var problem assistantProblem
	_ = json.Unmarshal(body, &problem)
	code := problem.Error.Code
	if (status == http.StatusConflict && code == "resource_version_mismatch") ||
		(status == http.StatusBadRequest && code == "invalid_resource_version") {
		return errResourceVersionMismatch
	}
	if status == http.StatusGatewayTimeout {
		return errAssistantTimeout
	}
	if status == http.StatusServiceUnavailable {
		return errAssistantUnavailable
	}
	return errAssistantProtocol
}

// send 只向固定服务根下的固定路径发请求；版本号经唯一请求头指定，不接收上游重定向或 Cookie。
func (client *assistantClient) send(ctx context.Context, method, path, resourceVersion string, body []byte, accept string, limit int64) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, client.baseURL+path, reader)
	if err != nil {
		return nil, errAssistantUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+client.token)
	request.Header.Set("Accept", accept)
	request.Header.Set(assistantResourceVersionHeader, resourceVersion)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.client.Do(request)
	if err != nil {
		if isTimeoutError(err) {
			return nil, errAssistantTimeout
		}
		return nil, errAssistantUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		errorBody, _ := readAssistantLimited(response.Body, maxAssistantErrorBytes)
		return nil, assistantStatusError(response.StatusCode, errorBody)
	}
	expectedMedia := "application/json"
	if accept == "application/zip" {
		expectedMedia = "application/zip"
	}
	if assistantMediaType(response.Header.Get("Content-Type")) != expectedMedia {
		return nil, errAssistantProtocol
	}
	if response.ContentLength > limit {
		return nil, errAssistantProtocol
	}
	data, err := readAssistantLimited(response.Body, limit)
	if err != nil {
		if errors.Is(err, errAssistantProtocol) {
			return nil, errAssistantProtocol
		}
		return nil, errAssistantUnavailable
	}
	return data, nil
}

var assistantResourceVersionRE = regexp.MustCompile(`^rv1-[0-9a-f]{64}$`)

// assistantResourceInfo 只接收刷新任务版本所需的公开资源标识，不保存/转发模板、提示词或配置正文。
type assistantResourceInfo struct {
	GuideVersion    string `json:"guideVersion"`
	ResourceVersion string `json:"resourceVersion"`
}

// getResources 从固定助手源读取最新资源标识，不接受调用方传入版本、查询参数或任意目标。
func (client *assistantClient) getResources(ctx context.Context) (assistantResourceInfo, error) {
	var info assistantResourceInfo
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, client.baseURL+"/v1/resources", nil)
	if err != nil {
		return info, errAssistantUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+client.token)
	request.Header.Set("Accept", "application/json")
	response, err := client.client.Do(request)
	if err != nil {
		if isTimeoutError(err) {
			return info, errAssistantTimeout
		}
		return info, errAssistantUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		errorBody, _ := readAssistantLimited(response.Body, maxAssistantErrorBytes)
		return info, assistantStatusError(response.StatusCode, errorBody)
	}
	if assistantMediaType(response.Header.Get("Content-Type")) != "application/json" || response.ContentLength > maxResourceResponseBytes {
		return info, errAssistantProtocol
	}
	data, err := readAssistantLimited(response.Body, maxResourceResponseBytes)
	if err != nil {
		if errors.Is(err, errAssistantProtocol) {
			return info, errAssistantProtocol
		}
		return info, errAssistantUnavailable
	}
	if err := json.Unmarshal(data, &info); err != nil || !assistantResourceVersionRE.MatchString(info.ResourceVersion) || info.GuideVersion == "" || len(info.GuideVersion) > 256 || strings.ContainsAny(info.GuideVersion, "\x00\r\n") {
		return assistantResourceInfo{}, errAssistantProtocol
	}
	return info, nil
}

func (client *assistantClient) getGuides(ctx context.Context, resourceVersion string) ([]assistantGuide, error) {
	data, err := client.send(ctx, http.MethodGet, "/v1/guides", resourceVersion, nil, "application/json", maxGuideResponseBytes)
	if err != nil {
		return nil, err
	}
	guides, err := parseGuides(data)
	if err != nil {
		return nil, errAssistantProtocol
	}
	return guides, nil
}

func validIssueCode(code string) bool {
	switch code {
	case "missing", "format", "invalid_option", "conflict", "level", "warning":
		return true
	}
	return false
}

func parsePreflightReport(data []byte) (preflightReport, error) {
	var report preflightReport
	if err := json.Unmarshal(data, &report); err != nil || report.Issues == nil || report.CheckedCount <= 0 || len(report.Issues) > maxCheckReportIssues {
		return preflightReport{}, errAssistantProtocol
	}
	for _, issue := range report.Issues {
		if issue.FieldID == "" || issue.Message == "" || !validIssueCode(issue.Code) || issue.SheetIndex < 0 {
			return preflightReport{}, errAssistantProtocol
		}
	}
	return report, nil
}

type assistantValidationRequest struct {
	FieldID string `json:"fieldId"`
	Value   string `json:"value"`
}

type assistantFieldValidation struct {
	FieldID  string   `json:"fieldId"`
	Valid    bool     `json:"valid"`
	Errors   []string `json:"errors"`
	Warnings []string `json:"warnings"`
}

// validateField 仅调用助手固定资源版本的本地字段规则，不传模型授权或浏览器上下文。
func (client *assistantClient) validateField(ctx context.Context, resourceVersion, fieldID, value string) (assistantFieldValidation, error) {
	if !guideIDRE.MatchString(fieldID) || len(value) > maxContentBytes {
		return assistantFieldValidation{}, errInvalidInput
	}
	body, err := json.Marshal(assistantValidationRequest{FieldID: fieldID, Value: value})
	if err != nil || len(body) > maxAssistantRequestBytes {
		return assistantFieldValidation{}, errInvalidInput
	}
	data, err := client.send(ctx, http.MethodPost, "/v1/fields/validate", resourceVersion, body, "application/json", maxValidationResponseBytes)
	if err != nil {
		return assistantFieldValidation{}, err
	}
	var result assistantFieldValidation
	if err := json.Unmarshal(data, &result); err != nil || result.FieldID != fieldID || result.Errors == nil || result.Valid && len(result.Errors) != 0 {
		return assistantFieldValidation{}, errAssistantProtocol
	}
	return result, nil
}

// runGuidanceTurn 只把已提交任务派生的状态发给固定资源版本的确定性引导计划端点；不调用模型，不接受目标或规则覆盖。
func (client *assistantClient) runGuidanceTurn(ctx context.Context, resourceVersion string, body []byte) (guidanceTurnResponse, error) {
	if len(body) == 0 || len(body) > maxGuidanceRequestBytes {
		return guidanceTurnResponse{}, errTooLarge
	}
	data, err := client.send(ctx, http.MethodPost, "/v1/guidance/turn", resourceVersion, body, "application/json", maxGuidanceResponseBytes)
	if err != nil {
		return guidanceTurnResponse{}, err
	}
	return decodeGuidanceTurnResponse(data)
}

func (client *assistantClient) runPreflight(ctx context.Context, resourceVersion string, body []byte) (preflightReport, error) {
	if len(body) > maxAssistantRequestBytes {
		return preflightReport{}, errInvalidInput
	}
	data, err := client.send(ctx, http.MethodPost, "/v1/documents/preflight", resourceVersion, body, "application/json", maxPreflightResponseBytes)
	if err != nil {
		return preflightReport{}, err
	}
	return parsePreflightReport(data)
}

// runExtractionProposals 把固定任务版本上的审核提取事实交给助手做纯内存映射，不传模型或浏览器内容。
func (client *assistantClient) runExtractionProposals(ctx context.Context, resourceVersion string, body []byte) ([]byte, error) {
	if len(body) == 0 || len(body) > 1<<20 {
		return nil, errInvalidInput
	}
	return client.send(ctx, http.MethodPost, "/v1/documents/extraction-proposals", resourceVersion, body, "application/json", maxProposalResponseBytes)
}

func (client *assistantClient) runExport(ctx context.Context, resourceVersion string, body []byte) (*exportArtifact, error) {
	if len(body) > maxAssistantRequestBytes {
		return nil, errInvalidInput
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.baseURL+"/v1/documents/export", bytes.NewReader(body))
	if err != nil {
		return nil, errAssistantUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+client.token)
	request.Header.Set("Accept", "application/zip")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(assistantResourceVersionHeader, resourceVersion)
	response, err := client.client.Do(request)
	if err != nil {
		if isTimeoutError(err) {
			return nil, errAssistantTimeout
		}
		return nil, errAssistantUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		errorBody, _ := readAssistantLimited(response.Body, maxAssistantErrorBytes)
		return nil, assistantStatusError(response.StatusCode, errorBody)
	}
	if assistantMediaType(response.Header.Get("Content-Type")) != "application/zip" || response.ContentLength > maxAssistantArchiveBytes {
		return nil, errAssistantProtocol
	}
	// 响应到临时文件而非无界内存；只有完整收件、校验摘要并持久化归档后才向浏览器流式写出。
	file, err := os.CreateTemp("", "filing-assistant-export-*.zip")
	if err != nil {
		return nil, err
	}
	cleanup := func() {
		name := file.Name()
		_ = file.Close()
		_ = os.Remove(name)
	}
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hasher), io.LimitReader(response.Body, maxAssistantArchiveBytes+1))
	if copyErr != nil {
		cleanup()
		if isTimeoutError(copyErr) {
			return nil, errAssistantTimeout
		}
		return nil, errAssistantUnavailable
	}
	if written == 0 || written > maxAssistantArchiveBytes {
		cleanup()
		return nil, errAssistantProtocol
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, err
	}
	return &exportArtifact{file: file, size: written, digest: digestHex(hasher.Sum(nil))}, nil
}
