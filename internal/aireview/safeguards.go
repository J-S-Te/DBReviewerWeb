package aireview

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	errWholeReport    = errors.New("whole report consent required")
	errSwitching      = errors.New("review route switching")
	errRouteChanged   = errors.New("review configuration changed")
	errOCRUnavailable = errors.New("OCR unavailable")
)

// stageFailure 仅允许服务端固定阶段码进入任务表。
type stageFailure struct {
	code  string
	cause error
}

func (f stageFailure) Error() string { return f.code }
func (f stageFailure) Unwrap() error { return f.cause }

// engineFailureCode 保留已分类的运行错误，不公开路径、响应正文或凭据。
func engineFailureCode(err error) string {
	var f stageFailure
	if errors.As(err, &f) {
		return f.code
	}
	return "ENGINE_FAILED"
}

// paddleClient 禁止跨地址重定向，避免将授权头或报告送往配置外的地址。
func paddleClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// checkPaddle 在新任务入队前验证已冻结的路由与鉴权健康回执，不调用推理接口。
func (e *CLIEngine) checkPaddle(ctx context.Context) error {
	if e.unchanged() != nil {
		return errRouteChanged
	}
	cfg, path, err := validatePaddleRoute(e.config.PaddleConfig)
	if err != nil {
		return errOCRUnavailable
	}
	token, err := os.ReadFile(path)
	if err != nil {
		return errOCRUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(strings.TrimSpace(cfg.URL), "/")+"/health", nil)
	if err != nil {
		return errOCRUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	resp, err := paddleClient(5 * time.Second).Do(req)
	if err != nil {
		return errOCRUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errOCRUnavailable
	}
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var health struct {
		Status string `json:"status"`
	}
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &health) != nil || health.Status != "READY" {
		return errOCRUnavailable
	}
	return nil
}

// freezeFocus 将选页作为展示偏好与原件一起冻结，不能用它缩小实际送审页数或绕过预算。
func freezeFocus(dir, raw string, total int) error {
	pages, normalized, err := ParsePages(raw, total)
	if err != nil || pages[len(pages)-1] > total {
		return ErrInput
	}
	return os.WriteFile(filepath.Join(dir, "focus-pages"), []byte(normalized), 0600)
}

// readFocus 仅接收任务范围内的展示页码，不改变完整证据与归档清单。
func readFocus(dir, whole string) ([]int, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "focus-pages"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pages, _, err := ParsePages(whole, 10000)
	if err != nil {
		return nil, err
	}
	focus, _, err := ParsePages(string(raw), len(pages))
	if err != nil || pages[len(pages)-1] != len(pages) || focus[len(focus)-1] > len(pages) {
		return nil, ErrInput
	}
	return focus, nil
}
