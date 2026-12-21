package filingassistant

import (
	"context"
	"sort"
	"time"
)

type memoryImportJob struct {
	unitID, ownerID string
	job             importJob
	leaseExpiresAt  time.Time
}

func cloneImportJob(j importJob) importJob {
	cl := j
	cl.Original = append([]byte(nil), j.Original...)
	return cl
}
func activeImportJobIDs(m *memoryStore, unitID, ownerID, taskID, exclude string) (count int64, bytes int64) {
	for _, item := range m.importJobs {
		if item.unitID == unitID && item.ownerID == ownerID && item.job.TaskID == taskID && (item.job.Status == importJobQueued || item.job.Status == importJobRunning) && item.job.ID != exclude {
			count++
			bytes += int64(len(item.job.Original))
		}
	}
	return
}
func (m *memoryStore) createImportJob(_ context.Context, unitID, ownerID string, cmd createImportJobCommand) (importJob, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, err := m.scopedLocked(unitID, ownerID, cmd.TaskID)
	if err != nil {
		return importJob{}, false, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return importJob{}, false, err
	}
	if task.current != cmd.Revision {
		return importJob{}, false, &revisionConflict{CurrentRevision: task.current, UpdatedAt: task.updatedAt}
	}
	if task.version != cmd.ResourceVersion {
		return importJob{}, false, errResourceVersionMismatch
	}
	for _, item := range m.importJobs {
		j := item.job
		if j.TaskID == cmd.TaskID && j.Revision == cmd.Revision && j.ObjectIndex == cmd.ObjectIndex && j.MaterialKind == cmd.MaterialKind && j.FileDigest == digestHex(cmd.FileDigest[:]) && (j.Status == importJobQueued || j.Status == importJobRunning) {
			return cloneImportJob(j), false, nil
		}
	}
	count := int64(0)
	bytes := int64(0)
	for _, item := range m.imports {
		if item.unitID == unitID && item.ownerID == ownerID && item.record.TaskID == cmd.TaskID {
			count++
			bytes += int64(len(item.original))
		}
	}
	jc, jb := activeImportJobIDs(m, unitID, ownerID, cmd.TaskID, "")
	if err := importQuotaError(count+jc, bytes+jb, int64(len(cmd.Original))); err != nil {
		return importJob{}, false, err
	}
	now := m.now()
	id := testUUID()
	job := importJob{ID: id, TaskID: cmd.TaskID, Revision: cmd.Revision, ObjectIndex: cmd.ObjectIndex, ResourceVersion: cmd.ResourceVersion, MaterialKind: cmd.MaterialKind, FileName: cmd.FileName, FileDigest: digestHex(cmd.FileDigest[:]), Status: importJobQueued, CreatedAt: now, UpdatedAt: now, UnitID: unitID, OwnerID: ownerID, Original: append([]byte(nil), cmd.Original...)}
	m.importJobs[id] = &memoryImportJob{unitID: unitID, ownerID: ownerID, job: job}
	return cloneImportJob(job), true, nil
}
func (m *memoryStore) getImportJob(_ context.Context, unitID, ownerID, taskID, jobID string) (importJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.importJobs[jobID]
	if !ok || item.unitID != unitID || item.ownerID != ownerID || item.job.TaskID != taskID {
		return importJob{}, errNotFound
	}
	return cloneImportJob(item.job), nil
}
func (m *memoryStore) listImportJobs(_ context.Context, unitID, ownerID, taskID string, limit int, after *listPosition) ([]importJob, *listPosition, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.scopedLocked(unitID, ownerID, taskID); err != nil {
		return nil, nil, err
	}
	items := []importJob{}
	for _, it := range m.importJobs {
		j := it.job
		if it.unitID != unitID || it.ownerID != ownerID || j.TaskID != taskID {
			continue
		}
		if after != nil && !(j.CreatedAt.Before(after.UpdatedAt) || (j.CreatedAt.Equal(after.UpdatedAt) && j.ID < after.ID)) {
			continue
		}
		items = append(items, cloneImportJob(j))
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
func (m *memoryStore) cancelImportJob(_ context.Context, unitID, ownerID, taskID, jobID string) (importJob, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.importJobs[jobID]
	if !ok || it.unitID != unitID || it.ownerID != ownerID || it.job.TaskID != taskID {
		return importJob{}, false, errNotFound
	}
	j := &it.job
	switch j.Status {
	case importJobQueued:
		now := m.now()
		j.Status = importJobCancelled
		j.CancelRequested = true
		j.FinishedAt = &now
		j.UpdatedAt = now
		j.Original = nil
		return cloneImportJob(*j), false, nil
	case importJobRunning:
		j.CancelRequested = true
		j.UpdatedAt = m.now()
		return cloneImportJob(*j), true, nil
	default:
		return cloneImportJob(*j), false, errImportJobNotCancellable
	}
}
func (m *memoryStore) claimImportJob(_ context.Context, token string, lease time.Duration, now time.Time) (importJob, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var pick *memoryImportJob
	for _, it := range m.importJobs {
		if it.job.Status != importJobQueued {
			continue
		}
		if pick == nil || it.job.CreatedAt.Before(pick.job.CreatedAt) || (it.job.CreatedAt.Equal(pick.job.CreatedAt) && it.job.ID < pick.job.ID) {
			pick = it
		}
	}
	if pick == nil {
		return importJob{}, false, nil
	}
	j := &pick.job
	j.Status = importJobRunning
	j.Attempts++
	j.StartedAt = &now
	j.UpdatedAt = now
	j.ClaimToken = token
	j.CancelRequested = false
	pick.leaseExpiresAt = now.Add(lease)
	return cloneImportJob(*j), true, nil
}
func (m *memoryStore) materializeImportJob(_ context.Context, unitID, ownerID, jobID string) (importJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.importJobs[jobID]
	if !ok || it.unitID != unitID || it.ownerID != ownerID {
		return importJob{}, errNotFound
	}
	return cloneImportJob(it.job), nil
}
func (m *memoryStore) heartbeatImportJob(_ context.Context, jobID, token string, lease time.Duration, now time.Time) (bool, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.importJobs[jobID]
	if !ok || it.job.Status != importJobRunning || it.job.ClaimToken != token {
		return false, false, nil
	}
	it.leaseExpiresAt = now.Add(lease)
	return true, it.job.CancelRequested, nil
}
func (m *memoryStore) recoverExpiredImportJobs(_ context.Context, now time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, it := range m.importJobs {
		j := &it.job
		if j.Status != importJobRunning || !it.leaseExpiresAt.Before(now) {
			continue
		}
		n++
		if j.CancelRequested {
			j.Status = importJobCancelled
			j.FinishedAt = &now
			j.Original = nil
		} else if j.Attempts >= maxImportJobAttempts {
			j.Status = importJobFailed
			j.ErrorCode = "worker_interrupted"
			j.FinishedAt = &now
			j.Original = nil
		} else {
			j.Status = importJobQueued
			j.StartedAt = nil
			j.FinishedAt = nil
			j.ErrorCode = ""
		}
		j.ClaimToken = ""
		j.UpdatedAt = now
		it.leaseExpiresAt = time.Time{}
	}
	return n, nil
}
func (m *memoryStore) finishImportJob(_ context.Context, unitID, ownerID, jobID, token, outcome, errorCode string) (importJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.importJobs[jobID]
	if !ok || it.unitID != unitID || it.ownerID != ownerID || it.job.Status != importJobRunning || it.job.ClaimToken != token {
		return importJob{}, errImportJobClaimLost
	}
	j := &it.job
	now := m.now()
	j.ClaimToken = ""
	it.leaseExpiresAt = time.Time{}
	j.UpdatedAt = now
	if j.CancelRequested {
		outcome = "cancelled"
	}
	switch outcome {
	case "cancelled":
		j.Status = importJobCancelled
		j.FinishedAt = &now
		j.ErrorCode = ""
		j.Original = nil
	case "requeue":
		if j.Attempts >= maxImportJobAttempts {
			j.Status = importJobFailed
			j.ErrorCode = "worker_interrupted"
			j.FinishedAt = &now
			j.Original = nil
		} else {
			j.Status = importJobQueued
			j.StartedAt = nil
			j.FinishedAt = nil
			j.ErrorCode = ""
		}
	default:
		if errorCode == "" {
			errorCode = "internal_error"
		}
		j.Status = importJobFailed
		j.ErrorCode = errorCode
		j.FinishedAt = &now
		j.Original = nil
	}
	return cloneImportJob(*j), nil
}
func (m *memoryStore) completeImportJob(_ context.Context, unitID, ownerID, jobID, token string, cmd createImportCommand) (importRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.importJobs[jobID]
	if !ok || it.unitID != unitID || it.ownerID != ownerID || it.job.Status != importJobRunning || it.job.ClaimToken != token {
		return importRecord{}, errImportJobClaimLost
	}
	j := &it.job
	now := m.now()
	if j.CancelRequested {
		j.Status = importJobCancelled
		j.FinishedAt = &now
		j.UpdatedAt = now
		j.ClaimToken = ""
		j.Original = nil
		return importRecord{}, errImportJobCancelled
	}
	task, err := m.scopedLocked(unitID, ownerID, cmd.TaskID)
	if err != nil {
		return importRecord{}, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return importRecord{}, err
	}
	count := int64(0)
	bytes := int64(0)
	for _, im := range m.imports {
		if im.unitID == unitID && im.ownerID == ownerID && im.record.TaskID == cmd.TaskID {
			count++
			bytes += int64(len(im.original))
		}
	}
	jc, jb := activeImportJobIDs(m, unitID, ownerID, cmd.TaskID, jobID)
	if err := importQuotaError(count+jc, bytes+jb, int64(len(cmd.OriginalBytes))); err != nil {
		return importRecord{}, err
	}
	id := testUUID()
	record := importRecord{ID: id, TaskID: cmd.TaskID, Revision: cmd.Revision, ObjectIndex: cmd.ObjectIndex, MaterialKind: cmd.MaterialKind, FileName: cmd.FileName, FileDigest: digestHex(cmd.FileDigest[:]), ExtractionStatus: cmd.ExtractionStatus, ReviewerRevision: cmd.ReviewerRevision, ResourceVersion: cmd.ResourceVersion, GuideVersion: cmd.GuideVersion, MappingVersion: cmd.MappingVersion, Extraction: append([]byte(nil), cmd.Extraction...), Proposal: append([]byte(nil), cmd.Proposal...), Counts: append([]byte(nil), cmd.Counts...), CreatedAt: now}
	m.imports[id] = memoryImport{unitID: unitID, ownerID: ownerID, record: cloneImportRecord(record), original: append([]byte(nil), cmd.OriginalBytes...)}
	j.Status = importJobSucceeded
	j.ImportID = &id
	j.FinishedAt = &now
	j.UpdatedAt = now
	j.ClaimToken = ""
	j.Original = nil
	return cloneImportRecord(record), nil
}
