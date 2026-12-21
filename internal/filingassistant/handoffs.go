package filingassistant

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	handoffKind                 = "handoff_manifest"
	handoffContractVersion      = "handoff.v1"
	handoffPrimaryMaterialCount = 2
)

var errExportRequired = errors.New("filing assistant export archive required")

// handoffExportSnapshot 只冻结被引用导出的公开检查号、摘要和时间，不含 ZIP 或生成正文。
type handoffExportSnapshot struct {
	CheckID      string    `json:"checkId"`
	InputDigest  string    `json:"inputDigest"`
	ResultDigest string    `json:"resultDigest"`
	CreatedAt    time.Time `json:"createdAt"`
}

// handoffManifest 是送审清单的公开最小快照；没有提交、受理、签章、审核结论或定位字段。
type handoffManifest struct {
	ContractVersion string                `json:"contractVersion"`
	ObjectName      string                `json:"objectName"`
	ConfirmedLevel  string                `json:"confirmedLevel,omitempty"`
	MaterialCount   int                   `json:"materialCount"`
	SheetCount      int                   `json:"sheetCount"`
	Export          handoffExportSnapshot `json:"export"`
}

type handoffCreateCommand struct {
	TaskID          string
	Revision        int64
	ObjectIndex     int
	ResourceVersion string
	ObjectName      string
	ConfirmedLevel  string
	SheetCount      int
}

type storedHandoff struct {
	ID              string
	TaskID          string
	Revision        int64
	ObjectIndex     int
	ResourceVersion string
	ExportCheckID   string
	InputDigest     string
	ResultDigest    string
	Manifest        handoffManifest
	CreatedAt       time.Time
}

// handoffView 是只读冻结详情的固定响应；kind/handoff_manifest 与正式提交回执无关。
type handoffView struct {
	HandoffID       string          `json:"handoffId"`
	Kind            string          `json:"kind"`
	TaskID          string          `json:"taskId"`
	Revision        int64           `json:"revision"`
	ObjectIndex     int             `json:"objectIndex"`
	ResourceVersion string          `json:"resourceVersion"`
	ExportCheckID   string          `json:"exportCheckId"`
	InputDigest     string          `json:"inputDigest"`
	ResultDigest    string          `json:"resultDigest"`
	Manifest        handoffManifest `json:"manifest"`
	CreatedAt       time.Time       `json:"createdAt"`
}

func handoffViewFromStored(handoff storedHandoff) handoffView {
	return handoffView{HandoffID: handoff.ID, Kind: handoffKind, TaskID: handoff.TaskID, Revision: handoff.Revision,
		ObjectIndex: handoff.ObjectIndex, ResourceVersion: handoff.ResourceVersion, ExportCheckID: handoff.ExportCheckID,
		InputDigest: handoff.InputDigest, ResultDigest: handoff.ResultDigest, Manifest: handoff.Manifest, CreatedAt: handoff.CreatedAt}
}

// deriveHandoffLevel 只回显草稿中明确保存且属于五级封闭枚举的值；不猜测、不把其它文本带入清单。
func deriveHandoffLevel(values map[string]string) string {
	for _, field := range []string{"form_t3_03_level", "report_conclusion_level", "report_summary_level"} {
		value := strings.TrimSpace(values[field])
		if value == "" {
			continue
		}
		switch value {
		case "第一级", "第二级", "第三级", "第四级", "第五级":
			return value
		default:
			return ""
		}
	}
	return ""
}

// buildHandoff 从已保存修订的公开派生值和被选中的导出归档形成冻结清单；inputDigest取导出输入摘要，resultDigest取清单规范JSON摘要。
func buildHandoff(command handoffCreateCommand, exported storedCheck) (storedHandoff, error) {
	if command.Revision <= 0 || command.ObjectIndex < 0 || command.ResourceVersion == "" || command.SheetCount < 0 || command.SheetCount > maxSheets || exported.ID == "" || exported.Kind != checkKindExport {
		return storedHandoff{}, errInvalidInput
	}
	manifest := handoffManifest{ContractVersion: handoffContractVersion, ObjectName: command.ObjectName, ConfirmedLevel: command.ConfirmedLevel,
		MaterialCount: handoffPrimaryMaterialCount, SheetCount: command.SheetCount,
		Export: handoffExportSnapshot{CheckID: exported.ID, InputDigest: exported.InputDigest, ResultDigest: exported.ResultDigest, CreatedAt: exported.CreatedAt}}
	canonical, err := json.Marshal(manifest)
	if err != nil {
		return storedHandoff{}, errInvalidInput
	}
	return storedHandoff{TaskID: command.TaskID, Revision: command.Revision, ObjectIndex: command.ObjectIndex,
		ResourceVersion: command.ResourceVersion, ExportCheckID: exported.ID, InputDigest: exported.InputDigest,
		ResultDigest: digestBytes(canonical), Manifest: manifest}, nil
}
