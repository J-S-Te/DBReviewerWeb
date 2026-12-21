package filingassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
)

const (
	maxDeepReviewConcurrency = 2
	maxDeepManifestBytes     = 256 << 10
)

type deepReviewerGateway interface {
	auditComprehensive(ctx context.Context, manifest deepAuditManifest, attachments []deepAuditAttachment) (deepCheckResult, error)
}

type deepAuditAttachment struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	FileName string `json:"-"`
	Data     []byte `json:"-"`
}

type deepAuditManifest struct {
	ReviewProfile   string                `json:"reviewProfile"`
	Level           int                   `json:"level"`
	AuthorizeText   bool                  `json:"authorizeText"`
	AuthorizeImages bool                  `json:"authorizeImages"`
	Attachments     []deepAuditAttachment `json:"attachments"`
}

type deepAuditEvent struct {
	Version  int                `json:"version"`
	Type     string             `json:"type"`
	Stage    string             `json:"stage"`
	Total    int                `json:"total"`
	Coverage *deepAuditCoverage `json:"coverage"`
	Result   *deepAuditTerminal `json:"result"`
}

func deepReviewerStatus(status int) error {
	switch status {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusUnauthorized, http.StatusForbidden:
		return errDeepReviewerUnavailable
	case http.StatusGatewayTimeout:
		return errDeepReviewerTimeout
	default:
		return errDeepReviewerFailed
	}
}

func decodeDeepAuditStream(reader io.Reader, ctx context.Context) (deepCheckResult, error) {
	limited := &io.LimitedReader{R: reader, N: deepMaxStreamBytes + 1}
	decoder := json.NewDecoder(limited)
	var final *deepAuditTerminal
	for {
		var event deepAuditEvent
		err := decoder.Decode(&event)
		if err == io.EOF {
			if limited.N <= 0 || final == nil {
				return deepCheckResult{}, errDeepReviewerFailed
			}
			result, projectErr := projectDeepAudit(final)
			if projectErr != nil {
				return deepCheckResult{}, errDeepReviewerFailed
			}
			return result, nil
		}
		if err != nil {
			if limited.N <= 0 {
				return deepCheckResult{}, errDeepReviewerFailed
			}
			if isTimeoutError(err) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return deepCheckResult{}, errDeepReviewerTimeout
			}
			var syntax *json.SyntaxError
			var kind *json.UnmarshalTypeError
			if errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &syntax) || errors.As(err, &kind) {
				return deepCheckResult{}, errDeepReviewerFailed
			}
			return deepCheckResult{}, errDeepReviewerUnavailable
		}
		if limited.N <= 0 || event.Version != 1 || final != nil {
			return deepCheckResult{}, errDeepReviewerFailed
		}
		switch event.Type {
		case "progress":
			if event.Stage == "" || event.Total < 0 {
				return deepCheckResult{}, errDeepReviewerFailed
			}
		case "initial":
			if event.Coverage == nil || event.Coverage.Status == "" {
				return deepCheckResult{}, errDeepReviewerFailed
			}
		case "result":
			if event.Result == nil {
				return deepCheckResult{}, errDeepReviewerFailed
			}
			final = event.Result
		case "error":
			return deepCheckResult{}, errDeepReviewerFailed
		default:
			// 未授权模型时 usage/catalogFailure、未知事件或任何未声明的增量过程均不得发布。
			return deepCheckResult{}, errDeepReviewerFailed
		}
	}
}

// auditComprehensive 仅向固定 /v1/audits 发起 local、无文本/图像模型授权的一次性 comprehensive 审核，并逐事件受限解析。
func (client *reviewerClient) auditComprehensive(ctx context.Context, manifest deepAuditManifest, attachments []deepAuditAttachment) (deepCheckResult, error) {
	if manifest.ReviewProfile != deepReviewProfile || manifest.AuthorizeText || manifest.AuthorizeImages || manifest.Level < 0 || manifest.Level > 5 || len(attachments) == 0 || len(attachments) > 32 || len(attachments) != len(manifest.Attachments) {
		return deepCheckResult{}, errDeepReviewerFailed
	}
	select {
	case client.auditSlots <- struct{}{}:
		defer func() { <-client.auditSlots }()
	default:
		return deepCheckResult{}, errDeepReviewerUnavailable
	}
	for index := range attachments {
		if attachments[index].ID == "" || attachments[index].Kind == "" || attachments[index].FileName == "" || len(attachments[index].Data) == 0 || len(attachments[index].Data) > maxOriginalDocumentBytes || manifest.Attachments[index].ID != attachments[index].ID || manifest.Attachments[index].Kind != attachments[index].Kind {
			return deepCheckResult{}, errDeepReviewerFailed
		}
	}
	meta, err := json.Marshal(manifest)
	if err != nil || len(meta) > maxDeepManifestBytes {
		return deepCheckResult{}, errDeepReviewerFailed
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("manifest", string(meta)); err != nil {
		return deepCheckResult{}, errDeepReviewerUnavailable
	}
	for _, attachment := range attachments {
		part, err := writer.CreateFormFile(attachment.ID, attachment.FileName)
		if err != nil {
			return deepCheckResult{}, errDeepReviewerUnavailable
		}
		if _, err := part.Write(attachment.Data); err != nil {
			return deepCheckResult{}, errDeepReviewerUnavailable
		}
	}
	if err := writer.Close(); err != nil {
		return deepCheckResult{}, errDeepReviewerUnavailable
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.baseURL+"/v1/audits", &body)
	if err != nil {
		return deepCheckResult{}, errDeepReviewerUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+client.token)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Accept", "application/x-ndjson")
	request.Header.Set("X-Reviewer-Platform", "v1")
	response, err := client.auditClient.Do(request)
	if err != nil {
		if isTimeoutError(err) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return deepCheckResult{}, errDeepReviewerTimeout
		}
		return deepCheckResult{}, errDeepReviewerUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = readAssistantLimited(response.Body, maxReviewerErrorBytes)
		return deepCheckResult{}, deepReviewerStatus(response.StatusCode)
	}
	if assistantMediaType(response.Header.Get("Content-Type")) != "application/x-ndjson" {
		return deepCheckResult{}, errDeepReviewerFailed
	}
	result, err := decodeDeepAuditStream(response.Body, ctx)
	if err != nil {
		if errors.Is(err, errDeepReviewerUnavailable) && isTimeoutError(ctx.Err()) {
			return deepCheckResult{}, errDeepReviewerTimeout
		}
		return deepCheckResult{}, err
	}
	return result, nil
}
