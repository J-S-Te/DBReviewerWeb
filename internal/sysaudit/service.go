package sysaudit

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	axaudit "github.com/axonops/audit"
	"github.com/jackc/pgx/v5/pgxpool"

	"grade-business/internal/access"
)

//go:embed taxonomy.yaml
var taxonomyYAML []byte

// Options 为系统审计的可选签名参数。
type Options struct {
	// HMACSalt 开启 AxonOps 的每输出 HMAC-SHA-256；为空时保持无签名输出。
	HMACSalt []byte
}

// Service 将系统登录与写操作写入 AxonOps 审计事件表。
type Service struct {
	auditor *axaudit.Auditor

	pool *pgxpool.Pool
	wake chan struct{}
}

// New 创建系统审计服务；taxonomy 在启动时解析，输出先写持久 outbox。
// 可选的 HMACSalt 启用每条事件 HMAC-SHA-256，便于校验落库审计未被改写。
func New(pool *pgxpool.Pool, options ...Options) (*Service, error) {
	taxonomy, err := axaudit.ParseTaxonomyYAML(taxonomyYAML)
	if err != nil {
		return nil, fmt.Errorf("系统审计 taxonomy 解析失败: %w", err)
	}
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "grade-business"
	}
	service := &Service{pool: pool, wake: make(chan struct{}, 1)}
	output := &outboxOutput{pool: pool, wake: service.wake}
	auditorOptions := []axaudit.Option{
		axaudit.WithTaxonomy(taxonomy),
		axaudit.WithAppName("grade-business"),
		axaudit.WithHost(host),
		axaudit.WithTimezone("Asia/Shanghai"),
		axaudit.WithSynchronousDelivery(),
	}
	if len(options) > 0 && len(options[0].HMACSalt) > 0 {
		auditorOptions = append(auditorOptions, axaudit.WithNamedOutput(output,
			axaudit.WithHMAC(&axaudit.HMACConfig{Enabled: true, Algorithm: auditHMACAlgorithm,
				Salt: axaudit.HMACSalt{Version: auditHMACSaltVersion, Value: append([]byte(nil), options[0].HMACSalt...)}})))
	} else {
		auditorOptions = append(auditorOptions, axaudit.WithOutputs(output))
	}
	auditor, err := axaudit.New(auditorOptions...)
	if err != nil {
		return nil, fmt.Errorf("系统审计初始化失败: %w", err)
	}
	service.auditor = auditor
	return service, nil
}

// Close 刷写并关闭审计器；由进程生命周期结束时调用。
func (s *Service) Close() error {
	if s == nil || s.auditor == nil {
		return nil
	}
	return s.auditor.Close()
}

// RecordAuth 接收 access 的身份认证审计回调并写入 auth_event。
func (s *Service) RecordAuth(ctx context.Context, event access.AuthAuditEvent) {
	if s == nil || s.auditor == nil {
		return
	}
	name := strings.TrimSpace(event.Actor.Name)
	if name == "" {
		name = "未认证"
	}
	loginAt := event.Actor.LoginAt
	if loginAt.IsZero() {
		loginAt = time.Now()
	}
	fields := axaudit.Fields{
		"action":          event.Event,
		"action_label":    authActionLabel(event.Event),
		"outcome":         event.Outcome,
		"actor_id":        event.Actor.ID,
		"actor_name":      name,
		"role":            string(event.Actor.Role),
		"target":          event.Target,
		"source_ip":       event.SourceIP,
		"user_agent":      event.UserAgent,
		"browser_name":    event.BrowserName,
		"browser_version": event.BrowserVersion,
		"os_name":         event.OSName,
		"device_type":     event.DeviceType,
		"session_id":      event.Actor.SessionID,
		"login_at":        loginAt.UTC().Format(time.RFC3339Nano),
		"city_code":       event.Actor.CityCode,
		"district":        actorDistrict(event.Actor),
	}
	if err := s.auditor.AuditEventContext(context.WithoutCancel(ctx), axaudit.NewEvent("auth_event", fields)); err != nil {
		slog.Error("系统认证审计写入失败", "event", event.Event, "error", err)
	}
}

// Middleware 用途 在访问控制通过后记录写请求和敏感读取，普通只读列表与页面访问不记。
// 参数 s 为系统审计服务。
// 返回值 包装业务处理器的中间件，记录操作结果及本次助手授权，不记录填报内容。
func (s *Service) Middleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if s == nil || s.auditor == nil || !writeMethod(r.Method) && !sensitiveRead(r.Method, r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			actor, ok := access.Current(r.Context())
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			tracked := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			start := time.Now()
			next.ServeHTTP(tracked, r)
			pattern := strings.TrimSpace(r.Pattern)
			if !writeMethod(r.Method) && !strings.HasPrefix(pattern, "GET /api/v1/") {
				return
			}
			if pattern == "" {
				pattern = r.Method + " " + r.URL.Path
			}
			label := OperationLabel(r.Method, pattern)
			info, _ := access.RequestInfoFromContext(r.Context())
			loginAt := actor.LoginAt
			if loginAt.IsZero() {
				loginAt = time.Now()
			}
			fields := axaudit.Fields{
				"action":          "http_operation",
				"action_label":    label,
				"outcome":         operationOutcome(tracked.status),
				"actor_id":        actor.ID,
				"actor_name":      actor.Name,
				"role":            string(actor.Role),
				"source_ip":       info.ClientIP,
				"user_agent":      info.UserAgent,
				"browser_name":    info.BrowserName,
				"browser_version": info.BrowserVersion,
				"os_name":         info.OSName,
				"device_type":     info.DeviceType,
				"session_id":      actor.SessionID,
				"login_at":        loginAt.UTC().Format(time.RFC3339Nano),
				"method":          r.Method,
				"path":            r.URL.Path,
				"route_pattern":   pattern,
				"status_code":     tracked.status,
				"duration_ms":     time.Since(start).Milliseconds(),
				"target":          pattern,
				"request_id":      requestID(r),
				"city_code":       actor.CityCode,
				"district":        actorDistrict(actor),
			}
			if pattern == access.AssistantAssist {
				fields["external_processing_authorized"] = access.AssistantConsent(r)
			}
			if err := s.auditor.AuditEventContext(context.WithoutCancel(r.Context()), axaudit.NewEvent("http_operation", fields)); err != nil {
				slog.Error("系统操作审计写入失败", "method", r.Method, "path", r.URL.Path, "error", err)
			}
		})
	}
}

func writeMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

// sensitiveRead 识别需要留痕的读取：导出、附件下载、原件/全文查看。
// AI 审核模块的读取不在本次统一审计范围内，保持原状。
func sensitiveRead(method, path string) bool {
	if method != http.MethodGet || strings.Contains(path, "/ai-review") {
		return false
	}
	if strings.HasPrefix(path, "/api/v1/admin/dataset/tasks/") || strings.HasSuffix(path, "/export") || strings.Contains(path, "/attachments") {
		return true
	}
	for _, suffix := range []string{"/original", "/pdf-stream", "/text", "/download", "/receipt", "/pdf"} {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

func requestID(r *http.Request) string {
	value := strings.TrimSpace(r.Header.Get("X-Request-Id"))
	if len(value) > 128 {
		value = value[:128]
	}
	return value
}

func operationOutcome(status int) string {
	switch {
	case status < 400:
		return "success"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "denied"
	default:
		return "failure"
	}
}

func actorDistrict(actor access.Principal) string {
	switch actor.Role {
	case access.Regulator:
		return actor.AreaCode
	case access.OrgAdmin, access.Operator:
		return actor.SubjectDistrict
	default:
		return ""
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

// Unwrap 让 http.ResponseController 可以访问底层写入端。
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
