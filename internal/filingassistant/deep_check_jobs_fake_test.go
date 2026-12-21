package filingassistant

import (
	"context"
	"sort"
	"time"
)

type memoryDeepCheckJob struct {
	job            deepCheckJob
	leaseExpiresAt time.Time
}

func (m *memoryStore) createDeepCheckJob(_ context.Context, unitID, ownerID string, cmd createDeepCheckJobCommand) (deepCheckJob, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, err := m.scopedLocked(unitID, ownerID, cmd.TaskID)
	if err != nil {
		return deepCheckJob{}, false, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return deepCheckJob{}, false, err
	}
	if task.current != cmd.Revision {
		return deepCheckJob{}, false, &revisionConflict{CurrentRevision: task.current, UpdatedAt: task.updatedAt}
	}
	if task.version != cmd.ResourceVersion {
		return deepCheckJob{}, false, errResourceVersionMismatch
	}
	for _, item := range m.deepCheckJobs {
		if item.job.TaskID == cmd.TaskID && item.job.Revision == cmd.Revision && item.job.ObjectIndex == cmd.ObjectIndex && (item.job.Status == deepCheckJobQueued || item.job.Status == deepCheckJobRunning) {
			return item.job, false, nil
		}
	}
	if err := m.checkDeepCheckQuotaLocked(unitID, ownerID, cmd.TaskID); err != nil {
		return deepCheckJob{}, false, err
	}
	now := m.now()
	id := testUUID()
	job := deepCheckJob{ID: id, TaskID: cmd.TaskID, UnitID: unitID, OwnerID: ownerID, Revision: cmd.Revision, ObjectIndex: cmd.ObjectIndex, ResourceVersion: cmd.ResourceVersion, Status: deepCheckJobQueued, CreatedAt: now, UpdatedAt: now}
	m.deepCheckJobs[id] = &memoryDeepCheckJob{job: job}
	return job, true, nil
}

func (m *memoryStore) getDeepCheckJob(_ context.Context, unitID, ownerID, taskID, jobID string) (deepCheckJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.deepCheckJobs[jobID]
	if !ok || item.job.UnitID != unitID || item.job.OwnerID != ownerID || item.job.TaskID != taskID {
		return deepCheckJob{}, errNotFound
	}
	return item.job, nil
}

func (m *memoryStore) listDeepCheckJobs(_ context.Context, unitID, ownerID, taskID string, limit int, after *listPosition) ([]deepCheckJob, *listPosition, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.scopedLocked(unitID, ownerID, taskID); err != nil {
		return nil, nil, err
	}
	items := make([]deepCheckJob, 0)
	for _, item := range m.deepCheckJobs {
		j := item.job
		if j.UnitID != unitID || j.OwnerID != ownerID || j.TaskID != taskID {
			continue
		}
		if after != nil && !(j.CreatedAt.Before(after.UpdatedAt) || (j.CreatedAt.Equal(after.UpdatedAt) && j.ID < after.ID)) {
			continue
		}
		items = append(items, j)
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		}
		return items[i].ID > items[j].ID
	})
	var next *listPosition
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		next = &listPosition{UpdatedAt: last.CreatedAt, ID: last.ID}
	}
	return items, next, nil
}

func (m *memoryStore) cancelDeepCheckJob(_ context.Context, unitID, ownerID, taskID, jobID string) (deepCheckJob, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.deepCheckJobs[jobID]
	if !ok || item.job.UnitID != unitID || item.job.OwnerID != ownerID || item.job.TaskID != taskID {
		return deepCheckJob{}, false, errNotFound
	}
	j := &item.job
	switch j.Status {
	case deepCheckJobQueued:
		now := m.now()
		j.Status = deepCheckJobCancelled
		j.CancelRequested = true
		j.FinishedAt = &now
		j.UpdatedAt = now
		return *j, false, nil
	case deepCheckJobRunning:
		j.CancelRequested = true
		j.UpdatedAt = m.now()
		return *j, true, nil
	default:
		return *j, false, errDeepCheckJobNotCancellable
	}
}

func (m *memoryStore) recoverExpiredDeepCheckJobs(_ context.Context, now time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var count int64
	for _, item := range m.deepCheckJobs {
		j := &item.job
		if j.Status != deepCheckJobRunning || !item.leaseExpiresAt.Before(now) {
			continue
		}
		count++
		if j.CancelRequested {
			j.Status = deepCheckJobCancelled
			j.FinishedAt = &now
		} else if j.Attempts >= maxDeepCheckJobAttempts {
			j.Status = deepCheckJobFailed
			j.ErrorCode = "worker_interrupted"
			j.FinishedAt = &now
		} else {
			j.Status = deepCheckJobQueued
			j.StartedAt = nil
			j.FinishedAt = nil
			j.ErrorCode = ""
		}
		j.UpdatedAt = now
		j.ClaimToken = ""
		item.leaseExpiresAt = time.Time{}
	}
	return count, nil
}

func (m *memoryStore) claimDeepCheckJob(_ context.Context, token string, lease time.Duration, now time.Time) (deepCheckJob, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var candidate *memoryDeepCheckJob
	for _, item := range m.deepCheckJobs {
		if item.job.Status != deepCheckJobQueued {
			continue
		}
		if candidate == nil || item.job.CreatedAt.Before(candidate.job.CreatedAt) || (item.job.CreatedAt.Equal(candidate.job.CreatedAt) && item.job.ID < candidate.job.ID) {
			candidate = item
		}
	}
	if candidate == nil {
		return deepCheckJob{}, false, nil
	}
	j := &candidate.job
	j.Status = deepCheckJobRunning
	j.Attempts++
	j.StartedAt = &now
	j.UpdatedAt = now
	j.ClaimToken = token
	j.CancelRequested = false
	candidate.leaseExpiresAt = now.Add(lease)
	return *j, true, nil
}

func (m *memoryStore) heartbeatDeepCheckJob(_ context.Context, jobID, token string, lease time.Duration, now time.Time) (bool, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.deepCheckJobs[jobID]
	if !ok || item.job.Status != deepCheckJobRunning || item.job.ClaimToken != token {
		return false, false, nil
	}
	item.leaseExpiresAt = now.Add(lease)
	return true, item.job.CancelRequested, nil
}

func (m *memoryStore) finishDeepCheckJob(_ context.Context, unitID, ownerID, jobID, token, outcome, errorCode string) (deepCheckJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.deepCheckJobs[jobID]
	if !ok || item.job.UnitID != unitID || item.job.OwnerID != ownerID || item.job.Status != deepCheckJobRunning || item.job.ClaimToken != token {
		return deepCheckJob{}, errDeepCheckJobClaimLost
	}
	j := &item.job
	now := m.now()
	j.ClaimToken = ""
	item.leaseExpiresAt = time.Time{}
	j.UpdatedAt = now
	if j.CancelRequested {
		outcome = "cancelled"
	}
	switch outcome {
	case "cancelled":
		j.Status = deepCheckJobCancelled
		j.FinishedAt = &now
		j.ErrorCode = ""
	case "requeue":
		if j.Attempts >= maxDeepCheckJobAttempts {
			j.Status = deepCheckJobFailed
			j.ErrorCode = "worker_interrupted"
			j.FinishedAt = &now
		} else {
			j.Status = deepCheckJobQueued
			j.StartedAt = nil
			j.FinishedAt = nil
			j.ErrorCode = ""
		}
	default:
		if errorCode == "" {
			errorCode = "internal_error"
		}
		j.Status = deepCheckJobFailed
		j.ErrorCode = errorCode
		j.FinishedAt = &now
	}
	return *j, nil
}

func (m *memoryStore) completeDeepCheckJob(_ context.Context, unitID, ownerID, jobID, token string, record storedDeepCheck) (storedDeepCheck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.deepCheckJobs[jobID]
	if !ok || item.job.UnitID != unitID || item.job.OwnerID != ownerID || item.job.Status != deepCheckJobRunning || item.job.ClaimToken != token {
		return storedDeepCheck{}, errDeepCheckJobClaimLost
	}
	j := &item.job
	if j.CancelRequested {
		now := m.now()
		j.Status = deepCheckJobCancelled
		j.FinishedAt = &now
		j.UpdatedAt = now
		j.ClaimToken = ""
		item.leaseExpiresAt = time.Time{}
		return storedDeepCheck{}, errDeepCheckJobCancelled
	}
	if record.TaskID != j.TaskID || record.Revision != j.Revision || record.ObjectIndex != j.ObjectIndex || record.ResourceVersion != j.ResourceVersion {
		return storedDeepCheck{}, errDeepAuditProtocol
	}
	task, err := m.scopedLocked(unitID, ownerID, record.TaskID)
	if err != nil {
		return storedDeepCheck{}, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return storedDeepCheck{}, err
	}
	if err := m.checkDeepCheckQuotaLocked(unitID, ownerID, record.TaskID); err != nil {
		return storedDeepCheck{}, err
	}
	now := m.now()
	record.ID = testUUID()
	record.CreatedAt = now
	m.deepChecks[record.ID] = memoryDeepCheck{unitID: unitID, ownerID: ownerID, record: record}
	j.Status = deepCheckJobSucceeded
	checkID := record.ID
	j.CheckID = &checkID
	j.FinishedAt = &now
	j.UpdatedAt = now
	j.ClaimToken = ""
	item.leaseExpiresAt = time.Time{}
	return record, nil
}
