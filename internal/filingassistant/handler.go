package filingassistant

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/access"
	"grade-business/internal/httpx"
	"grade-business/internal/privacy"
)

var (
	errTooLarge        = errors.New("filing assistant request too large")
	errUnauthenticated = errors.New("filing assistant unauthenticated")
	errForbidden       = errors.New("filing assistant forbidden")
	uuidRE             = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

const (
	defaultPageSize = 20
	maximumPageSize = 100
)

// Service 持有持久化存储、可信会话读取函数和可选的固定助手出站客户端。
type Service struct {
	store               dataStore
	readHistoryMaterial historyMaterialReader
	readSubmissionPair  submissionPairReader
	principal           func(context.Context) (access.Principal, bool)
	assistant           assistantGateway
	reviewer            reviewerGateway
	deepReviewer        deepReviewerGateway
	protector           *privacy.Protector
	now                 func() time.Time
	jobMu               sync.Mutex
	jobCancels          map[string]context.CancelFunc
	importJobMu         sync.Mutex
	importJobCancels    map[string]context.CancelFunc
}

func (s *Service) currentTime() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

// WithEncryption 为填报域启用应用层信封加密；nil 保持兼容明文模式。生产启动只能由校验通过的受限密钥文件注入。
func WithEncryption(protector *privacy.Protector) Option {
	return func(service *Service) {
		service.protector = protector
		if store, ok := service.store.(*postgresStore); ok {
			store.protector = protector
		}
	}
}

// Option 只允许装配阶段注入固定资源依赖，不能由 HTTP 请求覆盖。
type Option func(*Service)

// WithAssistant 为任务版本预检与导出配置唯一可信的助手地址和内部服务令牌。
// 参数缺失或格式不合法时保持未启用，相关端点明确返回 503。
func WithAssistant(baseURL, token string) Option {
	return func(service *Service) { service.assistant = newAssistantClient(baseURL, token) }
}

// WithReviewer 为任务导入配置唯一可信的审核取证源和内部服务令牌。
// 参数缺失或格式不合法时保持未启用，导入与采纳相关端点明确返回 503。
func WithReviewer(baseURL, token string) Option {
	return func(service *Service) {
		service.reviewer = newReviewerClient(baseURL, token)
		if deep, ok := service.reviewer.(deepReviewerGateway); ok {
			service.deepReviewer = deep
		}
	}
}

// New 用途：创建运营者填报任务服务。
// 参数 pool 为已迁移的平台业务连接池，options 为服务端固定依赖。
// 返回值 可注册的 HTTP 服务。
func New(pool *pgxpool.Pool, options ...Option) *Service {
	service := &Service{store: &postgresStore{pool: pool}, principal: access.Current}
	for _, option := range options {
		if option != nil {
			option(service)
		}
	}
	return service
}

// Register 用途：注册平台业务接口，不含旧的助手代理路由。
// 参数 mux 为随后由 access.Protect 统一保护的路由表。
// 返回值 无。
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc(access.AssistantTasks, s.list)
	mux.HandleFunc(access.AssistantSubmissionCheck, s.checkSubmission)
	mux.HandleFunc(access.AssistantTaskCreate, s.create)
	mux.HandleFunc(access.AssistantTask, s.get)
	mux.HandleFunc(access.AssistantTaskSave, s.save)
	mux.HandleFunc(access.AssistantTaskVersions, s.listVersions)
	mux.HandleFunc(access.AssistantTaskVersion, s.getVersion)
	mux.HandleFunc(access.AssistantTaskRestore, s.restore)
	mux.HandleFunc(access.AssistantTaskPreflight, s.preflight)
	mux.HandleFunc(access.AssistantTaskExports, s.exports)
	mux.HandleFunc(access.AssistantTaskCheck, s.getCheck)
	mux.HandleFunc(access.AssistantTaskImportCreate, s.createImport)
	mux.HandleFunc(access.AssistantTaskImportList, s.listImportHistory)
	mux.HandleFunc(access.AssistantTaskImport, s.getImport)
	mux.HandleFunc(access.AssistantTaskImportOriginal, s.getImportOriginal)
	mux.HandleFunc(access.AssistantTaskImportApply, s.applyImport)
	mux.HandleFunc(access.AssistantTaskImportUndo, s.undoImport)
	mux.HandleFunc(access.AssistantTaskDeepCheckCreate, s.deepCheck)
	mux.HandleFunc(access.AssistantTaskDeepCheckList, s.listDeepCheckHistory)
	mux.HandleFunc(access.AssistantTaskDeepCheck, s.getDeepCheck)
	mux.HandleFunc(access.AssistantTaskHandoffCreate, s.createHandoff)
	mux.HandleFunc(access.AssistantTaskHandoff, s.getHandoff)
	mux.HandleFunc(access.AssistantTaskFactConfirm, s.confirmFact)
	mux.HandleFunc(access.AssistantTaskRefreshResourceVersion, s.refreshResourceVersion)
	mux.HandleFunc(access.AssistantTaskGuidanceTurn, s.guidanceTurn)
	mux.HandleFunc(access.AssistantTaskUnarchive, s.unarchiveTask)
	mux.HandleFunc(access.AssistantTaskDeepCheckCompare, s.compareDeepChecks)
	mux.HandleFunc(access.AssistantTaskDeepCheckJobCreate, s.createDeepCheckJob)
	mux.HandleFunc(access.AssistantTaskDeepCheckJobList, s.listDeepCheckJobs)
	mux.HandleFunc(access.AssistantTaskDeepCheckJob, s.getDeepCheckJob)
	mux.HandleFunc(access.AssistantTaskDeepCheckJobCancel, s.cancelDeepCheckJob)
	mux.HandleFunc(access.AssistantTaskFormalLinkCreate, s.createFormalLink)
	mux.HandleFunc(access.AssistantTaskFormalLinkList, s.listFormalLinks)
	mux.HandleFunc(access.AssistantTaskImportJobCreate, s.createImportJob)
	mux.HandleFunc(access.AssistantTaskImportJobList, s.listImportJobs)
	mux.HandleFunc(access.AssistantTaskImportJob, s.getImportJob)
	mux.HandleFunc(access.AssistantTaskImportJobCancel, s.cancelImportJob)
	mux.HandleFunc(access.AssistantTaskExportDownload, s.downloadExportArchive)
}

// actor 只信任权限上下文中的会话身份；任务所属单位与所有者不从请求体或查询读取。
func (s *Service) actor(ctx context.Context) (accountID, unitID string, err error) {
	if s.principal == nil {
		return "", "", errUnauthenticated
	}
	actor, ok := s.principal(ctx)
	if !ok || strings.TrimSpace(actor.ID) == "" {
		return "", "", errUnauthenticated
	}
	if actor.Role != access.Operator || strings.TrimSpace(actor.SubjectID) == "" {
		return "", "", errForbidden
	}
	return strings.TrimSpace(actor.ID), strings.TrimSpace(actor.SubjectID), nil
}

// readObject 读取有上限的单个 JSON 对象；不把畸形内容或解析器消息返回给客户端。
func readObject(w http.ResponseWriter, r *http.Request) (map[string]any, error) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return nil, errInvalidInput
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, errTooLarge
		}
		return nil, errInvalidInput
	}
	return parseJSONObject(data)
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "create", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "create", errInvalidInput)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "create", err)
		return
	}
	if onlyKeys(body, "operationId", "title", "content", "resourceVersion") != nil {
		s.writeError(w, "create", errInvalidInput)
		return
	}
	operationRaw, err := explicitString(body, "operationId")
	if err != nil {
		s.writeError(w, "create", err)
		return
	}
	operationID, err := normalizeOperationID(operationRaw)
	if err != nil {
		s.writeError(w, "create", err)
		return
	}
	titleRaw, err := explicitString(body, "title")
	if err != nil {
		s.writeError(w, "create", err)
		return
	}
	title, err := normalizeTitle(titleRaw)
	if err != nil {
		s.writeError(w, "create", err)
		return
	}
	versionRaw, err := explicitString(body, "resourceVersion")
	if err != nil {
		s.writeError(w, "create", err)
		return
	}
	resourceVersion, err := normalizeResourceVersion(versionRaw)
	if err != nil {
		s.writeError(w, "create", err)
		return
	}
	contentRaw, exists := body["content"]
	if !exists {
		s.writeError(w, "create", errInvalidInput)
		return
	}
	_, content, digest, err := normalizeContent(contentRaw)
	if err != nil {
		s.writeError(w, "create", err)
		return
	}
	fingerprint := requestFingerprint{Action: actionCreate, Title: title, ResourceVersion: resourceVersion, ContentDigest: digestHex(digest[:])}
	requestDigest, err := requestDigest(fingerprint)
	if err != nil {
		s.writeError(w, "create", err)
		return
	}
	receipt, err := s.store.create(r.Context(), unitID, ownerID, createCommand{
		OperationID: operationID, Title: title, Content: content, ContentDigest: digest, ResourceVersion: resourceVersion, RequestDigest: requestDigest,
	})
	if err != nil {
		s.writeError(w, "create", err)
		return
	}
	httpx.JSON(w, http.StatusCreated, receipt)
}

type taskPage struct {
	Items      []TaskSummary `json:"items"`
	NextCursor string        `json:"nextCursor,omitempty"`
}

type revisionPage struct {
	Items []RevisionSummary `json:"items"`
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	// 列表必须同时使用账号与单位，不能只按单位列出同单位其他人的草稿。
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "list", err)
		return
	}
	limit, after, err := parseListQuery(r.URL.RawQuery)
	if err != nil {
		s.writeError(w, "list", err)
		return
	}
	items, next, err := s.store.list(r.Context(), unitID, ownerID, limit, after)
	if err != nil {
		s.writeError(w, "list", err)
		return
	}
	page := taskPage{Items: items}
	if next != nil {
		page.NextCursor = encodeCursor(*next)
	}
	httpx.JSON(w, http.StatusOK, page)
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "get", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "get", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "get", errNotFound)
		return
	}
	detail, err := s.store.get(r.Context(), unitID, ownerID, taskID)
	if err != nil {
		s.writeError(w, "get", err)
		return
	}
	httpx.JSON(w, http.StatusOK, detail)
}

func (s *Service) save(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "save", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "save", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "operationId", "content", "source", "changeSummary", "resourceVersion") != nil {
		s.writeError(w, "save", errInvalidInput)
		return
	}
	expectedRaw, ok := body["expectedRevision"]
	if !ok {
		s.writeError(w, "save", errInvalidInput)
		return
	}
	expectedRevision, err := positiveInteger(expectedRaw)
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	operationRaw, err := explicitString(body, "operationId")
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	operationID, err := normalizeOperationID(operationRaw)
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	sourceRaw, err := explicitString(body, "source")
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	source, err := normalizeSource(sourceRaw)
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	summary := ""
	if summaryRaw, present := body["changeSummary"]; present {
		text, ok := summaryRaw.(string)
		if !ok {
			s.writeError(w, "save", errInvalidInput)
			return
		}
		if summary, err = normalizeSummary(text); err != nil {
			s.writeError(w, "save", err)
			return
		}
	}
	versionRaw, err := explicitString(body, "resourceVersion")
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	resourceVersion, err := normalizeResourceVersion(versionRaw)
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	contentRaw, exists := body["content"]
	if !exists {
		s.writeError(w, "save", errInvalidInput)
		return
	}
	_, content, digest, err := normalizeContent(contentRaw)
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	fingerprint := requestFingerprint{Action: actionSave, TaskID: taskID, ExpectedRevision: expectedRevision, Source: source, ChangeSummary: summary, ResourceVersion: resourceVersion, ContentDigest: digestHex(digest[:])}
	requestDigest, err := requestDigest(fingerprint)
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	receipt, err := s.store.save(r.Context(), unitID, ownerID, saveCommand{
		TaskID: taskID, ExpectedRevision: expectedRevision, OperationID: operationID, Content: content, ContentDigest: digest,
		Source: source, ChangeSummary: summary, ResourceVersion: resourceVersion, RequestDigest: requestDigest,
	})
	if err != nil {
		s.writeError(w, "save", err)
		return
	}
	httpx.JSON(w, http.StatusOK, receipt)
}

func (s *Service) restore(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "restore", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "restore", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "restore", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "restore", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "operationId", "fromRevision") != nil {
		s.writeError(w, "restore", errInvalidInput)
		return
	}
	expectedRaw, ok := body["expectedRevision"]
	if !ok {
		s.writeError(w, "restore", errInvalidInput)
		return
	}
	expectedRevision, err := positiveInteger(expectedRaw)
	if err != nil {
		s.writeError(w, "restore", err)
		return
	}
	fromRaw, ok := body["fromRevision"]
	if !ok {
		s.writeError(w, "restore", errInvalidInput)
		return
	}
	fromRevision, err := positiveInteger(fromRaw)
	if err != nil {
		s.writeError(w, "restore", err)
		return
	}
	operationRaw, err := explicitString(body, "operationId")
	if err != nil {
		s.writeError(w, "restore", err)
		return
	}
	operationID, err := normalizeOperationID(operationRaw)
	if err != nil {
		s.writeError(w, "restore", err)
		return
	}
	fingerprint := requestFingerprint{Action: actionRestore, TaskID: taskID, ExpectedRevision: expectedRevision, FromRevision: fromRevision}
	requestDigest, err := requestDigest(fingerprint)
	if err != nil {
		s.writeError(w, "restore", err)
		return
	}
	receipt, err := s.store.restore(r.Context(), unitID, ownerID, restoreCommand{
		TaskID: taskID, ExpectedRevision: expectedRevision, FromRevision: fromRevision, OperationID: operationID, RequestDigest: requestDigest,
	})
	if err != nil {
		s.writeError(w, "restore", err)
		return
	}
	httpx.JSON(w, http.StatusOK, receipt)
}

func (s *Service) listVersions(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "versions", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "versions", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "versions", errNotFound)
		return
	}
	items, err := s.store.listRevisions(r.Context(), unitID, ownerID, taskID)
	if err != nil {
		s.writeError(w, "versions", err)
		return
	}
	httpx.JSON(w, http.StatusOK, revisionPage{Items: items})
}

func (s *Service) getVersion(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "version", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "version", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "version", errNotFound)
		return
	}
	revision, err := strconv.ParseInt(r.PathValue("revision"), 10, 64)
	if err != nil || revision <= 0 {
		s.writeError(w, "version", errNotFound)
		return
	}
	detail, err := s.store.getRevision(r.Context(), unitID, ownerID, taskID, revision)
	if err != nil {
		s.writeError(w, "version", err)
		return
	}
	httpx.JSON(w, http.StatusOK, detail)
}

func pathTaskID(r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !uuidRE.MatchString(id) {
		return "", false
	}
	return strings.ToLower(id), true
}

func parseListQuery(raw string) (int, *listPosition, error) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return 0, nil, errInvalidInput
	}
	for key, values := range query {
		if (key != "cursor" && key != "limit") || len(values) != 1 {
			return 0, nil, errInvalidInput
		}
	}
	limit := defaultPageSize
	if values, ok := query["limit"]; ok {
		parsed, err := strconv.Atoi(values[0])
		if err != nil || parsed < 1 || parsed > maximumPageSize || strconv.Itoa(parsed) != values[0] {
			return 0, nil, errInvalidInput
		}
		limit = parsed
	}
	var after *listPosition
	if values, ok := query["cursor"]; ok {
		position, err := decodeCursor(values[0])
		if err != nil {
			return 0, nil, errInvalidInput
		}
		after = &position
	}
	return limit, after, nil
}

func encodeCursor(position listPosition) string {
	value := position.UpdatedAt.UTC().Format(time.RFC3339Nano) + "|" + strings.ToLower(position.ID)
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

func decodeCursor(encoded string) (listPosition, error) {
	var position listPosition
	if encoded == "" || len(encoded) > 256 {
		return position, errInvalidInput
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(raw) > 180 {
		return position, errInvalidInput
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 2 || !uuidRE.MatchString(parts[1]) {
		return position, errInvalidInput
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return position, errInvalidInput
	}
	position.UpdatedAt = updatedAt
	position.ID = strings.ToLower(parts[1])
	return position, nil
}

type revisionConflictResponse struct {
	Code            string    `json:"code"`
	Message         string    `json:"message"`
	CurrentRevision int64     `json:"currentRevision"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

type undoConflictResponse struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Conflicts []fieldLocator `json:"conflicts"`
}

// writeError 只输出白名单错误结构。版本冲突只附带当前修订号与更新时间，不泄露任务内容、标题或归属。
func (s *Service) writeError(w http.ResponseWriter, operation string, err error) {
	var conflict *revisionConflict
	if errors.As(err, &conflict) {
		httpx.JSON(w, http.StatusConflict, revisionConflictResponse{
			Code: "revision_conflict", Message: "任务已被更新，请合并后再保存。",
			CurrentRevision: conflict.CurrentRevision, UpdatedAt: conflict.UpdatedAt,
		})
		return
	}
	var quotaBlocked *quotaExceeded
	if errors.As(err, &quotaBlocked) {
		httpx.JSON(w, http.StatusConflict, quotaExceededResponse{Code: "quota_exceeded", Message: quotaMessage(quotaBlocked.Dimension),
			Dimension: quotaBlocked.Dimension, Limit: quotaBlocked.Limit})
		return
	}
	if errors.Is(err, errImportJobNotCancellable) {
		httpx.Error(w, http.StatusConflict, "job_not_cancellable", "该导入作业已结束，不能再取消。")
		return
	}
	if errors.Is(err, errFormalLinkExists) {
		httpx.Error(w, http.StatusConflict, "link_exists", "该任务对象已关联其他正式办件；本接口不静默替换，请先解除或明确核对现有链接。")
		return
	}
	if errors.Is(err, errDeepCheckJobNotCancellable) {
		httpx.Error(w, http.StatusConflict, "job_not_cancellable", "该深度自查作业已结束，不能再取消。")
		return
	}
	var undoBlocked *undoConflict
	if errors.As(err, &undoBlocked) {
		conflicts := undoBlocked.Fields
		if conflicts == nil {
			conflicts = []fieldLocator{}
		}
		httpx.JSON(w, http.StatusConflict, undoConflictResponse{Code: "undo_conflict",
			Message: "部分目标字段在采纳后已被修改，未撤销本批，请先核对差异。", Conflicts: conflicts})
		return
	}
	switch {
	case errors.Is(err, errUnauthenticated):
		httpx.Error(w, http.StatusUnauthorized, "authentication_required", "请登录后再办理。")
	case errors.Is(err, errForbidden):
		httpx.Error(w, http.StatusForbidden, "permission_denied", "当前账号无权访问此业务。")
	case errors.Is(err, errTooLarge):
		httpx.Error(w, http.StatusRequestEntityTooLarge, "too_large", "填报任务内容过大。")
	case errors.Is(err, errUnknownFact):
		httpx.Error(w, http.StatusBadRequest, "unknown_fact", "当前资源版本未发布所选统一事实，未写入任何字段。")
	case errors.Is(err, errFactValueInvalid):
		httpx.Error(w, http.StatusBadRequest, "invalid_fact_value", "输入值未通过该统一事实组内字段的本地校验，未写入任何字段，原值未修正。")
	case errors.Is(err, errInvalidInput), errors.Is(err, errInvalidDraftContent):
		httpx.Error(w, http.StatusBadRequest, "invalid_input", "请检查提交的任务内容和字段。")
	case errors.Is(err, errResourceVersionMismatch):
		httpx.Error(w, http.StatusConflict, "resource_version_mismatch", "填报资源版本已更新，请重新核对任务资源版本后再试。")
	case errors.Is(err, errTaskArchived):
		httpx.Error(w, http.StatusConflict, "task_archived", "任务已归档，当前处于只读状态；请先在恢复窗口内恢复任务后再写入。")
	case errors.Is(err, errTaskNotArchived):
		httpx.Error(w, http.StatusConflict, "task_not_archived", "任务当前未归档，无需恢复。")
	case errors.Is(err, errRestoreWindowExpired):
		httpx.Error(w, http.StatusConflict, "restore_window_expired", "任务已超过30天恢复窗口，当前不能通过此入口恢复；未修改任务或删除任何记录。")
	case errors.Is(err, errSkipNotAllowed):
		httpx.Error(w, http.StatusConflict, "skip_not_allowed", "仅已存档预检确认的无效选框可以排除，请重新预检后再导出。")
	case errors.Is(err, errAssistantUnavailable):
		httpx.Error(w, http.StatusServiceUnavailable, "assistant_unavailable", "填报资源服务暂时不可用，请稍后重试。")
	case errors.Is(err, errAssistantTimeout):
		httpx.Error(w, http.StatusGatewayTimeout, "assistant_timeout", "填报资源服务响应超时，请稍后重试。")
	case errors.Is(err, errAssistantProtocol):
		httpx.Error(w, http.StatusBadGateway, "assistant_failed", "填报资源服务返回异常，请稍后重试。")
	case errors.Is(err, errDeepReviewerUnavailable):
		httpx.Error(w, http.StatusServiceUnavailable, "reviewer_unavailable", "审核服务暂时不可用，无法完成深度自查。本次未保存检查记录。")
	case errors.Is(err, errDeepReviewerTimeout):
		httpx.Error(w, http.StatusGatewayTimeout, "reviewer_timeout", "审核服务响应超时，无法完成深度自查。本次未保存检查记录。")
	case errors.Is(err, errDeepReviewerFailed), errors.Is(err, errDeepAuditProtocol):
		httpx.Error(w, http.StatusBadGateway, "reviewer_failed", "审核服务返回异常或无效的深度自查结果。本次未保存检查记录。")
	case errors.Is(err, errFilingDecryption), errors.Is(err, errFilingEncryption):
		httpx.Error(w, http.StatusServiceUnavailable, "storage_unavailable", "填报加密数据无法安全处理，请核对服务密钥配置或联系管理员。")
	case errors.Is(err, errReviewerNotConfigured):
		httpx.Error(w, http.StatusServiceUnavailable, "reviewer_unavailable", "审核取证服务未配置，暂时不能导入或采纳材料。")
	case errors.Is(err, errReviewerBusy):
		httpx.Error(w, http.StatusTooManyRequests, "extraction_busy", "审核取证服务繁忙，请稍后重试。本次未生成候选。")
	case errors.Is(err, errExtractionUnavailable):
		httpx.Error(w, http.StatusServiceUnavailable, "extraction_unavailable", "审核取证服务暂时不可用，请稍后重试。本次未生成候选。")
	case errors.Is(err, errExtractionTimeout):
		httpx.Error(w, http.StatusGatewayTimeout, "extraction_timeout", "审核取证服务响应超时，请稍后重试。本次未生成候选。")
	case errors.Is(err, errExtractionFailed):
		httpx.Error(w, http.StatusBadGateway, "extraction_failed", "审核取证服务返回异常，无法生成候选。")
	case errors.Is(err, errInvalidDocument):
		httpx.Error(w, http.StatusBadRequest, "invalid_document", "请上传有效的单个 DOCX 原件，且不超过 20 MiB。")
	case errors.Is(err, errImportStale):
		httpx.Error(w, http.StatusConflict, "import_stale", "任务已产生新修订，该导入的候选已过期，请对当前版本重新提取。")
	case errors.Is(err, errSelectionNotReady):
		httpx.Error(w, http.StatusConflict, "selection_not_ready", "只能采纳状态为 ready 且具有明确字段和值的候选，请重新核对。")
	case errors.Is(err, errSelectionConflict):
		httpx.Error(w, http.StatusConflict, "selection_conflict", "所选候选不属于当前任务对象，或目标字段重复冲突，整批未写入。")
	case errors.Is(err, errSheetRequired):
		httpx.Error(w, http.StatusConflict, "sheet_required", "请为数据项候选明确选择当前对象的合法表六。")
	case errors.Is(err, errNothingToUndo):
		httpx.Error(w, http.StatusConflict, "nothing_to_undo", "该导入没有可撤销的采纳批次。")
	case errors.Is(err, errOperationConflict):
		httpx.Error(w, http.StatusConflict, "operation_conflict", "该操作编号已用于不同请求。")
	case errors.Is(err, errExportRequired):
		httpx.Error(w, http.StatusConflict, "export_required", "当前修订和对象尚无同版本的成功导出归档，请先成功导出后再冻结送审清单。")
	case errors.Is(err, errExportArchiveUnavailable):
		httpx.Error(w, http.StatusNotFound, "export_archive_unavailable", "该导出未保留可下载的ZIP归档。")
	case errors.Is(err, errNotFound), errors.Is(err, errRevisionNotFound):
		httpx.Error(w, http.StatusNotFound, "not_found", "记录不存在。")
	default:
		slog.Error("填报任务持久化失败", "operation", operation, "error_type", fmt.Sprintf("%T", err))
		httpx.Error(w, http.StatusServiceUnavailable, "storage_unavailable", "暂时无法保存或读取填报任务，请稍后重试。")
	}
}
