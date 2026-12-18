package filingassistant

import "crypto/sha256"

const (
	sourceResourceRefresh = "resource_refresh"
	actionResourceRefresh = "resource_refresh"
	refreshSummary        = "刷新助手资源版本"
	maxRefreshRaceRetries = 3
)

type resourceRefreshCommand struct {
	TaskID                string
	ExpectedRevision      int64
	OperationID           string
	LatestResourceVersion string
	RequestDigest         [32]byte
}

// resourceRefreshResult 是事务落盘/重放或无变化时的统一内部结果，响应不含任何正文。
type resourceRefreshResult struct {
	TaskID                  string `json:"taskId"`
	Revision                int64  `json:"revision"`
	PreviousResourceVersion string `json:"previousResourceVersion"`
	ResourceVersion         string `json:"resourceVersion"`
	Changed                 bool   `json:"changed"`
}

// resourceRefreshFingerprint 只含客户端请求语义与固定域，绝不依赖助手最新版本；同号同请求重放返回原结果，即使助手之后又更新。
func resourceRefreshFingerprint(taskID string, expectedRevision int64) ([sha256.Size]byte, error) {
	return requestDigest(requestFingerprint{Action: actionResourceRefresh, TaskID: taskID, ExpectedRevision: expectedRevision, Source: sourceResourceRefresh, ChangeSummary: refreshSummary})
}
