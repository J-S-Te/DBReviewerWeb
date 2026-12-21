package filingassistant

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"grade-business/internal/httpx"
)

const (
	deepCheckJobQueued            = "queued"
	deepCheckJobRunning           = "running"
	deepCheckJobSucceeded         = "succeeded"
	deepCheckJobFailed            = "failed"
	deepCheckJobCancelled         = "cancelled"
	maxDeepCheckJobAttempts       = 3
	deepCheckJobLease             = 2 * time.Minute
	deepCheckJobPollInterval      = 200 * time.Millisecond
	deepCheckJobHeartbeatInterval = time.Second
)

var (
	errDeepCheckJobNotCancellable = errors.New("deep check job not cancellable")
	errDeepCheckJobClaimLost      = errors.New("deep check job claim lost")
	errDeepCheckJobCancelled      = errors.New("deep check job cancelled")
)

type deepCheckJob struct {
	ID              string     `json:"jobId"`
	TaskID          string     `json:"taskId"`
	Revision        int64      `json:"revision"`
	ObjectIndex     int        `json:"objectIndex"`
	ResourceVersion string     `json:"resourceVersion"`
	Status          string     `json:"status"`
	CancelRequested bool       `json:"cancelRequested"`
	CheckID         *string    `json:"checkId,omitempty"`
	ErrorCode       string     `json:"errorCode,omitempty"`
	Attempts        int        `json:"attempts"`
	CreatedAt       time.Time  `json:"createdAt"`
	StartedAt       *time.Time `json:"startedAt,omitempty"`
	FinishedAt      *time.Time `json:"finishedAt,omitempty"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	ClaimToken      string     `json:"-"`
	UnitID          string     `json:"-"`
	OwnerID         string     `json:"-"`
}

type deepCheckJobPage struct {
	Items      []deepCheckJob `json:"items"`
	NextCursor string         `json:"nextCursor,omitempty"`
}
type createDeepCheckJobCommand struct {
	TaskID, UnitID, OwnerID string
	Revision                int64
	ObjectIndex             int
	ResourceVersion         string
}

func (s *Service) deepCheckGateway() deepReviewerGateway {
	if s.deepReviewer != nil {
		return s.deepReviewer
	}
	if configured, ok := s.reviewer.(deepReviewerGateway); ok {
		return configured
	}
	return nil
}

func (s *Service) createDeepCheckJob(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "createDeepCheckJob", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "createDeepCheckJob", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "createDeepCheckJob", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "createDeepCheckJob", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "objectIndex") != nil {
		s.writeError(w, "createDeepCheckJob", errInvalidInput)
		return
	}
	expectedRevision, err := parseExpectedRevision(body)
	if err != nil {
		s.writeError(w, "createDeepCheckJob", err)
		return
	}
	requestedIndex, err := parseOptionalObjectIndex(body)
	if err != nil {
		s.writeError(w, "createDeepCheckJob", err)
		return
	}
	detail, err := s.store.get(r.Context(), unitID, ownerID, taskID)
	if err != nil {
		s.writeError(w, "createDeepCheckJob", err)
		return
	}
	if expectedRevision != detail.CurrentRevision {
		s.writeError(w, "createDeepCheckJob", &revisionConflict{CurrentRevision: detail.CurrentRevision, UpdatedAt: detail.UpdatedAt})
		return
	}
	content, err := decodeStoredContent(detail.Content)
	if err != nil {
		s.writeError(w, "createDeepCheckJob", errInvalidDraftContent)
		return
	}
	objectIndex := content.Selected
	if requestedIndex != nil {
		if *requestedIndex < 0 || *requestedIndex >= len(content.Objects) {
			s.writeError(w, "createDeepCheckJob", errInvalidInput)
			return
		}
		objectIndex = *requestedIndex
	}
	if err := requireTaskWritable(detail.Status); err != nil {
		s.writeError(w, "createDeepCheckJob", err)
		return
	}
	if s.assistant == nil {
		s.writeError(w, "createDeepCheckJob", errAssistantUnavailable)
		return
	}
	if s.deepCheckGateway() == nil {
		s.writeError(w, "createDeepCheckJob", errDeepReviewerUnavailable)
		return
	}
	cmd := createDeepCheckJobCommand{TaskID: taskID, UnitID: unitID, OwnerID: ownerID, Revision: detail.CurrentRevision, ObjectIndex: objectIndex, ResourceVersion: detail.ResourceVersion}
	job, created, err := s.store.createDeepCheckJob(r.Context(), unitID, ownerID, cmd)
	if err != nil {
		s.writeError(w, "createDeepCheckJob", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Location", "/api/operator/filing-assistant/tasks/"+taskID+"/deep-check-jobs/"+job.ID)
	if created {
		w.Header().Set("X-Filing-Job-Created", "true")
	} else {
		w.Header().Set("X-Filing-Job-Created", "false")
	}
	httpx.JSON(w, http.StatusAccepted, job)
}

func jobPathIDs(r *http.Request) (taskID, jobID string, ok bool) {
	taskID, ok = pathTaskID(r)
	if !ok {
		return "", "", false
	}
	jobID = r.PathValue("jobId")
	if !uuidRE.MatchString(jobID) {
		return "", "", false
	}
	return taskID, strings.ToLower(jobID), true
}

func (s *Service) getDeepCheckJob(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "getDeepCheckJob", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "getDeepCheckJob", errInvalidInput)
		return
	}
	taskID, jobID, ok := jobPathIDs(r)
	if !ok {
		s.writeError(w, "getDeepCheckJob", errNotFound)
		return
	}
	job, err := s.store.getDeepCheckJob(r.Context(), unitID, ownerID, taskID, jobID)
	if err != nil {
		s.writeError(w, "getDeepCheckJob", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, job)
}

func (s *Service) listDeepCheckJobs(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "listDeepCheckJobs", err)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "listDeepCheckJobs", errNotFound)
		return
	}
	limit, after, err := parseListQuery(r.URL.RawQuery)
	if err != nil {
		s.writeError(w, "listDeepCheckJobs", err)
		return
	}
	items, next, err := s.store.listDeepCheckJobs(r.Context(), unitID, ownerID, taskID, limit, after)
	if err != nil {
		s.writeError(w, "listDeepCheckJobs", err)
		return
	}
	if items == nil {
		items = []deepCheckJob{}
	}
	page := deepCheckJobPage{Items: items}
	if next != nil {
		page.NextCursor = encodeCursor(*next)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, page)
}

func (s *Service) cancelDeepCheckJob(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "cancelDeepCheckJob", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "cancelDeepCheckJob", errInvalidInput)
		return
	}
	taskID, jobID, ok := jobPathIDs(r)
	if !ok {
		s.writeError(w, "cancelDeepCheckJob", errNotFound)
		return
	}
	job, _, err := s.store.cancelDeepCheckJob(r.Context(), unitID, ownerID, taskID, jobID)
	if err != nil {
		s.writeError(w, "cancelDeepCheckJob", err)
		return
	}
	if job.Status == deepCheckJobRunning && job.CancelRequested {
		s.signalDeepCheckJobCancel(job.ID)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, job)
}

func (s *Service) registerDeepCheckJobCancel(jobID string, cancel context.CancelFunc) bool {
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	if s.jobCancels == nil {
		s.jobCancels = make(map[string]context.CancelFunc)
	}
	if _, exists := s.jobCancels[jobID]; exists {
		return false
	}
	s.jobCancels[jobID] = cancel
	return true
}
func (s *Service) unregisterDeepCheckJobCancel(jobID string) {
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	delete(s.jobCancels, jobID)
}
func (s *Service) signalDeepCheckJobCancel(jobID string) {
	s.jobMu.Lock()
	cancel := s.jobCancels[jobID]
	s.jobMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func deepCheckJobErrorCode(err error) string {
	if err == nil {
		return "internal_error"
	}
	var quota *quotaExceeded
	if errors.As(err, &quota) {
		return "quota_exceeded"
	}
	switch {
	case errors.Is(err, errTaskArchived):
		return "task_archived"
	case errors.Is(err, errAssistantUnavailable):
		return "assistant_unavailable"
	case errors.Is(err, errAssistantTimeout), errors.Is(err, context.DeadlineExceeded):
		return "assistant_timeout"
	case errors.Is(err, errAssistantProtocol):
		return "assistant_failed"
	case errors.Is(err, errDeepReviewerUnavailable):
		return "reviewer_unavailable"
	case errors.Is(err, errDeepReviewerTimeout):
		return "reviewer_timeout"
	case errors.Is(err, errDeepReviewerFailed), errors.Is(err, errDeepAuditProtocol):
		return "reviewer_failed"
	case errors.Is(err, errFilingEncryption), errors.Is(err, errFilingDecryption):
		return "storage_unavailable"
	case errors.Is(err, errNotFound):
		return "task_unavailable"
	case errors.Is(err, errInvalidDraftContent), errors.Is(err, errInvalidInput):
		return "invalid_draft"
	default:
		return "internal_error"
	}
}

// deepCheckJobPages 从固定历史修订与创建时绑定的resourceVersion重建双件输入；任务后续前进/切换默认对象不改变作业目标。
func (s *Service) deepCheckJobPages(ctx context.Context, job deepCheckJob) (TaskDetail, []numberedPage, error) {
	if s.assistant == nil {
		return TaskDetail{}, nil, errAssistantUnavailable
	}
	detail, err := s.store.get(ctx, job.UnitID, job.OwnerID, job.TaskID)
	if err != nil {
		return TaskDetail{}, nil, err
	}
	if err := requireTaskWritable(detail.Status); err != nil {
		return TaskDetail{}, nil, err
	}
	rev, err := s.store.getRevision(ctx, job.UnitID, job.OwnerID, job.TaskID, job.Revision)
	if err != nil {
		return TaskDetail{}, nil, err
	}
	content, err := decodeStoredContent(rev.Content)
	if err != nil {
		return TaskDetail{}, nil, errInvalidDraftContent
	}
	if job.ObjectIndex < 0 || job.ObjectIndex >= len(content.Objects) {
		return TaskDetail{}, nil, errInvalidDraftContent
	}
	guides, err := s.assistant.getGuides(ctx, job.ResourceVersion)
	if err != nil {
		return TaskDetail{}, nil, err
	}
	batch, err := buildDraftBatch(content, guides)
	if err != nil {
		return TaskDetail{}, nil, errInvalidDraftContent
	}
	batch.Selected = job.ObjectIndex
	pages, err := numberedPages(batch, guides)
	if err != nil {
		return TaskDetail{}, nil, errInvalidDraftContent
	}
	detail.CurrentRevision = job.Revision
	detail.ResourceVersion = job.ResourceVersion
	return detail, pages, nil
}

func (s *Service) processNextDeepCheckJob(ctx context.Context) (bool, error) {
	if _, err := s.store.recoverExpiredDeepCheckJobs(ctx, s.currentTime()); err != nil {
		return false, err
	}
	token, err := newUUID()
	if err != nil {
		return false, err
	}
	now := s.currentTime()
	job, ok, err := s.store.claimDeepCheckJob(ctx, token, deepCheckJobLease, now)
	if err != nil || !ok {
		return false, err
	}
	s.runClaimedDeepCheckJob(ctx, job)
	return true, nil
}

func (s *Service) runClaimedDeepCheckJob(parent context.Context, job deepCheckJob) {
	jobCtx, cancel := context.WithCancel(parent)
	if !s.registerDeepCheckJobCancel(job.ID, cancel) {
		cancel()
		return
	}
	defer s.unregisterDeepCheckJobCancel(job.ID)
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(deepCheckJobHeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ticker.C:
				owned, cancelRequested, err := s.store.heartbeatDeepCheckJob(jobCtx, job.ID, job.ClaimToken, deepCheckJobLease, s.currentTime())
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
	var record storedDeepCheck
	var execErr error
	if detail, pages, err := s.deepCheckJobPages(execCtx, job); err != nil {
		execErr = err
	} else {
		record, execErr = s.buildDeepCheckRecord(execCtx, detail, pages, job.ObjectIndex, s.deepCheckGateway())
	}
	finishCtx, cancelFinish := persistContext(context.Background())
	defer cancelFinish()
	if execErr == nil {
		_, completeErr := s.store.completeDeepCheckJob(finishCtx, job.UnitID, job.OwnerID, job.ID, job.ClaimToken, record)
		if completeErr == nil || errors.Is(completeErr, errDeepCheckJobCancelled) {
			return
		}
		execErr = completeErr
	}
	outcome := "failed"
	code := deepCheckJobErrorCode(execErr)
	if parent.Err() != nil && jobCtx.Err() != nil {
		outcome = "requeue"
		code = "worker_interrupted"
	}
	if _, err := s.store.finishDeepCheckJob(finishCtx, job.UnitID, job.OwnerID, job.ID, job.ClaimToken, outcome, code); err != nil && !errors.Is(err, errDeepCheckJobClaimLost) {
		slog.Warn("深度自查作业状态收尾失败", "error_type", "storage")
	}
}

// RunDeepCheckJobs 是manager进程内的有界持久worker循环；ctx取消会中止审核HTTP并在有界持久上下文内退回作业，硬崩溃遗留running由租约过期恢复。
func (s *Service) RunDeepCheckJobs(ctx context.Context) {
	ticker := time.NewTicker(deepCheckJobPollInterval)
	defer ticker.Stop()
	for {
		for {
			if ctx.Err() != nil {
				return
			}
			processed, err := s.processNextDeepCheckJob(ctx)
			if err != nil {
				if ctx.Err() == nil {
					slog.Warn("深度自查作业领取/恢复失败", "error_type", "storage")
				}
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
