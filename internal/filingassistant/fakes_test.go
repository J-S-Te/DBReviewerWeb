package filingassistant

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// memoryStore 是仅用于无数据库 HTTP 测试的事务化替身；真实 SQL 语义由隔离 PostgreSQL 测试核对。
type memoryStore struct {
	mu            sync.Mutex
	tasks         map[string]*memoryTask
	requests      map[string]memoryRequest
	checks        map[string]memoryCheck
	imports       map[string]memoryImport
	applications  []memoryApplication
	deepChecks    map[string]memoryDeepCheck
	deepCheckJobs map[string]*memoryDeepCheckJob
	formalLinks   map[string]memoryFormalLink
	importJobs    map[string]*memoryImportJob
	formalFilings map[string]memoryFormalFiling
	handoffs      map[string]memoryHandoff
}

type memoryHandoff struct {
	unitID  string
	ownerID string
	record  storedHandoff
}

type memoryDeepCheck struct {
	unitID  string
	ownerID string
	record  storedDeepCheck
}

type memoryImport struct {
	unitID   string
	ownerID  string
	record   importRecord
	original []byte
}

type memoryApplication struct {
	unitID         string
	ownerID        string
	taskID         string
	application    importApplication
	createdAt      time.Time
	undone         bool
	undoneAt       *time.Time
	undoneRevision *int64
}

type memoryCheck struct {
	unitID      string
	ownerID     string
	check       storedCheck
	archive     []byte
	archiveSize int64
}

type memoryTask struct {
	id         string
	unitID     string
	ownerID    string
	title      string
	status     string
	archivedAt *time.Time
	version    string
	current    int64
	createdAt  time.Time
	updatedAt  time.Time
	revisions  []RevisionDetail
	digests    [][32]byte
}

type memoryRequest struct {
	action                 string
	digest                 [32]byte
	taskID                 string
	revision               int64
	refreshPreviousVersion string
	refreshNewVersion      string
	refreshChanged         bool
}

func newMemoryStore() *memoryStore {
	return &memoryStore{tasks: make(map[string]*memoryTask), requests: make(map[string]memoryRequest), checks: make(map[string]memoryCheck), imports: make(map[string]memoryImport), deepChecks: make(map[string]memoryDeepCheck), deepCheckJobs: make(map[string]*memoryDeepCheckJob), formalLinks: make(map[string]memoryFormalLink), formalFilings: make(map[string]memoryFormalFiling), importJobs: make(map[string]*memoryImportJob), handoffs: make(map[string]memoryHandoff)}
}

func (m *memoryStore) now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

func testUUID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic(err)
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(value[:])
	return encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:32]
}

func opKey(unitID, ownerID, operationID string) string {
	return unitID + "\x00" + ownerID + "\x00" + operationID
}

func cloneRaw(raw json.RawMessage) json.RawMessage { return append(json.RawMessage(nil), raw...) }

func cloneParent(parent *int64) *int64 {
	if parent == nil {
		return nil
	}
	value := *parent
	return &value
}

func (m *memoryStore) replayLocked(unitID, ownerID, operationID, action string, digest [32]byte) (Receipt, bool, error) {
	request, found := m.requests[opKey(unitID, ownerID, operationID)]
	if !found {
		return Receipt{}, false, nil
	}
	if request.action != action || request.digest != digest {
		return Receipt{}, true, errOperationConflict
	}
	return Receipt{TaskID: request.taskID, Revision: request.revision}, true, nil
}

func (m *memoryStore) create(_ context.Context, unitID, ownerID string, cmd createCommand) (Receipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if receipt, found, err := m.replayLocked(unitID, ownerID, cmd.OperationID, actionCreate, cmd.RequestDigest); found {
		return receipt, err
	}
	taskCount := 0
	for _, existing := range m.tasks {
		if existing.unitID == unitID && existing.ownerID == ownerID {
			taskCount++
		}
	}
	if taskCount >= maxTasksPerOwner {
		return Receipt{}, quotaError(quotaDimensionTasks, maxTasksPerOwner)
	}
	now := m.now()
	id := testUUID()
	task := &memoryTask{id: id, unitID: unitID, ownerID: ownerID, title: cmd.Title, status: "active", version: cmd.ResourceVersion, current: 1, createdAt: now, updatedAt: now}
	task.revisions = append(task.revisions, RevisionDetail{Revision: 1, Actor: ownerID, Source: sourceCreate, ChangeSummary: "创建填报任务", Content: cloneRaw(cmd.Content), ContentDigest: digestHex(cmd.ContentDigest[:]), CreatedAt: now})
	task.digests = append(task.digests, cmd.ContentDigest)
	m.tasks[id] = task
	m.requests[opKey(unitID, ownerID, cmd.OperationID)] = memoryRequest{action: actionCreate, digest: cmd.RequestDigest, taskID: id, revision: 1}
	return Receipt{TaskID: id, Revision: 1}, nil
}

func (m *memoryStore) list(_ context.Context, unitID, ownerID string, limit int, after *listPosition) ([]TaskSummary, *listPosition, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := make([]TaskSummary, 0)
	for _, task := range m.tasks {
		if task.unitID == unitID && task.ownerID == ownerID {
			var archivedAt *time.Time
			if task.archivedAt != nil {
				copied := *task.archivedAt
				archivedAt = &copied
			}
			items = append(items, TaskSummary{ID: task.id, Title: task.title, Status: task.status, ArchivedAt: archivedAt, ResourceVersion: task.version, CurrentRevision: task.current, CreatedAt: task.createdAt, UpdatedAt: task.updatedAt})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		}
		return items[i].ID > items[j].ID
	})
	filtered := make([]TaskSummary, 0, len(items))
	for _, item := range items {
		if after != nil {
			if item.UpdatedAt.After(after.UpdatedAt) || (item.UpdatedAt.Equal(after.UpdatedAt) && item.ID >= after.ID) {
				continue
			}
		}
		filtered = append(filtered, item)
	}
	if len(filtered) > limit {
		last := filtered[limit-1]
		return filtered[:limit], &listPosition{UpdatedAt: last.UpdatedAt, ID: last.ID}, nil
	}
	return filtered, nil, nil
}

func (m *memoryStore) unarchive(_ context.Context, unitID, ownerID, taskID, _ string, now time.Time) (taskUnarchiveResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, err := m.scopedLocked(unitID, ownerID, taskID)
	if err != nil {
		return taskUnarchiveResult{}, err
	}
	if task.status != "archived" || task.archivedAt == nil {
		return taskUnarchiveResult{}, errTaskNotArchived
	}
	if task.archivedAt.Before(now.UTC().Add(-RetentionRestoreDays * 24 * time.Hour)) {
		return taskUnarchiveResult{}, errRestoreWindowExpired
	}
	task.status = "active"
	task.archivedAt = nil
	task.updatedAt = now.UTC()
	return taskUnarchiveResult{TaskID: task.id, Revision: task.current}, nil
}

func (m *memoryStore) scopedLocked(unitID, ownerID, taskID string) (*memoryTask, error) {
	task, ok := m.tasks[taskID]
	if !ok || task.unitID != unitID || task.ownerID != ownerID {
		return nil, errNotFound
	}
	return task, nil
}

func (m *memoryStore) get(_ context.Context, unitID, ownerID, taskID string) (TaskDetail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, err := m.scopedLocked(unitID, ownerID, taskID)
	if err != nil {
		return TaskDetail{}, err
	}
	revision := task.revisions[len(task.revisions)-1]
	var archivedAt *time.Time
	if task.archivedAt != nil {
		copied := *task.archivedAt
		archivedAt = &copied
	}
	return TaskDetail{ID: task.id, Title: task.title, Status: task.status, ArchivedAt: archivedAt, ResourceVersion: task.version, CurrentRevision: task.current, CreatedAt: task.createdAt, UpdatedAt: task.updatedAt, Content: cloneRaw(revision.Content), ContentDigest: revision.ContentDigest, ParentRevision: cloneParent(revision.ParentRevision), Actor: revision.Actor, Source: revision.Source, ChangeSummary: revision.ChangeSummary, RevisionCreatedAt: revision.CreatedAt}, nil
}

func (m *memoryStore) save(_ context.Context, unitID, ownerID string, cmd saveCommand) (Receipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if receipt, found, err := m.replayLocked(unitID, ownerID, cmd.OperationID, actionSave, cmd.RequestDigest); found {
		return receipt, err
	}
	task, err := m.scopedLocked(unitID, ownerID, cmd.TaskID)
	if err != nil {
		return Receipt{}, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return Receipt{}, err
	}
	if task.current != cmd.ExpectedRevision {
		return Receipt{}, &revisionConflict{CurrentRevision: task.current, UpdatedAt: task.updatedAt}
	}
	if task.digests[len(task.digests)-1] == cmd.ContentDigest {
		m.requests[opKey(unitID, ownerID, cmd.OperationID)] = memoryRequest{action: actionSave, digest: cmd.RequestDigest, taskID: task.id, revision: task.current}
		return Receipt{TaskID: task.id, Revision: task.current}, nil
	}
	if len(task.revisions) >= maxRevisionsPerTask {
		return Receipt{}, quotaError(quotaDimensionRevisions, maxRevisionsPerTask)
	}
	now := m.now()
	parent := task.current
	newRevision := parent + 1
	task.revisions = append(task.revisions, RevisionDetail{Revision: newRevision, ParentRevision: &parent, Actor: ownerID, Source: cmd.Source, ChangeSummary: cmd.ChangeSummary, Content: cloneRaw(cmd.Content), ContentDigest: digestHex(cmd.ContentDigest[:]), CreatedAt: now})
	task.digests = append(task.digests, cmd.ContentDigest)
	task.current = newRevision
	task.version = cmd.ResourceVersion
	task.updatedAt = now
	m.requests[opKey(unitID, ownerID, cmd.OperationID)] = memoryRequest{action: actionSave, digest: cmd.RequestDigest, taskID: task.id, revision: newRevision}
	return Receipt{TaskID: task.id, Revision: newRevision}, nil
}

func (m *memoryStore) listRevisions(_ context.Context, unitID, ownerID, taskID string) ([]RevisionSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, err := m.scopedLocked(unitID, ownerID, taskID)
	if err != nil {
		return nil, err
	}
	items := make([]RevisionSummary, 0, len(task.revisions))
	for index := len(task.revisions) - 1; index >= 0; index-- {
		revision := task.revisions[index]
		items = append(items, RevisionSummary{Revision: revision.Revision, ParentRevision: cloneParent(revision.ParentRevision), Actor: revision.Actor, Source: revision.Source, ChangeSummary: revision.ChangeSummary, ContentDigest: revision.ContentDigest, CreatedAt: revision.CreatedAt})
	}
	return items, nil
}

func (m *memoryStore) getRevision(_ context.Context, unitID, ownerID, taskID string, revision int64) (RevisionDetail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, err := m.scopedLocked(unitID, ownerID, taskID)
	if err != nil {
		return RevisionDetail{}, err
	}
	if revision < 1 || revision > int64(len(task.revisions)) {
		return RevisionDetail{}, errNotFound
	}
	found := task.revisions[revision-1]
	found.Content = cloneRaw(found.Content)
	found.ParentRevision = cloneParent(found.ParentRevision)
	return found, nil
}

func (m *memoryStore) restore(_ context.Context, unitID, ownerID string, cmd restoreCommand) (Receipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if receipt, found, err := m.replayLocked(unitID, ownerID, cmd.OperationID, actionRestore, cmd.RequestDigest); found {
		return receipt, err
	}
	task, err := m.scopedLocked(unitID, ownerID, cmd.TaskID)
	if err != nil {
		return Receipt{}, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return Receipt{}, err
	}
	if task.current != cmd.ExpectedRevision {
		return Receipt{}, &revisionConflict{CurrentRevision: task.current, UpdatedAt: task.updatedAt}
	}
	if cmd.FromRevision < 1 || cmd.FromRevision > int64(len(task.revisions)) {
		return Receipt{}, errRevisionNotFound
	}
	if len(task.revisions) >= maxRevisionsPerTask {
		return Receipt{}, quotaError(quotaDimensionRevisions, maxRevisionsPerTask)
	}
	old := task.revisions[cmd.FromRevision-1]
	oldDigest := task.digests[cmd.FromRevision-1]
	now := m.now()
	parent := task.current
	newRevision := parent + 1
	copyRevision := RevisionDetail{Revision: newRevision, ParentRevision: &parent, Actor: ownerID, Source: sourceRestore, ChangeSummary: fmt.Sprintf("恢复自第 %d 版", cmd.FromRevision), Content: cloneRaw(old.Content), ContentDigest: digestHex(oldDigest[:]), CreatedAt: now}
	task.revisions = append(task.revisions, copyRevision)
	task.digests = append(task.digests, oldDigest)
	task.current = newRevision
	task.updatedAt = now
	m.requests[opKey(unitID, ownerID, cmd.OperationID)] = memoryRequest{action: actionRestore, digest: cmd.RequestDigest, taskID: task.id, revision: newRevision}
	return Receipt{TaskID: task.id, Revision: newRevision}, nil
}

func cloneStoredCheck(check storedCheck) storedCheck {
	cloned := check
	if check.Report != nil {
		report := preflightReport{CheckedCount: check.Report.CheckedCount, Issues: append([]preflightIssue(nil), check.Report.Issues...)}
		cloned.Report = &report
	}
	cloned.SkipItems = append([]skipItem(nil), check.SkipItems...)
	return cloned
}

func (m *memoryStore) createCheck(_ context.Context, unitID, ownerID string, record storedCheck) (storedCheck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, err := m.scopedLocked(unitID, ownerID, record.TaskID)
	if err != nil {
		return storedCheck{}, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return storedCheck{}, err
	}
	found := false
	for _, revision := range m.tasks[record.TaskID].revisions {
		if revision.Revision == record.Revision {
			found = true
		}
	}
	if !found {
		return storedCheck{}, errNotFound
	}
	record.ID = testUUID()
	record.CreatedAt = m.now()
	if record.SkipItems == nil {
		record.SkipItems = []skipItem{}
	}
	m.checks[record.ID] = memoryCheck{unitID: unitID, ownerID: ownerID, check: cloneStoredCheck(record)}
	return cloneStoredCheck(record), nil
}

func (m *memoryStore) createExportCheck(_ context.Context, unitID, ownerID string, record storedCheck, archive io.Reader) (storedCheck, error) {
	if record.Kind != checkKindExport || archive == nil {
		return storedCheck{}, errors.New("invalid export archive input")
	}
	payload, err := io.ReadAll(io.LimitReader(archive, maxAssistantArchiveBytes+1))
	if err != nil || len(payload) == 0 || len(payload) > maxAssistantArchiveBytes {
		return storedCheck{}, errors.New("invalid export archive bytes")
	}
	resultDigest, err := decodeDigest(record.ResultDigest)
	if err != nil {
		return storedCheck{}, err
	}
	if _, err := decodeDigest(record.InputDigest); err != nil {
		return storedCheck{}, err
	}
	actual := sha256.Sum256(payload)
	if !bytes.Equal(actual[:], resultDigest) {
		return storedCheck{}, errors.New("export archive digest mismatch")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	task, err := m.scopedLocked(unitID, ownerID, record.TaskID)
	if err != nil {
		return storedCheck{}, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return storedCheck{}, err
	}
	found := false
	for _, revision := range task.revisions {
		if revision.Revision == record.Revision {
			found = true
		}
	}
	if !found {
		return storedCheck{}, errNotFound
	}
	var used int64
	for _, item := range m.checks {
		if item.unitID == unitID && item.ownerID == ownerID && item.check.TaskID == record.TaskID {
			size := item.archiveSize
			if size == 0 {
				size = int64(len(item.archive))
			}
			used += size
		}
	}
	incoming := int64(len(payload))
	if incoming > maxExportArchiveBytesPerTask || used > maxExportArchiveBytesPerTask-incoming {
		return storedCheck{}, quotaError(quotaDimensionExportArchiveBytes, maxExportArchiveBytesPerTask)
	}
	record.ID = testUUID()
	record.CreatedAt = m.now()
	if record.SkipItems == nil {
		record.SkipItems = []skipItem{}
	}
	m.checks[record.ID] = memoryCheck{unitID: unitID, ownerID: ownerID, check: cloneStoredCheck(record), archive: append([]byte(nil), payload...), archiveSize: incoming}
	return cloneStoredCheck(record), nil
}

func (m *memoryStore) getExportArchive(_ context.Context, unitID, ownerID, taskID, checkID string) (storedExportArchive, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.checks[checkID]
	if !ok || item.unitID != unitID || item.ownerID != ownerID || item.check.TaskID != taskID || item.check.Kind != checkKindExport {
		return storedExportArchive{}, errNotFound
	}
	if len(item.archive) == 0 {
		return storedExportArchive{}, errExportArchiveUnavailable
	}
	return storedExportArchive{CheckID: item.check.ID, TaskID: item.check.TaskID, Revision: item.check.Revision, ObjectIndex: item.check.ObjectIndex, ResultDigest: item.check.ResultDigest, ArchiveSize: int64(len(item.archive)), ArchiveDigest: digestBytes(item.archive), Archive: append([]byte(nil), item.archive...), CreatedAt: item.check.CreatedAt}, nil
}

func (m *memoryStore) getCheck(_ context.Context, unitID, ownerID, taskID, checkID string) (storedCheck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.checks[checkID]
	if !ok || item.unitID != unitID || item.ownerID != ownerID || item.check.TaskID != taskID {
		return storedCheck{}, errNotFound
	}
	return cloneStoredCheck(item.check), nil
}

func (m *memoryStore) latestPreflight(_ context.Context, unitID, ownerID, taskID string, revision int64, objectIndex int, resourceVersion string) (storedCheck, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *storedCheck
	for _, item := range m.checks {
		check := item.check
		if item.unitID != unitID || item.ownerID != ownerID || check.TaskID != taskID || check.Kind != checkKindPreflight ||
			check.Revision != revision || check.ObjectIndex != objectIndex || check.ResourceVersion != resourceVersion {
			continue
		}
		if best == nil || check.CreatedAt.After(best.CreatedAt) || (check.CreatedAt.Equal(best.CreatedAt) && check.ID > best.ID) {
			copy := check
			best = &copy
		}
	}
	if best == nil {
		return storedCheck{}, false, nil
	}
	return cloneStoredCheck(*best), true, nil
}

func cloneImportRecord(record importRecord) importRecord {
	record.Extraction = append(json.RawMessage(nil), record.Extraction...)
	record.Proposal = append(json.RawMessage(nil), record.Proposal...)
	record.Counts = append(json.RawMessage(nil), record.Counts...)
	return record
}

func (m *memoryStore) createImport(_ context.Context, unitID, ownerID string, cmd createImportCommand) (importRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, err := m.scopedLocked(unitID, ownerID, cmd.TaskID)
	if err != nil {
		return importRecord{}, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return importRecord{}, err
	}
	if task.current != cmd.Revision {
		return importRecord{}, &revisionConflict{CurrentRevision: task.current, UpdatedAt: task.updatedAt}
	}
	count, bytes := 0, int64(0)
	for _, existing := range m.imports {
		if existing.unitID == unitID && existing.ownerID == ownerID && existing.record.TaskID == cmd.TaskID {
			count++
			bytes += int64(len(existing.original))
		}
	}
	for _, item := range m.importJobs {
		if item.job.Status == importJobQueued || item.job.Status == importJobRunning {
			if item.unitID == unitID && item.ownerID == ownerID && item.job.TaskID == cmd.TaskID {
				count++
				bytes += int64(len(item.job.Original))
			}
		}
	}
	if err := importQuotaError(int64(count), bytes, int64(len(cmd.OriginalBytes))); err != nil {
		return importRecord{}, err
	}
	now := m.now()
	id := testUUID()
	record := importRecord{ID: id, TaskID: cmd.TaskID, Revision: cmd.Revision, ObjectIndex: cmd.ObjectIndex, MaterialKind: cmd.MaterialKind,
		FileName: cmd.FileName, FileDigest: digestHex(cmd.FileDigest[:]), ExtractionStatus: cmd.ExtractionStatus,
		ReviewerRevision: cmd.ReviewerRevision, ResourceVersion: cmd.ResourceVersion, GuideVersion: cmd.GuideVersion,
		MappingVersion: cmd.MappingVersion, Extraction: append(json.RawMessage(nil), cmd.Extraction...),
		Proposal: append(json.RawMessage(nil), cmd.Proposal...), Counts: append(json.RawMessage(nil), cmd.Counts...), CreatedAt: now}
	m.imports[id] = memoryImport{unitID: unitID, ownerID: ownerID, record: cloneImportRecord(record), original: append([]byte(nil), cmd.OriginalBytes...)}
	return cloneImportRecord(record), nil
}

func (m *memoryStore) importLocked(unitID, ownerID, taskID, importID string) (memoryImport, error) {
	item, ok := m.imports[strings.ToLower(importID)]
	if !ok || item.unitID != unitID || item.ownerID != ownerID || item.record.TaskID != taskID {
		return memoryImport{}, errNotFound
	}
	return item, nil
}

func (m *memoryStore) withMemoryAdoptionLocked(record importRecord, unitID, ownerID string) importRecord {
	var latest *memoryApplication
	for index := range m.applications {
		application := &m.applications[index]
		if application.unitID != unitID || application.ownerID != ownerID || application.taskID != record.TaskID || application.application.ImportID != record.ID {
			continue
		}
		if latest == nil || application.createdAt.After(latest.createdAt) || (application.createdAt.Equal(latest.createdAt) && application.application.ID > latest.application.ID) {
			latest = application
		}
	}
	if latest == nil {
		record.AdoptionStatus = adoptionNeverApplied
		return record
	}
	record.AdoptionStatus = adoptionApplied
	appliedRevision := latest.application.ResultRevision
	appliedAt := latest.createdAt
	record.AppliedRevision = &appliedRevision
	record.AppliedAt = &appliedAt
	if latest.undone && latest.undoneAt != nil {
		record.AdoptionStatus = adoptionUndone
		undoneAt := *latest.undoneAt
		record.UndoneAt = &undoneAt
		if latest.undoneRevision != nil {
			undoneRevision := *latest.undoneRevision
			record.UndoneRevision = &undoneRevision
		}
	}
	return record
}

func (m *memoryStore) getImport(_ context.Context, unitID, ownerID, taskID, importID string) (importRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, err := m.importLocked(unitID, ownerID, taskID, importID)
	if err != nil {
		return importRecord{}, err
	}
	return m.withMemoryAdoptionLocked(cloneImportRecord(item.record), unitID, ownerID), nil
}

func (m *memoryStore) listImports(_ context.Context, unitID, ownerID, taskID string, limit int, after *listPosition, filter importListFilter) ([]importSummary, *listPosition, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.scopedLocked(unitID, ownerID, taskID); err != nil {
		return nil, nil, err
	}
	items := make([]importSummary, 0)
	for _, item := range m.imports {
		if item.unitID == unitID && item.ownerID == ownerID && item.record.TaskID == taskID {
			record := m.withMemoryAdoptionLocked(cloneImportRecord(item.record), unitID, ownerID)
			summary := importSummaryFromRecord(record)
			if !filter.matches(summary) {
				continue
			}
			items = append(items, summary)
		}
	}
	sort.Slice(items, func(left, right int) bool {
		if !items[left].CreatedAt.Equal(items[right].CreatedAt) {
			return items[left].CreatedAt.After(items[right].CreatedAt)
		}
		return items[left].ImportID > items[right].ImportID
	})
	filtered := make([]importSummary, 0, len(items))
	for _, item := range items {
		if after != nil {
			if item.CreatedAt.After(after.UpdatedAt) || (item.CreatedAt.Equal(after.UpdatedAt) && item.ImportID >= after.ID) {
				continue
			}
		}
		filtered = append(filtered, item)
	}
	if len(filtered) > limit {
		last := filtered[limit-1]
		return filtered[:limit], &listPosition{UpdatedAt: last.CreatedAt, ID: last.ImportID}, nil
	}
	return filtered, nil, nil
}

func (m *memoryStore) getImportOriginal(_ context.Context, unitID, ownerID, taskID, importID string) (importOriginal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, err := m.importLocked(unitID, ownerID, taskID, importID)
	if err != nil {
		return importOriginal{}, err
	}
	return importOriginal{FileName: item.record.FileName, FileDigest: item.record.FileDigest, Data: append([]byte(nil), item.original...)}, nil
}

func (m *memoryStore) refreshResourceVersion(_ context.Context, unitID, ownerID string, command resourceRefreshCommand) (resourceRefreshResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if stored, found := m.requests[opKey(unitID, ownerID, command.OperationID)]; found {
		if stored.action != actionSave || stored.digest != command.RequestDigest || !stored.refreshChanged {
			return resourceRefreshResult{}, errOperationConflict
		}
		return resourceRefreshResult{TaskID: stored.taskID, Revision: stored.revision, PreviousResourceVersion: stored.refreshPreviousVersion, ResourceVersion: stored.refreshNewVersion, Changed: true}, nil
	}
	task, err := m.scopedLocked(unitID, ownerID, command.TaskID)
	if err != nil {
		return resourceRefreshResult{}, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return resourceRefreshResult{}, err
	}
	if task.current != command.ExpectedRevision {
		return resourceRefreshResult{}, &revisionConflict{CurrentRevision: task.current, UpdatedAt: task.updatedAt}
	}
	if task.version == command.LatestResourceVersion {
		return resourceRefreshResult{TaskID: task.id, Revision: task.current, PreviousResourceVersion: task.version, ResourceVersion: task.version, Changed: false}, nil
	}
	if len(task.revisions) >= maxRevisionsPerTask {
		return resourceRefreshResult{}, quotaError(quotaDimensionRevisions, maxRevisionsPerTask)
	}
	previousVersion := task.version
	now := m.now()
	parent := task.current
	newRevision := parent + 1
	previous := task.revisions[len(task.revisions)-1]
	next := previous
	next.Revision = newRevision
	next.ParentRevision = &parent
	next.Actor = ownerID
	next.Source = sourceResourceRefresh
	next.ChangeSummary = refreshSummary
	next.CreatedAt = now
	next.Content = cloneRaw(previous.Content)
	task.revisions = append(task.revisions, next)
	task.digests = append(task.digests, task.digests[len(task.digests)-1])
	task.current = newRevision
	task.version = command.LatestResourceVersion
	task.updatedAt = now
	m.requests[opKey(unitID, ownerID, command.OperationID)] = memoryRequest{action: actionSave, digest: command.RequestDigest, taskID: task.id, revision: newRevision, refreshPreviousVersion: previousVersion, refreshNewVersion: command.LatestResourceVersion, refreshChanged: true}
	return resourceRefreshResult{TaskID: task.id, Revision: newRevision, PreviousResourceVersion: previousVersion, ResourceVersion: command.LatestResourceVersion, Changed: true}, nil
}

func (m *memoryStore) checkHandoffQuota(_ context.Context, unitID, ownerID, taskID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.scopedLocked(unitID, ownerID, taskID); err != nil {
		return err
	}
	return m.checkHandoffQuotaLocked(unitID, ownerID, taskID)
}

func (m *memoryStore) checkHandoffQuotaLocked(unitID, ownerID, taskID string) error {
	count := 0
	for _, item := range m.handoffs {
		if item.unitID == unitID && item.ownerID == ownerID && item.record.TaskID == taskID {
			count++
		}
	}
	if count >= maxHandoffsPerTask {
		return quotaError(quotaDimensionHandoffs, maxHandoffsPerTask)
	}
	return nil
}

func (m *memoryStore) createHandoff(_ context.Context, unitID, ownerID string, command handoffCreateCommand) (storedHandoff, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, err := m.scopedLocked(unitID, ownerID, command.TaskID)
	if err != nil {
		return storedHandoff{}, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return storedHandoff{}, err
	}
	if task.current != command.Revision {
		return storedHandoff{}, &revisionConflict{CurrentRevision: task.current, UpdatedAt: task.updatedAt}
	}
	if task.version != command.ResourceVersion {
		return storedHandoff{}, errResourceVersionMismatch
	}
	if err := m.checkHandoffQuotaLocked(unitID, ownerID, command.TaskID); err != nil {
		return storedHandoff{}, err
	}
	var latest *storedCheck
	for _, item := range m.checks {
		check := item.check
		if item.unitID != unitID || item.ownerID != ownerID || check.TaskID != command.TaskID || check.Kind != checkKindExport || check.Revision != command.Revision || check.ObjectIndex != command.ObjectIndex || check.ResourceVersion != command.ResourceVersion {
			continue
		}
		if latest == nil || check.CreatedAt.After(latest.CreatedAt) || (check.CreatedAt.Equal(latest.CreatedAt) && check.ID > latest.ID) {
			copyCheck := check
			latest = &copyCheck
		}
	}
	if latest == nil {
		return storedHandoff{}, errExportRequired
	}
	handoff, err := buildHandoff(command, *latest)
	if err != nil {
		return storedHandoff{}, err
	}
	handoff.ID, handoff.CreatedAt = testUUID(), m.now()
	m.handoffs[handoff.ID] = memoryHandoff{unitID: unitID, ownerID: ownerID, record: handoff}
	return handoff, nil
}

func (m *memoryStore) getHandoff(_ context.Context, unitID, ownerID, taskID, handoffID string) (storedHandoff, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.scopedLocked(unitID, ownerID, taskID); err != nil {
		return storedHandoff{}, err
	}
	item, ok := m.handoffs[handoffID]
	if !ok || item.unitID != unitID || item.ownerID != ownerID || item.record.TaskID != taskID {
		return storedHandoff{}, errNotFound
	}
	return item.record, nil
}

func (m *memoryStore) checkDeepCheckQuota(_ context.Context, unitID, ownerID, taskID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.scopedLocked(unitID, ownerID, taskID); err != nil {
		return err
	}
	count := 0
	for _, item := range m.deepChecks {
		if item.unitID == unitID && item.ownerID == ownerID && item.record.TaskID == taskID {
			count++
		}
	}
	if count >= maxDeepChecksPerTask {
		return quotaError(quotaDimensionDeepChecks, maxDeepChecksPerTask)
	}
	return nil
}

func (m *memoryStore) createDeepCheck(_ context.Context, unitID, ownerID string, record storedDeepCheck) (storedDeepCheck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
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
	record.ID, record.CreatedAt = testUUID(), m.now()
	m.deepChecks[record.ID] = memoryDeepCheck{unitID: unitID, ownerID: ownerID, record: record}
	return record, nil
}

func (m *memoryStore) checkDeepCheckQuotaLocked(unitID, ownerID, taskID string) error {
	count := 0
	for _, item := range m.deepChecks {
		if item.unitID == unitID && item.ownerID == ownerID && item.record.TaskID == taskID {
			count++
		}
	}
	if count >= maxDeepChecksPerTask {
		return quotaError(quotaDimensionDeepChecks, maxDeepChecksPerTask)
	}
	return nil
}

func (m *memoryStore) listDeepChecks(_ context.Context, unitID, ownerID, taskID string, limit int, after *listPosition) ([]deepCheckSummary, *listPosition, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.scopedLocked(unitID, ownerID, taskID); err != nil {
		return nil, nil, err
	}
	items := make([]deepCheckSummary, 0)
	for _, item := range m.deepChecks {
		if item.unitID == unitID && item.ownerID == ownerID && item.record.TaskID == taskID {
			items = append(items, deepCheckSummaryFromStored(item.record))
		}
	}
	sort.Slice(items, func(left, right int) bool {
		if !items[left].CreatedAt.Equal(items[right].CreatedAt) {
			return items[left].CreatedAt.After(items[right].CreatedAt)
		}
		return items[left].CheckID > items[right].CheckID
	})
	filtered := make([]deepCheckSummary, 0, len(items))
	for _, item := range items {
		if after != nil && (item.CreatedAt.After(after.UpdatedAt) || (item.CreatedAt.Equal(after.UpdatedAt) && item.CheckID >= after.ID)) {
			continue
		}
		filtered = append(filtered, item)
	}
	if len(filtered) > limit {
		last := filtered[limit-1]
		return filtered[:limit], &listPosition{UpdatedAt: last.CreatedAt, ID: last.CheckID}, nil
	}
	return filtered, nil, nil
}

func (m *memoryStore) getDeepCheck(_ context.Context, unitID, ownerID, taskID, checkID string) (storedDeepCheck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.scopedLocked(unitID, ownerID, taskID); err != nil {
		return storedDeepCheck{}, err
	}
	item, ok := m.deepChecks[checkID]
	if !ok || item.unitID != unitID || item.ownerID != ownerID || item.record.TaskID != taskID {
		return storedDeepCheck{}, errNotFound
	}
	return item.record, nil
}

func (m *memoryStore) checkImportQuota(_ context.Context, unitID, ownerID, taskID string, incoming int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.scopedLocked(unitID, ownerID, taskID); err != nil {
		return err
	}
	count, bytes := int64(0), int64(0)
	for _, item := range m.imports {
		if item.unitID == unitID && item.ownerID == ownerID && item.record.TaskID == taskID {
			count++
			bytes += int64(len(item.original))
		}
	}
	for _, item := range m.importJobs {
		if item.unitID == unitID && item.ownerID == ownerID && item.job.TaskID == taskID && (item.job.Status == importJobQueued || item.job.Status == importJobRunning) {
			count++
			bytes += int64(len(item.job.Original))
		}
	}
	return importQuotaError(count, bytes, incoming)
}

func (m *memoryStore) applyImport(_ context.Context, unitID, ownerID string, cmd importApplyCommand) (Receipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if receipt, found, err := m.replayLocked(unitID, ownerID, cmd.OperationID, actionExtractionApply, cmd.RequestDigest); found {
		return receipt, err
	}
	task, err := m.scopedLocked(unitID, ownerID, cmd.TaskID)
	if err != nil {
		return Receipt{}, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return Receipt{}, err
	}
	if task.current != cmd.ExpectedRevision {
		return Receipt{}, &revisionConflict{CurrentRevision: task.current, UpdatedAt: task.updatedAt}
	}
	item, err := m.importLocked(unitID, ownerID, cmd.TaskID, cmd.ImportID)
	if err != nil {
		return Receipt{}, err
	}
	if item.record.Revision != task.current {
		return Receipt{}, errImportStale
	}
	proposal, err := parseProposalResponse(item.record.Proposal, item.record.ResourceVersion, item.record.ExtractionStatus)
	if err != nil {
		return Receipt{}, err
	}
	content, err := decodeStoredContent(task.revisions[len(task.revisions)-1].Content)
	if err != nil {
		return Receipt{}, errInvalidDraftContent
	}
	changes, proposalIDs, err := planImportApply(&content, item.record, proposal, cmd.Selections)
	if err != nil {
		return Receipt{}, err
	}
	updated, err := applyChangesToContent(content, changes, false)
	if err != nil {
		return Receipt{}, err
	}
	canonical, digest, err := normalizeUpdatedContent(updated)
	if err != nil {
		return Receipt{}, err
	}
	if len(task.revisions) >= maxRevisionsPerTask {
		return Receipt{}, quotaError(quotaDimensionRevisions, maxRevisionsPerTask)
	}
	now := m.now()
	parent := task.current
	newRevision := parent + 1
	task.revisions = append(task.revisions, RevisionDetail{Revision: newRevision, ParentRevision: &parent, Actor: ownerID, Source: actionExtractionApply, ChangeSummary: fmt.Sprintf("采纳提取候选（%d 项）", len(proposalIDs)), Content: cloneRaw(canonical), ContentDigest: digestHex(digest[:]), CreatedAt: now})
	task.digests = append(task.digests, digest)
	task.current = newRevision
	task.updatedAt = now
	application := importApplication{ID: testUUID(), ImportID: cmd.ImportID, ProposalIDs: append([]string(nil), proposalIDs...), Changes: append([]fieldChange(nil), changes...), BeforeRevision: parent, ResultRevision: newRevision}
	m.applications = append(m.applications, memoryApplication{unitID: unitID, ownerID: ownerID, taskID: cmd.TaskID, application: application, createdAt: now})
	m.requests[opKey(unitID, ownerID, cmd.OperationID)] = memoryRequest{action: actionExtractionApply, digest: cmd.RequestDigest, taskID: task.id, revision: newRevision}
	return Receipt{TaskID: task.id, Revision: newRevision}, nil
}

func (m *memoryStore) undoImport(_ context.Context, unitID, ownerID string, cmd importUndoCommand) (Receipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if receipt, found, err := m.replayLocked(unitID, ownerID, cmd.OperationID, actionExtractionUndo, cmd.RequestDigest); found {
		return receipt, err
	}
	task, err := m.scopedLocked(unitID, ownerID, cmd.TaskID)
	if err != nil {
		return Receipt{}, err
	}
	if err := requireTaskWritable(task.status); err != nil {
		return Receipt{}, err
	}
	if task.current != cmd.ExpectedRevision {
		return Receipt{}, &revisionConflict{CurrentRevision: task.current, UpdatedAt: task.updatedAt}
	}
	if _, err := m.importLocked(unitID, ownerID, cmd.TaskID, cmd.ImportID); err != nil {
		return Receipt{}, err
	}
	activeIndex := -1
	for index := len(m.applications) - 1; index >= 0; index-- {
		candidate := m.applications[index]
		if candidate.unitID == unitID && candidate.ownerID == ownerID && candidate.taskID == cmd.TaskID && candidate.application.ImportID == strings.ToLower(cmd.ImportID) && !candidate.undone {
			activeIndex = index
			break
		}
	}
	if activeIndex < 0 {
		return Receipt{}, errNothingToUndo
	}
	application := &m.applications[activeIndex]
	content, err := decodeStoredContent(task.revisions[len(task.revisions)-1].Content)
	if err != nil {
		return Receipt{}, errInvalidDraftContent
	}
	if conflicts := undoConflictLocators(content, application.application.Changes); len(conflicts) > 0 {
		return Receipt{}, &undoConflict{Fields: conflicts}
	}
	updated, err := applyChangesToContent(content, application.application.Changes, true)
	if err != nil {
		return Receipt{}, err
	}
	canonical, digest, err := normalizeUpdatedContent(updated)
	if err != nil {
		return Receipt{}, err
	}
	if len(task.revisions) >= maxRevisionsPerTask {
		return Receipt{}, quotaError(quotaDimensionRevisions, maxRevisionsPerTask)
	}
	now := m.now()
	parent := task.current
	newRevision := parent + 1
	task.revisions = append(task.revisions, RevisionDetail{Revision: newRevision, ParentRevision: &parent, Actor: ownerID, Source: actionExtractionUndo, ChangeSummary: fmt.Sprintf("撤销提取候选采纳（%d 项）", len(application.application.ProposalIDs)), Content: cloneRaw(canonical), ContentDigest: digestHex(digest[:]), CreatedAt: now})
	task.digests = append(task.digests, digest)
	task.current = newRevision
	task.updatedAt = now
	application.undone = true
	application.undoneAt = &now
	undoneRevision := newRevision
	application.undoneRevision = &undoneRevision
	m.requests[opKey(unitID, ownerID, cmd.OperationID)] = memoryRequest{action: actionExtractionUndo, digest: cmd.RequestDigest, taskID: task.id, revision: newRevision}
	return Receipt{TaskID: task.id, Revision: newRevision}, nil
}
