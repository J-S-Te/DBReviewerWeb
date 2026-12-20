package filingassistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"grade-business/internal/httpx"
)

const (
	importJobQueued            = "queued"
	importJobRunning           = "running"
	importJobSucceeded         = "succeeded"
	importJobFailed            = "failed"
	importJobCancelled         = "cancelled"
	maxImportJobAttempts       = 3
	importJobLease             = 2 * time.Minute
	importJobPollInterval      = 200 * time.Millisecond
	importJobHeartbeatInterval = time.Second
)

var (
	errImportJobNotCancellable = errors.New("import job not cancellable")
	errImportJobClaimLost      = errors.New("import job claim lost")
	errImportJobCancelled      = errors.New("import job cancelled")
)

type importJob struct {
	HistorySource     *historySource `json:"historySource,omitempty"`
	ID                string         `json:"jobId"`
	TaskID            string         `json:"taskId"`
	Revision          int64          `json:"revision"`
	ObjectIndex       int            `json:"objectIndex"`
	ResourceVersion   string         `json:"resourceVersion"`
	MaterialKind      string         `json:"materialKind"`
	FileName          string         `json:"fileName"`
	FileDigest        string         `json:"fileDigest"`
	Status            string         `json:"status"`
	CancelRequested   bool           `json:"cancelRequested"`
	ImportID          *string        `json:"importId,omitempty"`
	ErrorCode         string         `json:"errorCode,omitempty"`
	Attempts          int            `json:"attempts"`
	CreatedAt         time.Time      `json:"createdAt"`
	StartedAt         *time.Time     `json:"startedAt,omitempty"`
	FinishedAt        *time.Time     `json:"finishedAt,omitempty"`
	UpdatedAt         time.Time      `json:"updatedAt"`
	ClaimToken        string         `json:"-"`
	UnitID            string         `json:"-"`
	OwnerID           string         `json:"-"`
	Original          []byte         `json:"-"`
	rawFileName       string
	rawFileNameCipher []byte
	rawOriginal       []byte
	rawOriginalCipher []byte
	rawPlaintextSize  int64
	rawEncryption     string
}
type createImportJobCommand struct {
	HistorySource                                            *historySource
	TaskID                                                   string
	ObjectIndex                                              int
	UnitID, OwnerID, ResourceVersion, MaterialKind, FileName string
	Revision                                                 int64
	FileDigest                                               [32]byte
	Original                                                 []byte
}
type importJobPage struct {
	Items      []importJob `json:"items"`
	NextCursor string      `json:"nextCursor,omitempty"`
}

// createImportJob 用途 校验任务修订、对象和写入权限，受理上传或主动选择的历史材料。
// 参数 w 为响应，r 为已鉴权的运营者请求。
// 返回值 无，成功时返回作业及是否新建，未在此阶段取证或写入草稿。
func (s *Service) createImportJob(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "createImportJob", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "createImportJob", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "createImportJob", errNotFound)
		return
	}
	if s.reviewer == nil {
		s.writeError(w, "createImportJob", errReviewerNotConfigured)
		return
	}
	if s.assistant == nil {
		s.writeError(w, "createImportJob", errAssistantUnavailable)
		return
	}
	upload, err := readImportJobRequest(w, r)
	if err != nil {
		s.writeError(w, "createImportJob", err)
		return
	}
	detail, err := s.store.get(r.Context(), unitID, ownerID, taskID)
	if err != nil {
		s.writeError(w, "createImportJob", err)
		return
	}
	if upload.expectedRevision != detail.CurrentRevision {
		s.writeError(w, "createImportJob", &revisionConflict{CurrentRevision: detail.CurrentRevision, UpdatedAt: detail.UpdatedAt})
		return
	}
	content, err := decodeStoredContent(detail.Content)
	if err != nil {
		s.writeError(w, "createImportJob", errInvalidDraftContent)
		return
	}
	objectIndex := content.Selected
	if upload.objectIndex != nil {
		if *upload.objectIndex < 0 || *upload.objectIndex >= len(content.Objects) {
			s.writeError(w, "createImportJob", errInvalidInput)
			return
		}
		objectIndex = *upload.objectIndex
	}
	if err := requireTaskWritable(detail.Status); err != nil {
		s.writeError(w, "createImportJob", err)
		return
	}
	if upload.historySource != nil {
		if err := s.resolveHistoryMaterial(r.Context(), &upload); err != nil {
			s.writeError(w, "createImportJob", err)
			return
		}
	}
	job, created, err := s.store.createImportJob(r.Context(), unitID, ownerID, createImportJobCommand{
		TaskID: taskID, UnitID: unitID, OwnerID: ownerID, Revision: detail.CurrentRevision,
		ResourceVersion: detail.ResourceVersion, ObjectIndex: objectIndex, MaterialKind: upload.materialKind,
		FileName: upload.fileName, FileDigest: upload.fileDigest, Original: upload.original,
		HistorySource: upload.historySource,
	})
	if err != nil {
		s.writeError(w, "createImportJob", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Location", "/api/operator/filing-assistant/tasks/"+taskID+"/import-jobs/"+job.ID)
	if created {
		w.Header().Set("X-Filing-Job-Created", "true")
	} else {
		w.Header().Set("X-Filing-Job-Created", "false")
	}
	httpx.JSON(w, http.StatusAccepted, job)
}

func importJobPathIDs(r *http.Request) (string, string, bool) {
	taskID, ok := pathTaskID(r)
	if !ok {
		return "", "", false
	}
	id := r.PathValue("jobId")
	if !uuidRE.MatchString(id) {
		return "", "", false
	}
	return taskID, strings.ToLower(id), true
}
func (s *Service) getImportJob(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "getImportJob", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "getImportJob", errInvalidInput)
		return
	}
	taskID, jobID, ok := importJobPathIDs(r)
	if !ok {
		s.writeError(w, "getImportJob", errNotFound)
		return
	}
	job, err := s.store.getImportJob(r.Context(), unitID, ownerID, taskID, jobID)
	if err != nil {
		s.writeError(w, "getImportJob", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, job)
}
func (s *Service) listImportJobs(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "listImportJobs", err)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "listImportJobs", errNotFound)
		return
	}
	limit, after, err := parseListQuery(r.URL.RawQuery)
	if err != nil {
		s.writeError(w, "listImportJobs", err)
		return
	}
	items, next, err := s.store.listImportJobs(r.Context(), unitID, ownerID, taskID, limit, after)
	if err != nil {
		s.writeError(w, "listImportJobs", err)
		return
	}
	if items == nil {
		items = []importJob{}
	}
	page := importJobPage{Items: items}
	if next != nil {
		page.NextCursor = encodeCursor(*next)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, page)
}
func (s *Service) cancelImportJob(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "cancelImportJob", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "cancelImportJob", errInvalidInput)
		return
	}
	taskID, jobID, ok := importJobPathIDs(r)
	if !ok {
		s.writeError(w, "cancelImportJob", errNotFound)
		return
	}
	job, _, err := s.store.cancelImportJob(r.Context(), unitID, ownerID, taskID, jobID)
	if err != nil {
		s.writeError(w, "cancelImportJob", err)
		return
	}
	if job.Status == importJobRunning && job.CancelRequested {
		s.signalImportJobCancel(job.ID)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, job)
}

func (s *Service) registerImportJobCancel(id string, cancel context.CancelFunc) bool {
	s.importJobMu.Lock()
	defer s.importJobMu.Unlock()
	if s.importJobCancels == nil {
		s.importJobCancels = make(map[string]context.CancelFunc)
	}
	if _, ok := s.importJobCancels[id]; ok {
		return false
	}
	s.importJobCancels[id] = cancel
	return true
}
func (s *Service) unregisterImportJobCancel(id string) {
	s.importJobMu.Lock()
	defer s.importJobMu.Unlock()
	delete(s.importJobCancels, id)
}
func (s *Service) signalImportJobCancel(id string) {
	s.importJobMu.Lock()
	cancel := s.importJobCancels[id]
	s.importJobMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func importJobErrorCode(err error) string {
	var quota *quotaExceeded
	if errors.As(err, &quota) {
		return "quota_exceeded"
	}
	switch {
	case errors.Is(err, errTaskArchived):
		return "task_archived"
	case errors.Is(err, errReviewerNotConfigured):
		return "reviewer_not_configured"
	case errors.Is(err, errReviewerBusy):
		return "extraction_busy"
	case errors.Is(err, errExtractionUnavailable):
		return "extraction_unavailable"
	case errors.Is(err, errExtractionTimeout), errors.Is(err, context.DeadlineExceeded):
		return "extraction_timeout"
	case errors.Is(err, errExtractionFailed):
		return "extraction_failed"
	case errors.Is(err, errAssistantUnavailable):
		return "assistant_unavailable"
	case errors.Is(err, errAssistantTimeout):
		return "assistant_timeout"
	case errors.Is(err, errAssistantProtocol):
		return "assistant_failed"
	case errors.Is(err, errFilingEncryption), errors.Is(err, errFilingDecryption):
		return "storage_unavailable"
	case errors.Is(err, errNotFound):
		return "task_unavailable"
	case errors.Is(err, errInvalidDraftContent), errors.Is(err, errInvalidInput), errors.Is(err, errInvalidDocument):
		return "invalid_document"
	default:
		return "internal_error"
	}
}

func (s *Service) materializeImportJob(job importJob) (importJob, error) {
	original, err := s.store.materializeImportJob(context.Background(), job.UnitID, job.OwnerID, job.ID)
	return original, err
}

func (s *Service) processNextImportJob(ctx context.Context) (bool, error) {
	if _, err := s.store.recoverExpiredImportJobs(ctx, s.currentTime()); err != nil {
		return false, err
	}
	token, err := newUUID()
	if err != nil {
		return false, err
	}
	job, ok, err := s.store.claimImportJob(ctx, token, importJobLease, s.currentTime())
	if err != nil || !ok {
		return false, err
	}
	s.runClaimedImportJob(ctx, job)
	return true, nil
}

func (s *Service) runClaimedImportJob(parent context.Context, job importJob) {
	jobCtx, cancel := context.WithCancel(parent)
	if !s.registerImportJobCancel(job.ID, cancel) {
		cancel()
		return
	}
	defer s.unregisterImportJobCancel(job.ID)
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(importJobHeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ticker.C:
				owned, cancelRequested, err := s.store.heartbeatImportJob(jobCtx, job.ID, job.ClaimToken, importJobLease, s.currentTime())
				if err != nil {
					continue
				}
				if !owned || cancelRequested {
					cancel()
					return
				}
			}
		}
	}()
	defer func() { cancel(); <-heartbeatDone }()
	execCtx, cancelExec := context.WithTimeout(jobCtx, deepCheckOperationTimeout)
	defer cancelExec()
	var record importRecord
	var execErr error
	if hydrated, err := s.store.materializeImportJob(execCtx, job.UnitID, job.OwnerID, job.ID); err != nil {
		execErr = err
	} else {
		job = hydrated
		if digestBytes(job.Original) != job.FileDigest {
			execErr = errFilingDecryption
		} else if detail, err := s.store.get(execCtx, job.UnitID, job.OwnerID, job.TaskID); err != nil {
			execErr = err
		} else if err := requireTaskWritable(detail.Status); err != nil {
			execErr = err
		} else if rev, err := s.store.getRevision(execCtx, job.UnitID, job.OwnerID, job.TaskID, job.Revision); err != nil {
			execErr = err
		} else if content, err := decodeStoredContent(rev.Content); err != nil {
			execErr = errInvalidDraftContent
		} else if job.ObjectIndex < 0 || job.ObjectIndex >= len(content.Objects) {
			execErr = errInvalidDraftContent
		} else if cmd, err := s.prepareImportCommand(execCtx, content, job.TaskID, job.Revision, job.ResourceVersion, job.ObjectIndex, job.MaterialKind, job.FileName, mustJobDigest(job.FileDigest), []byte(job.Original)); err != nil {
			execErr = err
		} else {
			record, execErr = s.store.completeImportJob(execCtx, job.UnitID, job.OwnerID, job.ID, job.ClaimToken, cmd)
		}
	}
	finishCtx, cancelFinish := persistContext(context.Background())
	defer cancelFinish()
	if execErr == nil {
		_ = record
		return
	}
	outcome := "failed"
	code := importJobErrorCode(execErr)
	if parent.Err() != nil && jobCtx.Err() != nil {
		outcome = "requeue"
		code = "worker_interrupted"
	}
	if _, err := s.store.finishImportJob(finishCtx, job.UnitID, job.OwnerID, job.ID, job.ClaimToken, outcome, code); err != nil && !errors.Is(err, errImportJobClaimLost) {
		slog.Warn("导入作业状态收尾失败", "error_type", "storage")
	}
}

// RunImportJobs 与深查worker同样为受控后台循环；ctx取消中止取证/映射HTTP，租约过期与claimToken防重复领取/写导入。
func (s *Service) RunImportJobs(ctx context.Context) {
	ticker := time.NewTicker(importJobPollInterval)
	defer ticker.Stop()
	for {
		for {
			if ctx.Err() != nil {
				return
			}
			processed, err := s.processNextImportJob(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Warn("导入作业领取/恢复失败", "error_type", "storage")
			}
			if !processed || ctx.Err() != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func decodeImportJobDigest(value string) ([32]byte, error) {
	var out [32]byte
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != 32 {
		return out, errFilingDecryption
	}
	copy(out[:], raw)
	return out, nil
}
func sha256FileDigest(data []byte) [32]byte { return sha256.Sum256(data) }
