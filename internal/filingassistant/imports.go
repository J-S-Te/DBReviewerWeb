package filingassistant

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	actionExtractionApply     = "extraction_apply"
	actionExtractionUndo      = "extraction_undo"
	maxOriginalDocumentBytes  = 20 << 20
	maxImportRequestPartBytes = 16 << 10
	maxImportMultipartBytes   = maxOriginalDocumentBytes + (1 << 20)
	importExtractionContract  = "extraction.v1"
	importExtractionFormat    = "docx_2025"
	importProposalContract    = "extraction-proposals.v1"
)

var (
	errImportStale       = errors.New("filing assistant import is stale")
	errSelectionNotReady = errors.New("filing assistant selection is not ready")
	errSelectionConflict = errors.New("filing assistant selection conflict")
	errSheetRequired     = errors.New("filing assistant target sheet required")
	errNothingToUndo     = errors.New("filing assistant has nothing to undo")
	importMaterialKinds  = map[string]bool{"filing_form": true, "classification_report": true}
)

// fieldLocator 是对客户端安全的目标定位，不含正文或候选原值。
type fieldLocator struct {
	Scope       string `json:"scope"`
	ObjectIndex *int   `json:"objectIndex,omitempty"`
	SheetIndex  *int   `json:"sheetIndex,omitempty"`
	FieldID     string `json:"fieldId"`
}

// fieldChange 记录采纳前后的精确值；Before 为 nil 表示该键原先不存在，撤销时删除而不是写入空串。
type fieldChange struct {
	Scope       string  `json:"scope"`
	ObjectIndex *int    `json:"objectIndex,omitempty"`
	SheetIndex  *int    `json:"sheetIndex,omitempty"`
	FieldID     string  `json:"fieldId"`
	Before      *string `json:"before"`
	After       string  `json:"after"`
}

func (change fieldChange) locator() fieldLocator {
	return fieldLocator{Scope: change.Scope, ObjectIndex: change.ObjectIndex, SheetIndex: change.SheetIndex, FieldID: change.FieldID}
}

func (change fieldChange) key() string {
	key := change.Scope + "|" + change.FieldID
	if change.ObjectIndex != nil {
		key += "|object=" + fmt.Sprint(*change.ObjectIndex)
	}
	if change.SheetIndex != nil {
		key += "|sheet=" + fmt.Sprint(*change.SheetIndex)
	}
	return key
}

// undoConflict 只列出已被后续修改的目标，不把候选值或当前正文塞进错误响应。
type undoConflict struct{ Fields []fieldLocator }

func (conflict *undoConflict) Error() string { return "filing assistant undo conflict" }

// importRecord 是正常查询和采纳时使用的归档视图，不包含原件字节。
type importRecord struct {
	HistorySource    *historySource
	ID               string
	TaskID           string
	Revision         int64
	ObjectIndex      int
	MaterialKind     string
	FileName         string
	FileDigest       string
	ExtractionStatus string
	ReviewerRevision string
	ResourceVersion  string
	GuideVersion     string
	MappingVersion   string
	Extraction       json.RawMessage
	Proposal         json.RawMessage
	Counts           json.RawMessage
	CreatedAt        time.Time
	AdoptionStatus   string
	AppliedRevision  *int64
	AppliedAt        *time.Time
	UndoneRevision   *int64
	UndoneAt         *time.Time
}

const (
	adoptionNeverApplied = "never_applied"
	adoptionApplied      = "applied"
	adoptionUndone       = "undone"
)

// createImportCommand 包含上传原件；它只进入数据库受保护列，不进入普通导入响应或日志。
type createImportCommand struct {
	HistorySource    *historySource
	TaskID           string
	Revision         int64
	ObjectIndex      int
	MaterialKind     string
	FileName         string
	FileDigest       [32]byte
	OriginalBytes    []byte
	ExtractionStatus string
	ReviewerRevision string
	ResourceVersion  string
	GuideVersion     string
	MappingVersion   string
	Extraction       []byte
	Proposal         []byte
	Counts           []byte
}

// importOriginal 仅由受保护原件下载读取；摘要和文件名与上传记录一致。
type importOriginal struct {
	FileName   string
	FileDigest string
	Data       []byte
}

// importView 是对外固定视图；Proposal 为助手完整原始响应对象，包含 proposals 与 counts。
type importView struct {
	HistorySource    *historySource  `json:"historySource,omitempty"`
	ImportID         string          `json:"importId"`
	TaskID           string          `json:"taskId"`
	Revision         int64           `json:"revision"`
	ObjectIndex      int             `json:"objectIndex"`
	MaterialKind     string          `json:"materialKind"`
	FileName         string          `json:"fileName"`
	FileDigest       string          `json:"fileDigest"`
	ExtractionStatus string          `json:"extractionStatus"`
	ReviewerRevision string          `json:"reviewerRevision"`
	ResourceVersion  string          `json:"resourceVersion"`
	GuideVersion     string          `json:"guideVersion"`
	MappingVersion   string          `json:"mappingVersion"`
	Proposal         json.RawMessage `json:"proposal"`
	CreatedAt        time.Time       `json:"createdAt"`
	AdoptionStatus   string          `json:"adoptionStatus,omitempty"`
	AppliedRevision  *int64          `json:"appliedRevision,omitempty"`
	AppliedAt        *time.Time      `json:"appliedAt,omitempty"`
	UndoneRevision   *int64          `json:"undoneRevision,omitempty"`
	UndoneAt         *time.Time      `json:"undoneAt,omitempty"`
}

// importResponse 用途 组装候选详情及有来源的导入快照。
// 参数 record 为已校验的导入档案。
// 返回值 不含取证原文和原件的导入视图。
func importResponse(record importRecord) importView {
	view := importView{HistorySource: record.HistorySource, ImportID: record.ID, TaskID: record.TaskID, Revision: record.Revision, ObjectIndex: record.ObjectIndex,
		MaterialKind: record.MaterialKind, FileName: record.FileName, FileDigest: record.FileDigest,
		ExtractionStatus: record.ExtractionStatus, ReviewerRevision: record.ReviewerRevision,
		ResourceVersion: record.ResourceVersion, GuideVersion: record.GuideVersion, MappingVersion: record.MappingVersion,
		Proposal: record.Proposal, CreatedAt: record.CreatedAt}
	if record.AdoptionStatus != "" {
		view.AdoptionStatus = record.AdoptionStatus
		view.AppliedRevision = record.AppliedRevision
		view.AppliedAt = record.AppliedAt
		view.UndoneRevision = record.UndoneRevision
		view.UndoneAt = record.UndoneAt
	}
	return view
}

// importSummary 是跨设备历史发现的安全摘要：不含 proposal、extraction、证据原文或原件字节。
type importSummary struct {
	HistorySource    *historySource  `json:"historySource,omitempty"`
	ImportID         string          `json:"importId"`
	TaskID           string          `json:"taskId"`
	Revision         int64           `json:"revision"`
	ObjectIndex      int             `json:"objectIndex"`
	MaterialKind     string          `json:"materialKind"`
	FileName         string          `json:"fileName"`
	FileDigest       string          `json:"fileDigest"`
	ExtractionStatus string          `json:"extractionStatus"`
	ReviewerRevision string          `json:"reviewerRevision"`
	ResourceVersion  string          `json:"resourceVersion"`
	GuideVersion     string          `json:"guideVersion"`
	MappingVersion   string          `json:"mappingVersion"`
	Counts           json.RawMessage `json:"counts"`
	CreatedAt        time.Time       `json:"createdAt"`
	AdoptionStatus   string          `json:"adoptionStatus"`
	AppliedRevision  *int64          `json:"appliedRevision,omitempty"`
	AppliedAt        *time.Time      `json:"appliedAt,omitempty"`
	UndoneRevision   *int64          `json:"undoneRevision,omitempty"`
	UndoneAt         *time.Time      `json:"undoneAt,omitempty"`
}

// importSummaryFromRecord 用途 组装可分页展示的导入摘要。
// 参数 record 为带有采纳状态及可选来源的导入档案。
// 返回值 仅含元数据和计数的摘要。
func importSummaryFromRecord(record importRecord) importSummary {
	status := record.AdoptionStatus
	if status == "" {
		status = adoptionNeverApplied
	}
	return importSummary{HistorySource: record.HistorySource, ImportID: record.ID, TaskID: record.TaskID, Revision: record.Revision, ObjectIndex: record.ObjectIndex,
		MaterialKind: record.MaterialKind, FileName: record.FileName, FileDigest: record.FileDigest,
		ExtractionStatus: record.ExtractionStatus, ReviewerRevision: record.ReviewerRevision,
		ResourceVersion: record.ResourceVersion, GuideVersion: record.GuideVersion, MappingVersion: record.MappingVersion,
		Counts: append(json.RawMessage(nil), record.Counts...), CreatedAt: record.CreatedAt, AdoptionStatus: status,
		AppliedRevision: record.AppliedRevision, AppliedAt: record.AppliedAt, UndoneRevision: record.UndoneRevision, UndoneAt: record.UndoneAt}
}

type importSelection struct {
	ProposalID string `json:"proposalId"`
	SheetIndex *int   `json:"sheetIndex,omitempty"`
}

type importApplyCommand struct {
	TaskID           string
	ImportID         string
	ExpectedRevision int64
	OperationID      string
	RequestDigest    [32]byte
	Selections       []importSelection
}

type importUndoCommand struct {
	TaskID           string
	ImportID         string
	ExpectedRevision int64
	OperationID      string
	RequestDigest    [32]byte
}

type importApplication struct {
	ID             string
	ImportID       string
	ProposalIDs    []string
	Changes        []fieldChange
	BeforeRevision int64
	ResultRevision int64
}

// extractionProposalCounts 是助手给出的分类计数，不用问题数量推导任何通过率。
type extractionProposalCounts struct {
	Total       int `json:"total"`
	Ready       int `json:"ready"`
	NeedsReview int `json:"needsReview"`
	Unsupported int `json:"unsupported"`
}

type extractionProposalField struct {
	FieldID  string `json:"fieldId"`
	DocType  string `json:"docType"`
	Section  string `json:"section"`
	FactKey  string `json:"factKey,omitempty"`
	Relation string `json:"relation"`
	Value    string `json:"value"`
}

type extractionProposalItem struct {
	ItemID              string                     `json:"itemId"`
	Source              map[string]json.RawMessage `json:"source"`
	SourceStatus        string                     `json:"sourceStatus"`
	RawValue            string                     `json:"rawValue"`
	NormalizedCandidate string                     `json:"normalizedCandidate"`
	CandidateValue      string                     `json:"candidateValue,omitempty"`
	Status              string                     `json:"status"`
	TargetScope         string                     `json:"targetScope"`
	TargetRef           string                     `json:"targetRef,omitempty"`
	FieldID             string                     `json:"fieldId,omitempty"`
	FactKey             string                     `json:"factKey,omitempty"`
	MappedFields        []extractionProposalField  `json:"mappedFields"`
	AffectedFieldIDs    []string                   `json:"affectedFieldIds"`
	Evidence            []json.RawMessage          `json:"evidence"`
	Ownership           struct {
		Scope         string `json:"scope"`
		ObjectHintRef string `json:"objectHintRef,omitempty"`
	} `json:"ownership"`
	SourceReasons []string          `json:"sourceReasons,omitempty"`
	Reasons       []json.RawMessage `json:"reasons"`
}

type extractionProposalResponse struct {
	ContractVersion              string                   `json:"contractVersion"`
	ExtractionContractVersion    string                   `json:"extractionContractVersion"`
	GuideVersion                 string                   `json:"guideVersion"`
	MappingVersion               string                   `json:"mappingVersion"`
	ResourceVersion              string                   `json:"resourceVersion"`
	ExtractionStatus             string                   `json:"extractionStatus,omitempty"`
	ExtractionUnsupportedReasons []string                 `json:"extractionUnsupportedReasons,omitempty"`
	Counts                       extractionProposalCounts `json:"counts"`
	Proposals                    []extractionProposalItem `json:"proposals"`
}

type reviewerExtractionEnvelope struct {
	ContractVersion    string            `json:"contractVersion"`
	MaterialKind       string            `json:"materialKind"`
	FormatScope        string            `json:"formatScope"`
	Status             string            `json:"status"`
	Items              []json.RawMessage `json:"items"`
	UnsupportedReasons []string          `json:"unsupportedReasons,omitempty"`
}

func validExtractionStatus(status string) bool {
	switch status {
	case "extracted", "partial", "ambiguous", "unsupported", "failed":
		return true
	}
	return false
}

// validateReviewerExtraction 只核对只读取证协议外壳和归属线索，不推断或制造任何提取事实。
func validateReviewerExtraction(raw []byte, expectedMaterialKind, expectedObjectHint string) (reviewerExtractionEnvelope, error) {
	var extraction reviewerExtractionEnvelope
	if err := json.Unmarshal(raw, &extraction); err != nil {
		return extraction, errAssistantProtocol
	}
	if extraction.ContractVersion != importExtractionContract || extraction.FormatScope != importExtractionFormat ||
		extraction.MaterialKind != expectedMaterialKind || !validExtractionStatus(extraction.Status) || extraction.Items == nil || len(extraction.Items) > 1024 {
		return extraction, errAssistantProtocol
	}
	for _, item := range extraction.Items {
		var rawItem struct {
			Ownership struct {
				ObjectHintRef string `json:"objectHintRef,omitempty"`
			} `json:"ownership"`
		}
		if err := json.Unmarshal(item, &rawItem); err != nil {
			return extraction, errAssistantProtocol
		}
		if rawItem.Ownership.ObjectHintRef != "" && rawItem.Ownership.ObjectHintRef != expectedObjectHint {
			return extraction, errAssistantProtocol
		}
	}
	return extraction, nil
}

// parseProposalResponse 校验助手完整映射协议、版本和计数。失败不产生候选或修订。
func parseProposalResponse(raw []byte, expectedResourceVersion, extractionStatus string) (extractionProposalResponse, error) {
	var proposal extractionProposalResponse
	if err := json.Unmarshal(raw, &proposal); err != nil {
		return proposal, errAssistantProtocol
	}
	if proposal.ContractVersion != importProposalContract || proposal.ExtractionContractVersion != importExtractionContract ||
		strings.TrimSpace(proposal.GuideVersion) == "" || strings.TrimSpace(proposal.MappingVersion) == "" ||
		proposal.Proposals == nil || len(proposal.Proposals) > 1024 ||
		(proposal.ExtractionStatus != "" && proposal.ExtractionStatus != extractionStatus) {
		return proposal, errAssistantProtocol
	}
	if proposal.ResourceVersion != expectedResourceVersion {
		return proposal, errResourceVersionMismatch
	}
	seen := make(map[string]bool, len(proposal.Proposals))
	ready, review, unsupported := 0, 0, 0
	for _, item := range proposal.Proposals {
		if !proposalSelectorRE.MatchString(item.ItemID) || seen[item.ItemID] || item.MappedFields == nil {
			return proposal, errAssistantProtocol
		}
		seen[item.ItemID] = true
		switch item.TargetScope {
		case "unit", "object", "data_item":
		default:
			return proposal, errAssistantProtocol
		}
		switch item.Status {
		case "ready":
			ready++
		case "needs_review":
			review++
		case "unsupported":
			unsupported++
		default:
			return proposal, errAssistantProtocol
		}
	}
	counts := proposal.Counts
	if counts.Total != len(proposal.Proposals) || counts.Ready != ready || counts.NeedsReview != review || counts.Unsupported != unsupported {
		return proposal, errAssistantProtocol
	}
	return proposal, nil
}

// currentField 读取指定定位的当前键值及是否存在，供采纳记录 before 和撤销安全校验。
func currentField(content Content, scope string, objectIndex, sheetIndex *int, fieldID string) (string, bool) {
	switch scope {
	case "shared":
		value, exists := content.Shared[fieldID]
		return value, exists
	case "object":
		if objectIndex == nil || *objectIndex < 0 || *objectIndex >= len(content.Objects) {
			return "", false
		}
		value, exists := content.Objects[*objectIndex].Values[fieldID]
		return value, exists
	case "sheet":
		if objectIndex == nil || sheetIndex == nil || *objectIndex < 0 || *objectIndex >= len(content.Objects) {
			return "", false
		}
		object := content.Objects[*objectIndex]
		if *sheetIndex < 0 || *sheetIndex >= len(object.Sheets) {
			return "", false
		}
		value, exists := object.Sheets[*sheetIndex][fieldID]
		return value, exists
	}
	return "", false
}

func setField(content *Content, change fieldChange, undo bool) error {
	value := change.After
	if undo {
		if change.Before == nil {
			switch change.Scope {
			case "shared":
				delete(content.Shared, change.FieldID)
			case "object":
				delete(content.Objects[*change.ObjectIndex].Values, change.FieldID)
			case "sheet":
				delete(content.Objects[*change.ObjectIndex].Sheets[*change.SheetIndex], change.FieldID)
			}
			return nil
		}
		value = *change.Before
	}
	switch change.Scope {
	case "shared":
		content.Shared[change.FieldID] = value
	case "object":
		if change.ObjectIndex == nil || *change.ObjectIndex < 0 || *change.ObjectIndex >= len(content.Objects) {
			return errSelectionConflict
		}
		content.Objects[*change.ObjectIndex].Values[change.FieldID] = value
	case "sheet":
		if change.ObjectIndex == nil || change.SheetIndex == nil || *change.ObjectIndex < 0 || *change.ObjectIndex >= len(content.Objects) {
			return errSelectionConflict
		}
		object := content.Objects[*change.ObjectIndex]
		if *change.SheetIndex < 0 || *change.SheetIndex >= len(object.Sheets) {
			return errSelectionConflict
		}
		object.Sheets[*change.SheetIndex][change.FieldID] = value
	default:
		return errSelectionConflict
	}
	return nil
}

func intPointer(value int) *int { return &value }

// planImportApply 只使用服务端已保存提案和值，校验作用域、对象线索、表六并由平台计算全部写入及 before。
func planImportApply(content *Content, imported importRecord, proposal extractionProposalResponse, selections []importSelection) ([]fieldChange, []string, error) {
	if len(selections) == 0 || len(selections) > 1024 {
		return nil, nil, errInvalidInput
	}
	byID := make(map[string]extractionProposalItem, len(proposal.Proposals))
	for _, item := range proposal.Proposals {
		byID[item.ItemID] = item
	}
	if imported.ObjectIndex < 0 || imported.ObjectIndex >= len(content.Objects) {
		return nil, nil, errImportStale
	}
	expectedHint := "object:" + fmt.Sprint(imported.ObjectIndex)
	seenSelections := make(map[string]bool, len(selections))
	locations := make(map[string]bool)
	changes := make([]fieldChange, 0)
	proposalIDs := make([]string, 0, len(selections))
	for _, selection := range selections {
		if selection.ProposalID == "" || seenSelections[selection.ProposalID] {
			return nil, nil, errInvalidInput
		}
		seenSelections[selection.ProposalID] = true
		item, exists := byID[selection.ProposalID]
		if !exists {
			return nil, nil, errSelectionConflict
		}
		if item.Status != "ready" || len(item.MappedFields) == 0 {
			return nil, nil, errSelectionNotReady
		}
		if item.TargetScope != "data_item" && selection.SheetIndex != nil {
			return nil, nil, errInvalidInput
		}
		switch item.TargetScope {
		case "unit":
			if item.Ownership.ObjectHintRef != "" || item.TargetRef != "" {
				return nil, nil, errSelectionConflict
			}
		case "object":
			if item.Ownership.ObjectHintRef != expectedHint || item.TargetRef != expectedHint {
				return nil, nil, errSelectionConflict
			}
		case "data_item":
			if item.Ownership.ObjectHintRef != expectedHint || !strings.HasPrefix(item.TargetRef, expectedHint+"/table/") {
				return nil, nil, errSelectionConflict
			}
			if selection.SheetIndex == nil {
				return nil, nil, errSheetRequired
			}
			if *selection.SheetIndex < 0 || *selection.SheetIndex >= len(content.Objects[imported.ObjectIndex].Sheets) {
				return nil, nil, errSheetRequired
			}
		default:
			return nil, nil, errSelectionConflict
		}
		proposalIDs = append(proposalIDs, selection.ProposalID)
		for _, mapped := range item.MappedFields {
			if !guideIDRE.MatchString(mapped.FieldID) || mapped.Value == "" {
				return nil, nil, errSelectionNotReady
			}
			appendChange := func(scope string, objectIndex, sheetIndex *int) error {
				change := fieldChange{Scope: scope, ObjectIndex: objectIndex, SheetIndex: sheetIndex, FieldID: mapped.FieldID, After: mapped.Value}
				if locations[change.key()] {
					return errSelectionConflict
				}
				locations[change.key()] = true
				if before, exists := currentField(*content, scope, objectIndex, sheetIndex, mapped.FieldID); exists {
					value := before
					change.Before = &value
				}
				changes = append(changes, change)
				return nil
			}
			switch item.TargetScope {
			case "unit":
				if dataFieldRE.MatchString(mapped.FieldID) {
					return nil, nil, errSelectionConflict
				}
				if sharedFieldRE.MatchString(mapped.FieldID) {
					if err := appendChange("shared", nil, nil); err != nil {
						return nil, nil, err
					}
					continue
				}
				if mapped.Relation != "same_fact" || mapped.FactKey != "unit" {
					return nil, nil, errSelectionConflict
				}
				// unit 严格同事实的落款等对象级字段同步到批次所有对象，封面与表一仍只写共享区。
				for objectIndex := range content.Objects {
					if err := appendChange("object", intPointer(objectIndex), nil); err != nil {
						return nil, nil, err
					}
				}
			case "object":
				if sharedFieldRE.MatchString(mapped.FieldID) || dataFieldRE.MatchString(mapped.FieldID) {
					return nil, nil, errSelectionConflict
				}
				if err := appendChange("object", intPointer(imported.ObjectIndex), nil); err != nil {
					return nil, nil, err
				}
			case "data_item":
				if !dataFieldRE.MatchString(mapped.FieldID) {
					return nil, nil, errSelectionConflict
				}
				if err := appendChange("sheet", intPointer(imported.ObjectIndex), intPointer(*selection.SheetIndex)); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	if len(changes) == 0 {
		return nil, nil, errSelectionNotReady
	}
	return changes, proposalIDs, nil
}

// undoConflictLocators 核对该批每个 after 是否仍等于当前值；任一后续编辑均拒绝整批撤销。
func undoConflictLocators(content Content, changes []fieldChange) []fieldLocator {
	conflicts := make([]fieldLocator, 0)
	for _, change := range changes {
		value, exists := currentField(content, change.Scope, change.ObjectIndex, change.SheetIndex, change.FieldID)
		if !exists || value != change.After {
			conflicts = append(conflicts, change.locator())
		}
	}
	return conflicts
}

// applyChangesToContent 返回独立副本并应用正向或撤销变更，便于先规范化验证后原子落库。
func applyChangesToContent(content Content, changes []fieldChange, undo bool) (Content, error) {
	cloned := Content{SchemaVersion: content.SchemaVersion, Shared: cloneStringMap(content.Shared), Objects: make([]ContentObject, 0, len(content.Objects)), Selected: content.Selected}
	for _, object := range content.Objects {
		next := ContentObject{Values: cloneStringMap(object.Values), Sheets: make([]map[string]string, 0, len(object.Sheets))}
		for _, sheet := range object.Sheets {
			next.Sheets = append(next.Sheets, cloneStringMap(sheet))
		}
		cloned.Objects = append(cloned.Objects, next)
	}
	for _, change := range changes {
		if err := setField(&cloned, change, undo); err != nil {
			return Content{}, err
		}
	}
	return cloned, nil
}

func importRequestDigest(action, taskID, importID string, expectedRevision int64, selections []importSelection) ([32]byte, error) {
	normalized := append([]importSelection(nil), selections...)
	if len(normalized) > 1 {
		for left := 0; left < len(normalized); left++ {
			for right := left + 1; right < len(normalized); right++ {
				leftKey := normalized[left].ProposalID
				rightKey := normalized[right].ProposalID
				if leftKey > rightKey {
					normalized[left], normalized[right] = normalized[right], normalized[left]
				}
			}
		}
	}
	fingerprint := struct {
		Action           string            `json:"action"`
		TaskID           string            `json:"taskId"`
		ImportID         string            `json:"importId"`
		ExpectedRevision int64             `json:"expectedRevision"`
		Selections       []importSelection `json:"selections"`
	}{action, taskID, importID, expectedRevision, normalized}
	data, err := json.Marshal(fingerprint)
	if err != nil {
		return [32]byte{}, errInvalidInput
	}
	return sha256Bytes(data), nil
}

func sha256Bytes(data []byte) [32]byte { return sha256.Sum256(data) }
