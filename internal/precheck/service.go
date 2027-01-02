package precheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"grade-business/internal/access"
	"grade-business/internal/filingcontract"
	"grade-business/internal/filingpolicy"
	"grade-business/internal/httpx"
	"grade-business/internal/jobqueue"
)

var ErrNotFound = errors.New("precheck filing or job not found")
var errPrecheckInProgress = errors.New("existing precheck is already running")
var errPrecheckEnded = errors.New("precheck already ended")
var errResumeTimedOutReview = errors.New("备案审核超时，等待自动续审")
var errResumeTimedOutAIReview = errors.New("模型审核超时，需要自动续审")
var errResumeIncompleteReview = errors.New("部分审核项正在等待自动补审")

const maxPrecheckAttempts = jobqueue.DefaultMaxAttempts
const modelTimeoutRetryDelay = 15 * time.Second
const maxAITimeoutsWithoutProgress = 3

var precheckQueue = jobqueue.Table{
	Name: "filing_prechecks", Key: "id", EnqueuedAt: "created_at", Partition: "filing_id",
}

var expirePrechecksSQL = precheckQueue.ExpireSQL(`,failure='处理超时，可以重新发起预审',
	finished_at=clock_timestamp(),progress_stage='',progress_started_at=NULL,progress_observed_at=NULL,
	resume_wait_started_at=NULL,resume_wait_duration_ms=` + settledResumeWaitSQL + `,
	stage_durations_ms=` + stageDurationsThroughSQL("progress_observed_at"))

var claimPrecheckUpdate = `,progress_stage='materials',
	progress_started_at=clock_timestamp(),progress_observed_at=clock_timestamp(),
	fallback_reason=CASE WHEN j.visual_recheck IS NULL THEN '' ELSE j.fallback_reason END,
	resume_wait_started_at=NULL,resume_wait_duration_ms=` + settledResumeWaitSQL + `,
	stage_durations_ms=` + stageDurationsThroughSQL("progress_observed_at") + ` || ` + firstQueueDurationSQL

const claimPrecheckFields = `j.id::text,j.filing_id::text,j.revision,j.claim_token::text,j.materials,j.policy_rules,
	 j.policy_version,j.force_ai,j.stage_durations_ms,j.ai_timeouts_without_progress,j.visual_recheck,j.unit_fingerprint,j.attempt,
	 COALESCE(j.authorized_by,'')<>'',j.target_images_authorized,
	 COALESCE(j.pdf_authorized_by,'')<>'',j.ocr_authorized,j.check_profile`

var claimPrecheckSQL = precheckQueue.ClaimSQL(claimPrecheckUpdate, claimPrecheckFields)

const currentPrecheckClaim = `WHERE id=$1 AND claim_token=$2 AND ` + jobqueue.ActiveLeaseSQL

// 与人工复核采用相同的锁顺序，先锁备案，再核对规则和保存批次。
const filingIndustryCandidate = `SELECT true FROM filing_material_policy
	WHERE singleton AND version=$3 AND EXISTS (
		SELECT 1 FROM business_cases WHERE id=$1 AND kind='filing' AND material_revision=$2
		AND discarded_at IS NULL AND industry_type='' FOR NO KEY UPDATE
	) FOR SHARE`

type Material = filingpolicy.Material
type Snapshot struct {
	Revision  int64
	Materials []Material
}
type Source func(context.Context, string) (Snapshot, error)

type Finding struct {
	RuleID       string `json:"ruleId"`
	Message      string `json:"message"`
	AttachmentID string `json:"attachmentId,omitempty"`
}
type Job struct {
	ID                   string                          `json:"id"`
	Status               string                          `json:"status"`
	Stale                bool                            `json:"stale"`
	Findings             []Finding                       `json:"findings,omitempty"`
	Checks               []filingcontract.Result         `json:"checks,omitempty"`
	Source               string                          `json:"checkSource,omitempty"`
	Fallback             string                          `json:"fallbackReason,omitempty"`
	Failure              string                          `json:"failure,omitempty"`
	Stage                string                          `json:"progressStage,omitempty"`
	PreparingMaterials   bool                            `json:"preparingMaterials,omitempty"`
	QueueReason          string                          `json:"queueReason,omitempty"`
	QueueAhead           *int                            `json:"queueAhead,omitempty"`
	ReviewStages         []ReviewStage                   `json:"reviewStages,omitempty"`
	StageDurationsMS     map[string]int64                `json:"stageDurationsMs,omitempty"`
	StageStartedAt       *time.Time                      `json:"stageStartedAt,omitempty"`
	CreatedAt            *time.Time                      `json:"createdAt,omitempty"`
	PDFAuthorizedBy      string                          `json:"pdfAuthorizedBy,omitempty"`
	PDFAuthorizedAt      *time.Time                      `json:"pdfAuthorizedAt,omitempty"`
	OCRAuthorized        bool                            `json:"ocrAuthorized,omitempty"`
	AuthorizedBy         string                          `json:"authorizedBy,omitempty"`
	AuthorizedAt         *time.Time                      `json:"authorizedAt,omitempty"`
	FinishedAt           *time.Time                      `json:"finishedAt,omitempty"`
	ObservedAt           *time.Time                      `json:"observedAt,omitempty"`
	ResumeWaitStartedAt  *time.Time                      `json:"resumeWaitStartedAt,omitempty"`
	ResumeWaitDurationMS *int64                          `json:"resumeWaitDurationMs,omitempty"`
	Advice               *Recommendation                 `json:"recommendation,omitempty"`
	MaterialReviews      []filingcontract.MaterialReview `json:"materialReviews,omitempty"`
	MaterialReviewTotal  int                             `json:"materialReviewTotal,omitempty"`
	Coverage             *filingcontract.Coverage        `json:"coverage,omitempty"`
	InitialReview        *InitialReview                  `json:"initialReview,omitempty"`
	Issues               []filingcontract.Issue          `json:"-"`
	IndustryType         string                          `json:"industryType,omitempty"`
	Integrity            []PrecheckVerification          `json:"integrityProblems,omitempty"`
	GapCodes             []string                        `json:"gapCodes,omitempty"`
	CompletedWithGaps    bool                            `json:"completedWithGaps,omitempty"`
	CheckedRuleCount     *int                            `json:"checked_rule_count,omitempty"`
	PassedRules          *[]string                       `json:"passed_rules,omitempty"`
	ElapsedMS            *int64                          `json:"elapsed_ms,omitempty"`
	ResultSHA256         string                          `json:"resultSha256,omitempty"`

	targetImages bool
}
type Service struct {
	reviewer         *independentReviewer
	pool             *pgxpool.Pool
	source           Source
	reviewerRequired bool
	unit             func(context.Context, string) (filingcontract.Unit, error)
	cancellations    sync.Map
	reviewWake       chan struct{}
	preparationWake  chan struct{}
}

// New 用途 创建平台备案队列，实际审核由独立服务完成。
// 参数 pool 为业务库，source 读取授权的材料快照。
// 返回值 可注册业务接口和运行异步任务的预审服务。
func New(pool *pgxpool.Pool, source Source) *Service {
	return &Service{pool: pool, source: source, reviewWake: make(chan struct{}, 1), preparationWake: make(chan struct{}, preparationWorkers)}
}

// WithUnitSource 用途 在运行任务和读取结果时检查当前备案的单位名录。
// 参数 source 为不读取原件、只查询当前名录事实的函数。
// 返回值 无。
func (s *Service) WithUnitSource(source func(context.Context, string) (filingcontract.Unit, error)) {
	s.unit = source
}

// profile 用途 返回结果应使用的模型或本地规则版本。
// 参数 无。
// 返回值 可判断历史结果是否仍可复用的版本标识。
func (s *Service) profile() string {
	if s.reviewer != nil {
		if p := s.reviewer.current.Load(); p != nil {
			return p.stamp()
		}
		return "reviewer-unavailable"
	}
	return ""
}

// Register 注册预审创建、图像补审、结束和结果查询接口。
// 参数 mux 为业务路由表。
// 返回值 无。
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/filings/{id}/prechecks", s.startHTTP)
	mux.HandleFunc("POST /api/v1/filings/{id}/prechecks/{jobId}/cancel", s.cancelHTTP)
	mux.HandleFunc("POST /api/v1/filings/{id}/prechecks/{jobId}/visual-recheck", s.visualRecheckHTTP)
	mux.HandleFunc("GET /api/v1/filings/{id}/prechecks/{jobId}", s.getHTTP)
}

// Start 将指定备案的当前材料版本提交到预审队列。
// 参数 ctx 控制读写，id 为备案标识。
// 返回值 对应版本的任务或备案、数据库错误。
func (s *Service) Start(ctx context.Context, id string) (Job, error) {
	return s.start(ctx, id, false)
}

// start 用途 按当前材料与政策快照排队，按需开启显式重审。
// 参数 ctx、id 为操作上下文和备案标识，force 表示跳过旧批次的 AI 结果。
// 返回值 对应版本的任务，或读取与保存错误。
func (s *Service) start(ctx context.Context, id string, force bool) (Job, error) {
	return s.startWithAuthorization(ctx, id, force, "")
}

// startWithAuthorization 用途 沿用原有文本与整图授权入口，不推定 PDF 原件或 OCR 许可。
// 参数 ctx、id 为操作上下文和备案标识，force 表示忽略旧检查点，authorizedBy 为已验证的授权账号。
// 返回值 对应批次，或读取与保存错误。
func (s *Service) startWithAuthorization(ctx context.Context, id string, force bool,
	authorizedBy string,
) (Job, error) {
	return s.startAuthorized(ctx, id, force, precheckAuthorization{
		actor: authorizedBy, text: authorizedBy != "",
		images: authorizedBy != "" && filingcontract.TargetImagesAuthorized(ctx),
	})
}

var errPDFUnavailable = errors.New("审核服务未启用 PDF 解析。可取消 PDF 原件授权后继续常规预审。")
var errPDFConsentConflict = errors.New("进行中的预审使用了不同的 PDF 授权，请结束该批次后重新发起。")
var errPDFMaterial = errors.New("当前材料没有适用的 PDF 或备案压缩包，请刷新材料列表。")

// startAuthorized 用途 在材料快照和审核能力核实后按本次独立许可排队。
// 参数 ctx 为请求上下文，id 为备案标识，force 表示强制重审，consent 为本批次的会话授权。
// 返回值 受理的批次，或材料、能力及排队错误。
func (s *Service) startAuthorized(ctx context.Context, id string, force bool, consent precheckAuthorization) (Job, error) {
	snapshot, err := s.source(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if consent.pdf && !slices.ContainsFunc(reviewerFiles(snapshot.Materials), pdfCandidate) {
		return Job{}, errPDFMaterial
	}
	if s.reviewer != nil {
		profile, err := s.reviewer.inspect(ctx)
		if err != nil {
			return Job{}, err
		}
		if consent.pdf && !profile.PDFEnabled {
			return Job{}, errPDFUnavailable
		}
	} else if consent.pdf {
		return Job{}, errPDFUnavailable
	} else if s.reviewerRequired {
		return Job{}, errReviewerUnavailable
	}
	if snapshot.Materials == nil {
		snapshot.Materials = []Material{}
	}
	policy, err := filingpolicy.Load(ctx, s.pool, false)
	if err != nil {
		return Job{}, err
	}
	job, err := s.startBatch(ctx, id, snapshot, policy, force, consent)
	if err == nil {
		err = s.setReviewStages(ctx, &job)
	}
	return job, err
}

// Get 用途 读取当前预审结论、汇总重复机器问题并核对材料版本。
// 参数 ctx 控制读写，id 为备案标识，jobID 为空时查最新任务。
// 返回值 任务公开状态及审核结果，或不存在和查询错误。
func (s *Service) Get(ctx context.Context, id, jobID string) (Job, error) {
	return s.get(ctx, id, jobID, false)
}

// get 用途 加载备案范围内的批次，并按调用需要读取归档的初审记录。
// 参数 ctx、id、jobID 为授权上下文、备案号和可选任务号，stageDetail 表示查询节点详情。
// 返回值 同一监察范围内的批次及可公开的审核结果，或读取错误。
func (s *Service) get(ctx context.Context, id, jobID string, stageDetail bool) (Job, error) {
	snapshot, err := s.source(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if s.reviewer != nil {
		s.reviewer.refresh(ctx)
	}
	var wanted any
	if jobID != "" {
		var parsed pgtype.UUID
		if len(jobID) != 36 || parsed.Scan(jobID) != nil || !parsed.Valid {
			return Job{}, ErrNotFound
		}
		wanted = jobID
	}
	var job Job
	var unitKey string
	var storedMaterials []Material
	err = s.pool.QueryRow(ctx, `SELECT id::text,CASE WHEN cancelled_at IS NOT NULL THEN 'cancelled' ELSE status END,
 revision<>$2 OR policy_version<>(SELECT version FROM filing_material_policy WHERE singleton) OR (check_profile<>$4 AND status<>'queued'),
 findings,check_results,check_source,fallback_reason,failure,
 CASE WHEN waiting_since IS NULL THEN progress_stage ELSE '' END,material_reviews,material_review_total,
 unit_fingerprint,stage_durations_ms,
 CASE WHEN status='queued' THEN created_at
      WHEN status='running' AND waiting_since IS NULL THEN progress_started_at END,
 audit_coverage,audit_issues,industry_type,created_at,COALESCE(finished_at,cancelled_at),
 statement_timestamp(),waiting_since,resume_wait_duration_ms,COALESCE(authorized_by,''),authorized_at,
 COALESCE(pdf_authorized_by,''),pdf_authorized_at,ocr_authorized,
 CASE WHEN $5 OR (status IN ('queued','running') AND cancelled_at IS NULL) THEN initial_review END,
 batches.materials,
 COALESCE(batches.result_sha256,'')
 FROM (
   SELECT `+readBatchFields+`,progress_started_at, `+resumeWaitStartSQL+` AS waiting_since,initial_review,materials
   FROM filing_prechecks WHERE filing_id=$1
   UNION ALL
   SELECT `+readBatchFields+`,NULL::timestamptz,NULL::timestamptz,initial_review,materials FROM filing_precheck_history WHERE filing_id=$1
 ) AS batches
 WHERE filing_id=$1 AND ($3::uuid IS NULL OR id=$3::uuid) ORDER BY created_at DESC,id DESC LIMIT 1`,
		id, snapshot.Revision, wanted, s.profile(), stageDetail).
		Scan(&job.ID, &job.Status, &job.Stale, &job.Findings, &job.Checks,
			&job.Source, &job.Fallback, &job.Failure, &job.Stage, &job.MaterialReviews, &job.MaterialReviewTotal,
			&unitKey, &job.StageDurationsMS, &job.StageStartedAt, &job.Coverage, &job.Issues, &job.IndustryType,
			&job.CreatedAt, &job.FinishedAt, &job.ObservedAt, &job.ResumeWaitStartedAt, &job.ResumeWaitDurationMS,
			&job.AuthorizedBy, &job.AuthorizedAt, &job.PDFAuthorizedBy, &job.PDFAuthorizedAt,
			&job.OCRAuthorized, &job.InitialReview, &storedMaterials, &job.ResultSHA256)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	if err == nil && !job.Stale && materialDigestChanged(storedMaterials, snapshot.Materials) {
		job.Stale = true
	}
	if err == nil && !job.Stale && s.unit != nil &&
		(job.Status == "succeeded" || (job.Status == "failed" || job.InitialReview != nil) && unitKey != "") {
		job.Stale, err = s.unitChanged(ctx, id, unitKey, job.Source)
	}
	if job.Stale && !stageDetail {
		job.InitialReview = nil
	}
	job.Issues = filingcontract.ConsolidateAuditIssues(job.Issues, nil)
	// 读取路径统一做一次只读自洽校验，HTTP 与其他调用方拿到同一份结果。
	job.Integrity = VerifyPrecheck(job)
	job.setAuditReport()
	if err == nil {
		err = s.setPreparationStatus(ctx, s.pool.QueryRow, &job)
	}
	if err == nil && !stageDetail {
		err = s.setReviewStages(ctx, &job)
	}
	return job, err
}

// unitChanged 用途 判断保存结果对应的审核名录是否仍有效。
// 参数 ctx、id、key、source 为查询上下文、备案、已保存名录指纹和结论来源。
// 返回值 审核名录是否过时及查询错误。
func (s *Service) unitChanged(ctx context.Context, id, key, source string) (bool, error) {
	if key == "" {
		return source == "deepseek", nil
	}
	unit, err := s.unit(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	return unitFingerprint(unit) != key, err
}

// materialDigestChanged 用途 判断批次快照记录的材料摘要与当前附件是否一致。
// 参数 stored 为批次创建时的材料快照，current 为当前附件清单。
// 返回值 任一有摘要的材料被替换或删除时为真；缺少摘要的历史快照不参与比较。
func materialDigestChanged(stored, current []Material) bool {
	if len(stored) == 0 {
		return false
	}
	byID := make(map[string]Material, len(current))
	for _, material := range current {
		byID[material.ID] = material
	}
	for _, material := range stored {
		if material.Digest == "" {
			continue
		}
		now, ok := byID[material.ID]
		if !ok {
			return true
		}
		if now.Digest != "" && now.Digest != material.Digest {
			return true
		}
	}
	return false
}

// filingLevel 用途 读取备案的最终安全保护等级文本。
// 参数 ctx 为查询上下文，id 为备案标识。
// 返回值 等级文本；读取失败时返回空字符串，调用方按未知等级处理。
func (s *Service) filingLevel(ctx context.Context, id string) string {
	if s.pool == nil {
		return ""
	}
	var level string
	if err := s.pool.QueryRow(ctx, "SELECT COALESCE(level::text,'') FROM business_cases WHERE id=$1", id).
		Scan(&level); err != nil {
		return ""
	}
	return level
}

// startHTTP 用途 核对预审会话和授权，受理普通预审或显式重审。
// 参数 w 和 r 是响应和携带备案标识及会话的请求。
// 返回值 无。
func (s *Service) startHTTP(w http.ResponseWriter, r *http.Request) {
	consent, valid := parsePrecheckAuthorization(w, r)
	if !valid {
		httpx.Error(w, 400, "invalid_input", "预审授权须为布尔值。图像处理需同意外部模型处理，OCR 需同意提交 PDF 原件。")
		return
	}
	var force bool
	for _, key := range []string{"force_refresh", "force"} {
		if values, ok := r.URL.Query()[key]; ok {
			if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
				httpx.Error(w, 400, "invalid_input", key+" 必须是 true 或 false")
				return
			}
			force = force || values[0] == "true"
		}
	}
	if consent.pdf && consent.actor == "" {
		httpx.Error(w, http.StatusUnauthorized, "unauthorized", "请登录后确认预审授权")
		return
	}
	job, err := s.startAuthorized(r.Context(), r.PathValue("id"), force, consent)
	reply(w, 202, job, err)
}

type precheckAuthorization struct {
	actor                  string
	text, images, pdf, ocr bool
}

// parsePrecheckAuthorization 用途 分别解码外部文本、目标图、PDF 原件和 OCR 的显式授权。
// 参数 w、r 为响应与携带可信会话的预审请求。
// 返回值 本批次的授权和格式是否合法，账号只取自已认证会话。
func parsePrecheckAuthorization(w http.ResponseWriter, r *http.Request) (precheckAuthorization, bool) {
	var consent precheckAuthorization
	if r.ContentLength == 0 {
		return consent, true
	}
	var input struct {
		External json.RawMessage `json:"authorizeExternalProcessing,omitempty"`
		Images   json.RawMessage `json:"authorizeTargetImages,omitempty"`
		PDF      json.RawMessage `json:"authorizePDF,omitempty"`
		OCR      json.RawMessage `json:"authorizeOCR,omitempty"`
	}
	if err := httpx.Decode(w, r, &input); err != nil {
		return consent, false
	}
	text, validText := externalConsent(string(input.External))
	images, validImages := externalConsent(string(input.Images))
	pdf, validPDF := externalConsent(string(input.PDF))
	ocr, validOCR := externalConsent(string(input.OCR))
	if !validText || !validImages || !validPDF || !validOCR || images && !text || ocr && !pdf {
		return consent, false
	}
	actor, _ := access.Current(r.Context())
	return precheckAuthorization{actor: actor.ID, text: text, images: images, pdf: pdf, ocr: ocr}, true
}

// externalConsent 用途 识别预审请求中的显式外发授权字面量。
// 参数 input 为授权布尔字面量，未声明时为空字符串。
// 返回值 是否已同意，以及授权格式是否合法；未声明视为合法但未同意。
func externalConsent(input string) (bool, bool) {
	return input == "true", input == "" || input == "false" || input == "true"
}

// getHTTP 返回可用于页面轮询的精简预审数据。
// 参数 w 和 r 是响应和携带备案及任务标识的请求。
// 返回值 无。
func (s *Service) getHTTP(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("jobId")
	if jobID == "latest" {
		jobID = ""
	}
	job, err := s.Get(r.Context(), r.PathValue("id"), jobID)
	reply(w, 200, job, err)
}

// reply 用途 输出任务公开状态，区分解析未启用、授权冲突和其他错误。
// 参数 w 为响应对象，status 为成功状态，job 和 err 是查询结果。
// 返回值 无。
func reply(w http.ResponseWriter, status int, job Job, err error) {
	switch {
	case errors.Is(err, errPDFUnavailable):
		httpx.Error(w, http.StatusServiceUnavailable, "pdf_parser_unavailable", errPDFUnavailable.Error())
		return
	case errors.Is(err, errPDFConsentConflict):
		httpx.Error(w, http.StatusConflict, "pdf_consent_conflict", errPDFConsentConflict.Error())
		return
	case errors.Is(err, errPDFMaterial):
		httpx.Error(w, http.StatusConflict, "pdf_material_changed", errPDFMaterial.Error())
		return
	}
	if errors.Is(err, errReviewerUnavailable) {
		httpx.Error(w, 503, "reviewer_unavailable", errReviewerUnavailable.Error())
		return
	}
	if errors.Is(err, errPrecheckEnded) {
		httpx.Error(w, http.StatusConflict, "precheck_already_ended", "本次预审已结束，请查看最新状态")
		return
	}
	if errors.Is(err, errAIInputSuperseded) {
		httpx.Error(w, http.StatusConflict, "precheck_input_changed", "备案材料或关联信息已更新，请重新发起预审")
		return
	}
	if errors.Is(err, errPrecheckInProgress) {
		httpx.Error(w, http.StatusConflict, "precheck_in_progress", "普通预审正在执行，完成后可发起强制重审")
		return
	}
	if errors.Is(err, ErrNotFound) {
		httpx.Error(w, 404, "not_found", "未找到该备案预审任务")
		return
	}
	if err != nil {
		httpx.Error(w, 500, "internal_error", "暂时无法读取或提交预审任务")
		return
	}
	if job.Status == "succeeded" && job.Coverage == nil {
		job.Coverage = &filingcontract.Coverage{Status: "unknown"}
	}
	if job.Coverage != nil {
		view := *job.Coverage
		view.Conclusions = ReviewConclusions(job.Coverage)
		job.Coverage = &view
	}
	job.Advice = recommendReview(job)
	// 带缺口完成是独立状态，避免下游只读 status 把残缺结果当成完整结论。
	if job.Status == "succeeded" && job.Coverage != nil {
		job.GapCodes, job.CompletedWithGaps = auditCoverageGaps(job.Coverage)
	}
	httpx.JSON(w, status, job)
}

// runOne 用途 领取和处理指定备案的一个批次，单独跟踪其取消及租约。
// 参数 serviceCtx 用于关停后台处理，filing 为已调度的备案标识。
// 返回值 领取或处理失败的原因，无待办或已成功则为空。
func (s *Service) runOne(serviceCtx context.Context, filing string) error {
	return s.runOneWithClaimSignal(serviceCtx, filing, nil)
}

// runOneWithClaimSignal 用途 领取并执行一次预审，成功领取后报告调度器占用名额。
// 参数 serviceCtx、filing、onClaim 为 Worker 上下文、备案号及可选领取回调。
// 返回值 无待办时为空；领取或审核失败时返回错误。
func (s *Service) runOneWithClaimSignal(serviceCtx context.Context, filing string, onClaim func()) error {
	claimed, err := s.claimFiling(serviceCtx, filing)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if onClaim != nil {
		onClaim()
	}
	run := &claimed.run
	if s.reviewer != nil {
		run.modelStoreTimings = new([modelStoreOperationCount]modelStoreTiming)
		defer run.logModelStoreTiming(serviceCtx)
	}
	materials, rules, durations := claimed.materials, claimed.rules, claimed.durations
	run.findings = evaluateWithPolicy(materials, rules)
	// 2026-12-16 起 access.Districts 对无身份上下文默认拒绝；预审 worker 无浏览器会话，
	// 但已由队列和案件绑定领取（run.filing/revision 已冻结）。此边界显式携带内部任务身份，
	// 仅覆盖本次后台读取，不能从入站 HTTP 请求路径进入。
	ctx, cancel := context.WithCancel(access.InternalTaskContext(serviceCtx))
	signal := &cancellationSignal{cancel: cancel}
	s.cancellations.Store(run.job, signal)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.watchClaim(ctx, run, cancel)
	}()
	defer func() {
		cancel()
		<-done
		s.cancellations.CompareAndDelete(run.job, signal)
		if serviceCtx.Err() != nil {
			s.releaseStoppedReview(serviceCtx, run)
		}
	}()
	run.summaryElapsed = time.Duration(durations[filingcontract.SummarizingReview]) * time.Millisecond
	phase, started := "materials", time.Now()
	recordProgress := func(stage string, reviews []filingcontract.MaterialReview, total int) error {
		if stage != phase {
			now := time.Now()
			durations[phase] += now.Sub(started).Milliseconds()
			phase, started = stage, now
		}
		return s.advanceProgress(ctx, run.job, run.claim, stage, reviews, total, run.lease, durations)
	}
	var result contentResult
	if s.reviewer != nil {
		result, err = s.checkRemote(ctx, &claimed, recordProgress)
	} else if s.reviewerRequired {
		result.failure = errReviewerUnavailable.Error()
	} else {
		result.checks = []filingcontract.Result{}
	}
	aiTimeout := errors.Is(err, errResumeTimedOutAIReview)
	if aiTimeout || errors.Is(err, errResumeTimedOutReview) || errors.Is(err, errResumeIncompleteReview) {
		durations[phase] += time.Since(started).Milliseconds()
		return s.scheduleReviewContinuation(ctx, run, durations, err)
	}
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	durations[phase] += time.Since(started).Milliseconds()
	if err := s.completePrecheck(ctx, run, run.findings, result, durations); err != nil {
		return err
	}
	if s.reviewer != nil && result.source != "" {
		run.logModelUsageSummary(ctx)
	}
	return nil
}

// completePrecheck 用途 保存审核结果和终态时间，在同一事务中首次写入已核实的备案行业。
// 参数 ctx、run 为上下文和领取凭据，findings、result、durations 为规则发现、审核结论和阶段耗时。
// 返回值 保存批次或备案行业时的数据库错误，领取已失效时为空。
func (s *Service) completePrecheck(ctx context.Context, run *aiExecution, findings []Finding,
	result contentResult, durations map[string]int64,
) error {
	if result.checks == nil {
		result.checks = []filingcontract.Result{}
	}
	status := "succeeded"
	if result.failure != "" {
		status = "failed"
	}
	s.verifyBeforePublish(run, status, findings, result)
	query := `UPDATE filing_prechecks SET status=$3,finished_at=clock_timestamp(),findings=$4,
		check_results=$5,check_source=$6,check_profile=$7,failure=$8,fallback_reason=$9,unit_fingerprint=$10,
		stage_durations_ms=$11,audit_coverage=$12,audit_issues=$13,industry_type=$14,result_sha256=$15,
		lease_until=NULL,claim_token=NULL,progress_stage='',progress_started_at=NULL,progress_observed_at=NULL
		` + currentPrecheckClaim
	args := []any{run.job, run.claim, status, findings, result.checks, result.source,
		run.profile, result.failure, result.fallback, run.unitKey, durations, result.coverage,
		result.issues, result.industryType, resultDigest(result.checks, result.coverage)}

	industry := strings.TrimSpace(result.industryType)
	if status != "succeeded" || result.source != "deepseek" || industry == "" || industry == "待核实" {
		tag, err := s.pool.Exec(ctx, query, args...)
		if err == nil && tag.RowsAffected() > 0 && status == "succeeded" {
			s.migrateIssueReviews(ctx, run, result.issues)
		}
		return err
	}
	saved := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var eligible bool
		err := tx.QueryRow(ctx, filingIndustryCandidate, run.filing, run.revision, run.policy).Scan(&eligible)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		tag, err := tx.Exec(ctx, query, args...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		saved = true
		if !eligible {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE business_cases SET industry_type=$2 WHERE id=$1 AND industry_type=''`,
			run.filing, industry)
		return err
	})
	if err == nil && saved {
		s.migrateIssueReviews(ctx, run, result.issues)
	}
	return err
}

// migrateIssueReviews 用途 在同一材料版本重审完成后，把上一批次已保存的人工意见迁移到新批次。
// 参数 ctx、run 为当前批次，issues 为新批次发布的机器问题。
// 返回值 无；迁移失败只记录告警，不影响审核结果发布。
func (s *Service) migrateIssueReviews(ctx context.Context, run *aiExecution, issues []filingcontract.Issue) {
	if run == nil || len(issues) == 0 {
		return
	}
	raw, err := json.Marshal(issues)
	if err != nil {
		slog.Warn("备案预审人工意见迁移未完成", "filingId", run.filing, "jobId", run.job, "error", err)
		return
	}
	if _, err = s.pool.Exec(ctx, migrateIssueReviewsSQL, run.job, run.filing, run.revision, string(raw)); err != nil {
		slog.Warn("备案预审人工意见迁移未完成", "filingId", run.filing, "jobId", run.job, "error", err)
		return
	}
	s.migrateStableIssueReviews(ctx, run, issues)
}

// migrateStableIssueReviews 用途 对精确 ID 未命中的历史意见，按稳定身份迁移到新批次。
// 参数 ctx、run 为当前批次，issues 为新批次问题。
// 返回值 无；失败只记录告警，不影响审核结果发布。
func (s *Service) migrateStableIssueReviews(ctx context.Context, run *aiExecution, issues []filingcontract.Issue) {
	if run == nil || len(issues) == 0 {
		return
	}
	var priorID string
	var priorIssues []filingcontract.Issue
	err := s.pool.QueryRow(ctx, `SELECT id::text,audit_issues FROM filing_precheck_history
		WHERE filing_id=$1 AND revision=$2 AND status='succeeded'
		ORDER BY created_at DESC,id DESC LIMIT 1`, run.filing, run.revision).Scan(&priorID, &priorIssues)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		slog.Warn("备案预审人工意见稳定匹配未完成", "filingId", run.filing, "jobId", run.job, "error", err)
		return
	}
	type priorDecision struct {
		Version      int64
		Decision     string
		Remark       string
		Issue        *filingcontract.Issue
		ReviewerID   string
		ReviewerName string
		ReviewedAt   time.Time
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT ON (issue_id) issue_id,version,decision,remark,issue,
		reviewer_id::text,reviewer_name,reviewed_at
		FROM filing_precheck_issue_reviews
		WHERE filing_id=$1 AND job_id=$2
		ORDER BY issue_id,version DESC`, run.filing, priorID)
	if err != nil {
		slog.Warn("备案预审人工意见稳定匹配未完成", "filingId", run.filing, "jobId", run.job, "error", err)
		return
	}
	defer rows.Close()
	decisions := make(map[string]priorDecision)
	var manual []filingcontract.Issue
	for rows.Next() {
		var key string
		var decision priorDecision
		if err := rows.Scan(&key, &decision.Version, &decision.Decision, &decision.Remark, &decision.Issue,
			&decision.ReviewerID, &decision.ReviewerName, &decision.ReviewedAt); err != nil {
			slog.Warn("备案预审人工意见稳定匹配未完成", "filingId", run.filing, "jobId", run.job, "error", err)
			return
		}
		decisions[key] = decision
		if decision.Issue != nil {
			manual = append(manual, *decision.Issue)
		}
	}
	if err := rows.Err(); err != nil {
		slog.Warn("备案预审人工意见稳定匹配未完成", "filingId", run.filing, "jobId", run.job, "error", err)
		return
	}
	decided := make(map[string]bool, len(decisions))
	for id := range decisions {
		decided[id] = true
	}
	seen := make(map[string]bool, len(priorIssues)+len(manual))
	oldIssues := make([]filingcontract.Issue, 0, len(priorIssues)+len(manual))
	for _, issue := range append(append([]filingcontract.Issue{}, priorIssues...), manual...) {
		if issue.ID == "" || seen[issue.ID] {
			continue
		}
		seen[issue.ID] = true
		oldIssues = append(oldIssues, issue)
	}
	mapping := filingcontract.MatchIssueDecisions(oldIssues, issues, decided)
	if len(mapping) == 0 {
		return
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for oldID, newID := range mapping {
			decision := decisions[oldID]
			if _, err := tx.Exec(ctx, insertIssueReviewSQL, run.filing, run.job, newID, run.revision,
				decision.Version, decision.Decision, decision.Remark, decision.Issue,
				decision.ReviewerID, decision.ReviewerName, decision.ReviewedAt); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.Warn("备案预审人工意见稳定匹配写入未完成", "filingId", run.filing, "jobId", run.job, "error", err)
	}
}

const insertIssueReviewSQL = `INSERT INTO filing_precheck_issue_reviews
	(filing_id,job_id,issue_id,material_revision,version,decision,remark,issue,reviewer_id,reviewer_name,reviewed_at)
	VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9::uuid,$10,$11)
	ON CONFLICT DO NOTHING`
const migrateIssueReviewsSQL = `INSERT INTO filing_precheck_issue_reviews
	(filing_id,job_id,issue_id,material_revision,version,decision,remark,issue,reviewer_id,reviewer_name,reviewed_at)
SELECT DISTINCT ON (r.issue_id)
	r.filing_id,$1,r.issue_id,r.material_revision,r.version,r.decision,r.remark,r.issue,r.reviewer_id,r.reviewer_name,r.reviewed_at
FROM filing_precheck_history h
JOIN filing_precheck_issue_reviews r ON r.filing_id=h.filing_id AND r.job_id=h.id
WHERE h.filing_id=$2 AND h.revision=$3 AND h.status='succeeded'
  AND h.id=(SELECT id FROM filing_precheck_history
	WHERE filing_id=$2 AND revision=$3 AND status='succeeded'
	ORDER BY created_at DESC,id DESC LIMIT 1)
  AND EXISTS (SELECT 1 FROM jsonb_array_elements($4::jsonb) AS item
	WHERE item->>'issueId'=r.issue_id)
ORDER BY r.issue_id,r.version DESC
ON CONFLICT DO NOTHING`

// scheduleReviewContinuation 用途 保留同一批次的阶段进度和已有审核检查点，并退避等待续审。
// 参数 ctx、run、durations 为后台上下文、现有领取凭据及阶段耗时，reason 为续审原因。
// 返回值 移交领取时的数据库错误。
func (s *Service) scheduleReviewContinuation(ctx context.Context, run *aiExecution,
	durations map[string]int64, reason error,
) error {
	aiTimeout := errors.Is(reason, errResumeTimedOutAIReview)
	message := reason.Error()
	if aiTimeout {
		message = errResumeTimedOutReview.Error()
	}
	// 模型超时沿用独立的无进展计数，材料读取和技术缺项消耗持久化的领取次数。
	_, err := s.pool.Exec(ctx, `UPDATE filing_prechecks
		SET attempt=CASE WHEN $7::boolean THEN GREATEST(0,attempt-1) ELSE attempt END,
		claim_token=NULL,progress_stage='',progress_started_at=NULL,
		progress_observed_at=NULL,stage_durations_ms=$4,fallback_reason=$5,
		resume_wait_started_at=clock_timestamp(),lease_until=clock_timestamp()+$3::integer*
			(1 << CASE WHEN $6::boolean THEN 0 ELSE LEAST(timeout_retry_streak,3) END)*interval '1 second',
		timeout_retry_streak=CASE WHEN $6::boolean THEN 1 ELSE LEAST(timeout_retry_streak+1,4) END,
		ai_timeouts_without_progress=CASE WHEN $6::boolean THEN 0 WHEN $7::boolean THEN ai_timeouts_without_progress+1 ELSE ai_timeouts_without_progress END
		`+currentPrecheckClaim,
		run.job, run.claim, int(modelTimeoutRetryDelay.Seconds()), durations, message,
		run.savedRuleProgress, aiTimeout)
	return err
}

// advanceProgress 写入当前领取者的阶段和逐件结果并续租。
// 参数 ctx、id、claim、stage 分别为执行上下文、批次、领取凭据、阶段，
// reviews、total、lease、durations 分别为逐件记录、总数、租期和已结束阶段的耗时。
// 返回值 阶段、已累计耗时和观测写入错误，或租约失效错误。
func (s *Service) advanceProgress(ctx context.Context, id, claim, stage string,
	reviews []filingcontract.MaterialReview, total int, lease time.Duration, durations map[string]int64,
) error {
	if reviews == nil {
		reviews = []filingcontract.MaterialReview{}
	}
	tag, err := s.pool.Exec(ctx, `UPDATE filing_prechecks SET progress_stage=$3,
		progress_started_at=CASE WHEN progress_stage=$3 AND progress_started_at IS NOT NULL
			THEN progress_started_at ELSE statement_timestamp() END,
		progress_observed_at=statement_timestamp(),
		material_reviews=CASE WHEN $5>0 AND $3='deepseek' AND material_review_total=$5
			AND jsonb_array_length(material_reviews)=jsonb_array_length($4::jsonb)
			THEN (SELECT COALESCE(jsonb_agg(
				CASE WHEN old.item->>'attachmentId'=incoming.item->>'attachmentId'
					AND old.item->>'fileName'=incoming.item->>'fileName' AND old.item->>'status'='reviewed'
					AND (old.item->>'scopeId') IS NOT DISTINCT FROM (incoming.item->>'scopeId')
					AND incoming.item->>'status' IN ('pending','reviewing','retrying')
					THEN old.item ELSE incoming.item END ORDER BY incoming.ord), '[]'::jsonb)
				FROM jsonb_array_elements($4::jsonb) WITH ORDINALITY AS incoming(item,ord)
				LEFT JOIN jsonb_array_elements(material_reviews) WITH ORDINALITY AS old(item,ord)
				ON old.ord=incoming.ord)
			WHEN $5>0 THEN $4::jsonb ELSE material_reviews END,
		material_review_total=CASE WHEN $5>0 THEN $5 ELSE material_review_total END,
		stage_durations_ms=$7,lease_until=clock_timestamp()+$6::integer*interval '1 second'
		`+currentPrecheckClaim,
		id, claim, stage, reviews, total, int(lease.Seconds()), durations)
	if err == nil && tag.RowsAffected() == 0 {
		return errors.New("备案预审任务租约已失效")
	}
	return err
}

type contentResult struct {
	checks                    []filingcontract.Result
	source, fallback, failure string
	coverage                  *filingcontract.Coverage
	issues                    []filingcontract.Issue
	industryType              string
}

// evaluateWithPolicy 用途 核对直传文档，或按已锁定版本检查其他备案的基础和附加规则。
// 参数 materials 为任务附件快照，rules 为发起预审时的附加规则。
// 返回值 携带真实附件标识的核对结果。
func evaluateWithPolicy(materials []Material, rules []filingpolicy.Rule) []Finding {
	direct := filingpolicy.Rule{Kind: filingpolicy.DirectDocumentKind, Label: filingpolicy.DirectDocumentLabel}
	if document, present := filingpolicy.Match(direct, materials); present {
		return []Finding{{RuleID: direct.Kind + ".present", Message: "已上传" + direct.Label, AttachmentID: document.ID}}
	}
	findings := evaluate(materials)
	for i, rule := range rules {
		id := "configured." + strconv.Itoa(i+1)
		material, matched := filingpolicy.Match(rule, materials)
		if !matched || material.ID == "" {
			findings = append(findings, Finding{RuleID: id + ".missing", Message: "缺少" + rule.Label})
		} else {
			findings = append(findings, Finding{RuleID: id + ".present", Message: "已上传" + rule.Label, AttachmentID: material.ID})
		}
	}
	return findings
}

// evaluate 核对当前材料快照的必要单件或已验证备案包。
// 参数 materials 是备案发起预审时已经保存的材料证据。
// 返回值 规则命中与真实附件引用。
func evaluate(materials []Material) []Finding {
	rules := filingpolicy.InitialRules()
	results := make([]Finding, 0, len(rules))
	for _, rule := range rules {
		result := Finding{RuleID: rule.Kind + ".missing", Message: "缺少" + rule.Label}
		if material, matched := filingpolicy.Match(rule, materials); matched {
			result = Finding{RuleID: rule.Kind + ".present", Message: "已上传" + rule.Label, AttachmentID: material.ID}
		}
		results = append(results, result)
	}
	return results
}

// previousAudit 用途 只读取一次同版历史结论和质量意见，让结转与版本对比使用同一批次。
// 参数 ctx、run 分别为发布上下文和本次审核执行记录。
// 返回值 本轮只读历史摘要，无历史或读取失败时返回空摘要。
func (s *Service) previousAudit(ctx context.Context, run *aiExecution) *filingcontract.Coverage {
	if run.previous != nil {
		return run.previous
	}
	run.previous = &filingcontract.Coverage{}
	err := s.pool.QueryRow(ctx, `SELECT audit_coverage->'conclusions', audit_coverage->'quality'
		FROM filing_precheck_history WHERE filing_id=$1 AND revision=$2 AND status='succeeded'
		ORDER BY created_at DESC,id DESC LIMIT 1`, run.filing, run.revision).
		Scan(&run.previous.Conclusions, &run.previous.Quality)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.Warn("历史审核读取失败", "jobId", run.job, "error_type", fmt.Sprintf("%T", err))
		run.previous = &filingcontract.Coverage{}
	}
	return run.previous
}

// setAuditReport 用途 发布已核覆盖、通过规则及从入队到最终落库的实际耗时。
// 参数 无，接收者为当前可读取的已完成批次。
// 返回值 无，尚在处理的任务不输出终态指标。
func (job *Job) setAuditReport() {
	if job.FinishedAt == nil || job.CreatedAt == nil || job.Status != "succeeded" || job.Coverage == nil {
		return
	}
	checked := 0
	passed := []string{}
	for _, rule := range job.Coverage.RuleExecutions {
		if rule.Status != "checked" && rule.Status != "issue_found" && rule.Status != "not_applicable" {
			continue
		}
		checked++
		if rule.Status == "checked" {
			passed = append(passed, rule.RuleID)
		}
	}
	elapsed := max(int64(0), job.FinishedAt.Sub(*job.CreatedAt).Milliseconds())
	job.CheckedRuleCount, job.PassedRules, job.ElapsedMS = &checked, &passed, &elapsed
}
