package filingassistant

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"
)

// memoryStore 是仅用于无数据库 HTTP 测试的事务化替身；真实 SQL 语义由隔离 PostgreSQL 测试核对。
type memoryStore struct {
	mu       sync.Mutex
	tasks    map[string]*memoryTask
	requests map[string]memoryRequest
	checks   map[string]memoryCheck
}

type memoryCheck struct {
	unitID  string
	ownerID string
	check   storedCheck
}

type memoryTask struct {
	id        string
	unitID    string
	ownerID   string
	title     string
	status    string
	version   string
	current   int64
	createdAt time.Time
	updatedAt time.Time
	revisions []RevisionDetail
	digests   [][32]byte
}

type memoryRequest struct {
	action   string
	digest   [32]byte
	taskID   string
	revision int64
}

func newMemoryStore() *memoryStore {
	return &memoryStore{tasks: make(map[string]*memoryTask), requests: make(map[string]memoryRequest), checks: make(map[string]memoryCheck)}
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
			items = append(items, TaskSummary{ID: task.id, Title: task.title, Status: task.status, ResourceVersion: task.version, CurrentRevision: task.current, CreatedAt: task.createdAt, UpdatedAt: task.updatedAt})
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
	return TaskDetail{ID: task.id, Title: task.title, Status: task.status, ResourceVersion: task.version, CurrentRevision: task.current, CreatedAt: task.createdAt, UpdatedAt: task.updatedAt, Content: cloneRaw(revision.Content), ContentDigest: revision.ContentDigest, ParentRevision: cloneParent(revision.ParentRevision), Actor: revision.Actor, Source: revision.Source, ChangeSummary: revision.ChangeSummary, RevisionCreatedAt: revision.CreatedAt}, nil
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
	if task.current != cmd.ExpectedRevision {
		return Receipt{}, &revisionConflict{CurrentRevision: task.current, UpdatedAt: task.updatedAt}
	}
	if task.digests[len(task.digests)-1] == cmd.ContentDigest {
		m.requests[opKey(unitID, ownerID, cmd.OperationID)] = memoryRequest{action: actionSave, digest: cmd.RequestDigest, taskID: task.id, revision: task.current}
		return Receipt{TaskID: task.id, Revision: task.current}, nil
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
	if task.current != cmd.ExpectedRevision {
		return Receipt{}, &revisionConflict{CurrentRevision: task.current, UpdatedAt: task.updatedAt}
	}
	if cmd.FromRevision < 1 || cmd.FromRevision > int64(len(task.revisions)) {
		return Receipt{}, errRevisionNotFound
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
	if _, err := m.scopedLocked(unitID, ownerID, record.TaskID); err != nil {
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
