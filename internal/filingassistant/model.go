// Package filingassistant 提供平台侧填报任务的持久化、不可变修订和操作幂等。
// 它不调用模型、不代理外部助手，也不保存调用方提供的单位或所有者声明。
package filingassistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	actionCreate  = "create"
	actionSave    = "save"
	actionRestore = "restore"
	sourceCreate  = "create"
	sourceRestore = "restore"
)

var (
	errExportArchiveUnavailable = errors.New("filing export archive unavailable")
	errNotFound                 = errors.New("filing assistant record not found")
	errOperationConflict        = errors.New("filing assistant operation conflict")
	errRevisionNotFound         = errors.New("filing assistant revision not found")
)

// revisionConflict 仅携带客户端合并所需的最小公开状态。
type revisionConflict struct {
	CurrentRevision int64
	UpdatedAt       time.Time
}

func (e *revisionConflict) Error() string { return "filing assistant revision conflict" }

// Receipt 是成功写入及重放时返回的原回执。
type Receipt struct {
	TaskID   string `json:"taskId"`
	Revision int64  `json:"revision"`
}

// TaskSummary 是列表项，不包含草稿内容。
type TaskSummary struct {
	ID              string     `json:"id"`
	Title           string     `json:"title"`
	Status          string     `json:"status"`
	ArchivedAt      *time.Time `json:"archivedAt,omitempty"`
	ResourceVersion string     `json:"resourceVersion"`
	CurrentRevision int64      `json:"currentRevision"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

// TaskDetail 是任务元数据与当前修订的扁平视图。
type TaskDetail struct {
	ID                string          `json:"id"`
	Title             string          `json:"title"`
	Status            string          `json:"status"`
	ArchivedAt        *time.Time      `json:"archivedAt,omitempty"`
	ResourceVersion   string          `json:"resourceVersion"`
	CurrentRevision   int64           `json:"currentRevision"`
	CreatedAt         time.Time       `json:"createdAt"`
	UpdatedAt         time.Time       `json:"updatedAt"`
	Content           json.RawMessage `json:"content"`
	ContentDigest     string          `json:"contentDigest"`
	ParentRevision    *int64          `json:"parentRevision"`
	Actor             string          `json:"actor"`
	Source            string          `json:"source"`
	ChangeSummary     string          `json:"changeSummary"`
	RevisionCreatedAt time.Time       `json:"revisionCreatedAt"`
}

// RevisionSummary 是历史列表项，不批量返回大段内容。
type RevisionSummary struct {
	Revision       int64     `json:"revision"`
	ParentRevision *int64    `json:"parentRevision"`
	Actor          string    `json:"actor"`
	Source         string    `json:"source"`
	ChangeSummary  string    `json:"changeSummary"`
	ContentDigest  string    `json:"contentDigest"`
	CreatedAt      time.Time `json:"createdAt"`
}

// RevisionDetail 是单个不可变修订的完整视图。
type RevisionDetail struct {
	Revision       int64           `json:"revision"`
	ParentRevision *int64          `json:"parentRevision"`
	Actor          string          `json:"actor"`
	Source         string          `json:"source"`
	ChangeSummary  string          `json:"changeSummary"`
	Content        json.RawMessage `json:"content"`
	ContentDigest  string          `json:"contentDigest"`
	CreatedAt      time.Time       `json:"createdAt"`
}

// listPosition 是降序 (updated_at, id) 翻页位置，游标只对这些值编码。
type listPosition struct {
	UpdatedAt time.Time
	ID        string
}

type createCommand struct {
	OperationID     string
	Title           string
	Content         []byte
	ContentDigest   [32]byte
	ResourceVersion string
	RequestDigest   [32]byte
}

type saveCommand struct {
	TaskID           string
	ExpectedRevision int64
	OperationID      string
	Content          []byte
	ContentDigest    [32]byte
	Source           string
	ChangeSummary    string
	ResourceVersion  string
	RequestDigest    [32]byte
}

type restoreCommand struct {
	TaskID           string
	ExpectedRevision int64
	FromRevision     int64
	OperationID      string
	RequestDigest    [32]byte
}

type dataStore interface {
	create(ctx context.Context, unitID, ownerID string, cmd createCommand) (Receipt, error)
	list(ctx context.Context, unitID, ownerID string, limit int, after *listPosition) ([]TaskSummary, *listPosition, error)
	get(ctx context.Context, unitID, ownerID, taskID string) (TaskDetail, error)
	save(ctx context.Context, unitID, ownerID string, cmd saveCommand) (Receipt, error)
	listRevisions(ctx context.Context, unitID, ownerID, taskID string) ([]RevisionSummary, error)
	getRevision(ctx context.Context, unitID, ownerID, taskID string, revision int64) (RevisionDetail, error)
	restore(ctx context.Context, unitID, ownerID string, cmd restoreCommand) (Receipt, error)
	createCheck(ctx context.Context, unitID, ownerID string, record storedCheck) (storedCheck, error)
	createExportCheck(ctx context.Context, unitID, ownerID string, record storedCheck, archive io.Reader) (storedCheck, error)
	latestExport(ctx context.Context, unitID, ownerID string, cmd handoffCreateCommand) (storedCheck, error)
	submissionLink(ctx context.Context, unitID, ownerID, filingID string) (formalLink, error)
	getExportArchive(ctx context.Context, unitID, ownerID, taskID, checkID string) (storedExportArchive, error)
	getCheck(ctx context.Context, unitID, ownerID, taskID, checkID string) (storedCheck, error)
	latestPreflight(ctx context.Context, unitID, ownerID, taskID string, revision int64, objectIndex int, resourceVersion string) (storedCheck, bool, error)
	createImport(ctx context.Context, unitID, ownerID string, cmd createImportCommand) (importRecord, error)
	getImport(ctx context.Context, unitID, ownerID, taskID, importID string) (importRecord, error)
	listImports(ctx context.Context, unitID, ownerID, taskID string, limit int, after *listPosition, filter importListFilter) ([]importSummary, *listPosition, error)
	getImportOriginal(ctx context.Context, unitID, ownerID, taskID, importID string) (importOriginal, error)
	checkImportQuota(ctx context.Context, unitID, ownerID, taskID string, incoming int64) error
	checkDeepCheckQuota(ctx context.Context, unitID, ownerID, taskID string) error
	createDeepCheck(ctx context.Context, unitID, ownerID string, record storedDeepCheck) (storedDeepCheck, error)
	getDeepCheck(ctx context.Context, unitID, ownerID, taskID, checkID string) (storedDeepCheck, error)
	listDeepChecks(ctx context.Context, unitID, ownerID, taskID string, limit int, after *listPosition) ([]deepCheckSummary, *listPosition, error)
	createImportJob(ctx context.Context, unitID, ownerID string, cmd createImportJobCommand) (importJob, bool, error)
	getImportJob(ctx context.Context, unitID, ownerID, taskID, jobID string) (importJob, error)
	listImportJobs(ctx context.Context, unitID, ownerID, taskID string, limit int, after *listPosition) ([]importJob, *listPosition, error)
	cancelImportJob(ctx context.Context, unitID, ownerID, taskID, jobID string) (importJob, bool, error)
	claimImportJob(ctx context.Context, token string, lease time.Duration, now time.Time) (importJob, bool, error)
	materializeImportJob(ctx context.Context, unitID, ownerID, jobID string) (importJob, error)
	heartbeatImportJob(ctx context.Context, jobID, token string, lease time.Duration, now time.Time) (bool, bool, error)
	finishImportJob(ctx context.Context, unitID, ownerID, jobID, token, outcome, errorCode string) (importJob, error)
	completeImportJob(ctx context.Context, unitID, ownerID, jobID, token string, prepared createImportCommand) (importRecord, error)
	recoverExpiredImportJobs(ctx context.Context, now time.Time) (int64, error)
	bindFormalLink(ctx context.Context, unitID, ownerID, organizationSubject string, cmd formalLinkBindCommand) (formalLink, bool, error)
	listFormalLinks(ctx context.Context, unitID, ownerID, taskID string) ([]formalLink, error)
	createDeepCheckJob(ctx context.Context, unitID, ownerID string, cmd createDeepCheckJobCommand) (deepCheckJob, bool, error)
	getDeepCheckJob(ctx context.Context, unitID, ownerID, taskID, jobID string) (deepCheckJob, error)
	listDeepCheckJobs(ctx context.Context, unitID, ownerID, taskID string, limit int, after *listPosition) ([]deepCheckJob, *listPosition, error)
	cancelDeepCheckJob(ctx context.Context, unitID, ownerID, taskID, jobID string) (deepCheckJob, bool, error)
	claimDeepCheckJob(ctx context.Context, token string, lease time.Duration, now time.Time) (deepCheckJob, bool, error)
	heartbeatDeepCheckJob(ctx context.Context, jobID, token string, lease time.Duration, now time.Time) (owned bool, cancelRequested bool, err error)
	finishDeepCheckJob(ctx context.Context, unitID, ownerID, jobID, token, outcome, errorCode string) (deepCheckJob, error)
	completeDeepCheckJob(ctx context.Context, unitID, ownerID, jobID, token string, record storedDeepCheck) (storedDeepCheck, error)
	recoverExpiredDeepCheckJobs(ctx context.Context, now time.Time) (int64, error)
	checkHandoffQuota(ctx context.Context, unitID, ownerID, taskID string) error
	createHandoff(ctx context.Context, unitID, ownerID string, command handoffCreateCommand) (storedHandoff, error)
	getHandoff(ctx context.Context, unitID, ownerID, taskID, handoffID string) (storedHandoff, error)
	refreshResourceVersion(ctx context.Context, unitID, ownerID string, command resourceRefreshCommand) (resourceRefreshResult, error)
	applyImport(ctx context.Context, unitID, ownerID string, cmd importApplyCommand) (Receipt, error)
	undoImport(ctx context.Context, unitID, ownerID string, cmd importUndoCommand) (Receipt, error)
	unarchive(ctx context.Context, unitID, ownerID, taskID, actorID string, now time.Time) (taskUnarchiveResult, error)
}

func digestHex(digest []byte) string { return fmt.Sprintf("%x", digest) }
