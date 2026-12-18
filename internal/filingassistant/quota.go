package filingassistant

const (
	quotaDimensionTasks                    = "tasks"
	quotaDimensionRevisions                = "revisions"
	quotaDimensionImports                  = "imports"
	quotaDimensionImportBytes              = "import_bytes"
	quotaDimensionDeepChecks               = "deep_checks"
	quotaDimensionHandoffs                 = "handoffs"
	quotaDimensionExportArchiveBytes       = "export_archive_bytes"
	maxTasksPerOwner                       = 100
	maxRevisionsPerTask                    = 300
	maxImportsPerTask                      = 30
	maxImportBytesPerTask                  = 200 << 20
	maxDeepChecksPerTask                   = 100
	maxHandoffsPerTask                     = 100
	maxExportArchiveBytesPerTask     int64 = 256 << 20
)

// quotaExceeded 只携带固定的维度名和上限，不携带当前用量、账号、单位、任务或任何正文。
type quotaExceeded struct {
	Dimension string
	Limit     int64
}

func (limit *quotaExceeded) Error() string { return "filing assistant storage quota exceeded" }

func quotaError(dimension string, limit int64) error {
	return &quotaExceeded{Dimension: dimension, Limit: limit}
}

type quotaExceededResponse struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Dimension string `json:"dimension"`
	Limit     int64  `json:"limit"`
}

func quotaMessage(dimension string) string {
	switch dimension {
	case quotaDimensionTasks:
		return "当前账号在本单位保存的填报任务数量已达上限。"
	case quotaDimensionRevisions:
		return "该任务保存的历史修订数量已达上限，不能继续产生新修订。"
	case quotaDimensionImports:
		return "该任务的导入记录数量已达上限。"
	case quotaDimensionImportBytes:
		return "该任务的导入原件累计容量已达上限。"
	case quotaDimensionDeepChecks:
		return "该任务的深度自查记录数量已达上限。"
	case quotaDimensionHandoffs:
		return "该任务的送审清单冻结记录数量已达上限。"
	case quotaDimensionExportArchiveBytes:
		return "该任务的导出归档容量已达上限。"
	default:
		return "填报任务存储用量已达上限。"
	}
}
