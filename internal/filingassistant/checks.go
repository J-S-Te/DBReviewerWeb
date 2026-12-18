package filingassistant

import (
	"errors"
	"time"
)

const (
	checkKindPreflight   = "preflight"
	checkKindExport      = "export"
	maxCheckReportIssues = 2000
)

var errSkipNotAllowed = errors.New("filing assistant skip not allowed")

// preflightIssue 与助手规则报告字段同形，不含任何用户原文或模型猜测。
type preflightIssue struct {
	SheetIndex      int      `json:"sheetIndex,omitempty"`
	FieldID         string   `json:"fieldId"`
	Code            string   `json:"code"`
	Message         string   `json:"message"`
	RelatedFieldIDs []string `json:"relatedFieldIds,omitempty"`
}

// preflightReport 原样保留助手的 checkedCount 与 issues 顺序，不加入客户端 pending/AI 问题。
type preflightReport struct {
	CheckedCount int              `json:"checkedCount"`
	Issues       []preflightIssue `json:"issues"`
}

// storedCheck 是归档表的服务层形状。Report 仅预检使用；SkipItems 仅导出使用。
type storedCheck struct {
	ID              string
	Kind            string
	TaskID          string
	Revision        int64
	ObjectIndex     int
	ResourceVersion string
	InputDigest     string
	ResultDigest    string
	Report          *preflightReport
	SkipItems       []skipItem
	CreatedAt       time.Time
}

// preflightCheckView 是预检成功或 GET 归档时返回的固定契约。
type preflightCheckView struct {
	CheckID         string          `json:"checkId"`
	Kind            string          `json:"kind"`
	TaskID          string          `json:"taskId"`
	Revision        int64           `json:"revision"`
	ObjectIndex     int             `json:"objectIndex"`
	ResourceVersion string          `json:"resourceVersion"`
	InputDigest     string          `json:"inputDigest"`
	ResultDigest    string          `json:"resultDigest"`
	CreatedAt       time.Time       `json:"createdAt"`
	Report          preflightReport `json:"report"`
}

// exportCheckView 只含导出归档元数据，不返回 ZIP、任务标题或正文。
type exportCheckView struct {
	CheckID         string     `json:"checkId"`
	Kind            string     `json:"kind"`
	TaskID          string     `json:"taskId"`
	Revision        int64      `json:"revision"`
	ObjectIndex     int        `json:"objectIndex"`
	ResourceVersion string     `json:"resourceVersion"`
	InputDigest     string     `json:"inputDigest"`
	ResultDigest    string     `json:"resultDigest"`
	CreatedAt       time.Time  `json:"createdAt"`
	SkipItems       []skipItem `json:"skipItems"`
}

func preflightView(check storedCheck) preflightCheckView {
	report := preflightReport{Issues: []preflightIssue{}}
	if check.Report != nil {
		report = *check.Report
		if report.Issues == nil {
			report.Issues = []preflightIssue{}
		}
	}
	return preflightCheckView{CheckID: check.ID, Kind: checkKindPreflight, TaskID: check.TaskID, Revision: check.Revision,
		ObjectIndex: check.ObjectIndex, ResourceVersion: check.ResourceVersion, InputDigest: check.InputDigest,
		ResultDigest: check.ResultDigest, CreatedAt: check.CreatedAt, Report: report}
}

func exportView(check storedCheck) exportCheckView {
	skipped := check.SkipItems
	if skipped == nil {
		skipped = []skipItem{}
	}
	return exportCheckView{CheckID: check.ID, Kind: checkKindExport, TaskID: check.TaskID, Revision: check.Revision,
		ObjectIndex: check.ObjectIndex, ResourceVersion: check.ResourceVersion, InputDigest: check.InputDigest,
		ResultDigest: check.ResultDigest, CreatedAt: check.CreatedAt, SkipItems: skipped}
}
