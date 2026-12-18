package filingassistant

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

const (
	deepCheckKind             = "deep_check"
	deepCheckComplete         = "complete"
	deepCheckPartial          = "partial"
	deepReviewProfile         = "comprehensive"
	deepMaxConclusions        = 500
	deepMaxIssues             = 2000
	deepMaxGaps               = 500
	deepMaxStoredResultBytes  = 8 << 20
	deepMaxStreamBytes        = 64 << 20
	deepCheckOperationTimeout = 100 * time.Second
)

var (
	errDeepReviewerUnavailable = errors.New("deep check reviewer unavailable")
	errDeepReviewerTimeout     = errors.New("deep check reviewer timeout")
	errDeepReviewerFailed      = errors.New("deep check reviewer failed")
	errDeepAuditProtocol       = errors.New("invalid deep check reviewer response")
)

// deepCheckGap 仅投影运营者可读的未完成核验范围与公开原因，不保存审核内部检查点。
type deepCheckGap struct {
	Kind         string `json:"kind,omitempty"`
	Reason       string `json:"reason"`
	AttachmentID string `json:"attachmentId,omitempty"`
	FileName     string `json:"fileName,omitempty"`
	ScopeID      string `json:"scopeId,omitempty"`
	Location     string `json:"location,omitempty"`
}

type deepCheckWordAnchor struct {
	Paragraph  int `json:"paragraph,omitempty"`
	Table      int `json:"table,omitempty"`
	Row        int `json:"row,omitempty"`
	Column     int `json:"column,omitempty"`
	TableIndex int `json:"tableIndex,omitempty"`
	RawRow     int `json:"rawRow,omitempty"`
	RawCol     int `json:"rawCol,omitempty"`
}

// deepCheckEvidence 只保留可回到本次导出 DOCX 核对的白名单字段，不含 PDF 原始锚点或审核内部校验状态。
type deepCheckEvidence struct {
	AttachmentID     string               `json:"attachmentId,omitempty"`
	FileName         string               `json:"fileName,omitempty"`
	ScopeID          string               `json:"scopeId,omitempty"`
	Location         string               `json:"location,omitempty"`
	Quote            string               `json:"quote,omitempty"`
	Kind             string               `json:"kind,omitempty"`
	HighlightSnippet string               `json:"highlightSnippet,omitempty"`
	AnchorRole       string               `json:"anchorRole,omitempty"`
	VisualRegionID   string               `json:"visualRegionId,omitempty"`
	WordAnchor       *deepCheckWordAnchor `json:"wordAnchor,omitempty"`
}

// deepCheckConclusion 只投影最终已发布结论的公开字段；未发布 comprehensive.items 不进入此结构。
type deepCheckConclusion struct {
	ID          string              `json:"id"`
	Domain      string              `json:"domain,omitempty"`
	DomainLabel string              `json:"domainLabel,omitempty"`
	Title       string              `json:"title"`
	Conclusion  string              `json:"conclusion"`
	Reason      string              `json:"reason,omitempty"`
	Change      string              `json:"change,omitempty"`
	RuleIDs     []string            `json:"ruleIds,omitempty"`
	Sources     []string            `json:"sources,omitempty"`
	Evidence    []deepCheckEvidence `json:"evidence"`
}

// deepCheckIssue 只投影最终公开问题及定位证据，不包含内部发布键、合规终端标记或模型调用内容。
type deepCheckIssue struct {
	IssueID  string              `json:"issueId"`
	RuleID   string              `json:"ruleId,omitempty"`
	Code     string              `json:"code,omitempty"`
	Field    string              `json:"field,omitempty"`
	Subject  string              `json:"subject,omitempty"`
	Place    string              `json:"place,omitempty"`
	Kind     string              `json:"kind"`
	Status   string              `json:"status"`
	Message  string              `json:"message"`
	Source   string              `json:"source"`
	Expected string              `json:"expected,omitempty"`
	Actual   string              `json:"actual,omitempty"`
	Wrong    string              `json:"wrong,omitempty"`
	Correct  string              `json:"correct,omitempty"`
	Evidence []deepCheckEvidence `json:"evidence"`
}

// deepCheckCoverage 区分已查与未查：reviewed 是综合核验明细数，unresolved 为其中尚未解决的数量，gaps 与 limitations 是未完成范围。
type deepCheckCoverage struct {
	Status         string         `json:"status"`
	Gaps           []deepCheckGap `json:"gaps"`
	Limitations    []string       `json:"limitations"`
	Reviewed       int            `json:"reviewed"`
	Unresolved     int            `json:"unresolved"`
	MaterialNotice string         `json:"materialNotice,omitempty"`
}

// deepCheckResult 是唯一允许持久化和返回的结果投影。status 仅表示执行覆盖完整度，不是通过/未通过结论。
type deepCheckResult struct {
	Status      string                `json:"status"`
	Coverage    deepCheckCoverage     `json:"coverage"`
	Conclusions []deepCheckConclusion `json:"conclusions"`
	Issues      []deepCheckIssue      `json:"issues"`
}

type deepCheckView struct {
	CheckID         string                `json:"checkId"`
	Kind            string                `json:"kind"`
	TaskID          string                `json:"taskId"`
	Revision        int64                 `json:"revision"`
	ObjectIndex     int                   `json:"objectIndex"`
	ResourceVersion string                `json:"resourceVersion"`
	InputDigest     string                `json:"inputDigest"`
	ResultDigest    string                `json:"resultDigest"`
	Status          string                `json:"status"`
	Coverage        deepCheckCoverage     `json:"coverage"`
	Conclusions     []deepCheckConclusion `json:"conclusions"`
	Issues          []deepCheckIssue      `json:"issues"`
	CreatedAt       time.Time             `json:"createdAt"`
}

// deepCheckCoverageSummary 是历史列表的公开覆盖摘要。status 始终取归档明文列；四个计数仅在归档仍为明文元数据时可从 coverage 提取。
// encrypted_v1 的 coverage payload 为密文，列表绝不为摘要解密，因此四个可选计数省略，客户端不得当作0。
type deepCheckCoverageSummary struct {
	Status          string `json:"status"`
	Reviewed        *int   `json:"reviewed,omitempty"`
	Unresolved      *int   `json:"unresolved,omitempty"`
	GapCount        *int   `json:"gapCount,omitempty"`
	LimitationCount *int   `json:"limitationCount,omitempty"`
}

// deepCheckSummary 只含历史发现所需公开元数据，不包含结论、问题、证据、gap原因或 limitations 文本。
type deepCheckSummary struct {
	CheckID         string                   `json:"checkId"`
	Kind            string                   `json:"kind"`
	Revision        int64                    `json:"revision"`
	ObjectIndex     int                      `json:"objectIndex"`
	ResourceVersion string                   `json:"resourceVersion"`
	Status          string                   `json:"status"`
	Coverage        deepCheckCoverageSummary `json:"coverage"`
	CreatedAt       time.Time                `json:"createdAt"`
}

type deepCheckHistoryPage struct {
	Items      []deepCheckSummary `json:"items"`
	NextCursor string             `json:"nextCursor,omitempty"`
}

func deepCheckSummaryFromStored(check storedDeepCheck) deepCheckSummary {
	reviewed, unresolved, gapCount, limitationCount := check.Result.Coverage.Reviewed, check.Result.Coverage.Unresolved, len(check.Result.Coverage.Gaps), len(check.Result.Coverage.Limitations)
	return deepCheckSummary{CheckID: check.ID, Kind: deepCheckKind, Revision: check.Revision, ObjectIndex: check.ObjectIndex, ResourceVersion: check.ResourceVersion,
		Status: check.Result.Status, Coverage: deepCheckCoverageSummary{Status: check.Result.Status, Reviewed: &reviewed, Unresolved: &unresolved, GapCount: &gapCount, LimitationCount: &limitationCount}, CreatedAt: check.CreatedAt}
}

type storedDeepCheck struct {
	ID              string
	TaskID          string
	Revision        int64
	ObjectIndex     int
	ResourceVersion string
	InputDigest     string
	ResultDigest    string
	Result          deepCheckResult
	CreatedAt       time.Time
}

// reviewer 最终结果只解码平台白名单字段及执行授权校验所需元数据；其余 NDJSON 字段在解码时丢弃。
type deepAuditCoverage struct {
	Status      string                `json:"status"`
	Gaps        []deepCheckGap        `json:"gaps"`
	Conclusions []deepCheckConclusion `json:"conclusions"`
}
type deepAuditComprehensive struct {
	Status         string   `json:"status"`
	Reviewed       int      `json:"reviewed"`
	Unresolved     int      `json:"unresolved"`
	Limitations    []string `json:"limitations"`
	MaterialNotice string   `json:"materialNotice"`
}
type deepAuditTerminal struct {
	Mode          string                  `json:"mode"`
	Calls         int64                   `json:"calls"`
	Coverage      *deepAuditCoverage      `json:"coverage"`
	Comprehensive *deepAuditComprehensive `json:"comprehensive"`
	Issues        []deepCheckIssue        `json:"issues"`
}

func normalizeDeepEvidence(items []deepCheckEvidence) []deepCheckEvidence {
	if items == nil {
		return []deepCheckEvidence{}
	}
	for index := range items {
		if items[index].WordAnchor != nil && *items[index].WordAnchor == (deepCheckWordAnchor{}) {
			items[index].WordAnchor = nil
		}
	}
	return items
}

// projectDeepAudit 仅接受无模型授权 local 终态，并将最终公开结论、问题和覆盖范围投影为有界结构。
func projectDeepAudit(terminal *deepAuditTerminal) (deepCheckResult, error) {
	if terminal == nil || terminal.Mode != "local" || terminal.Calls != 0 || terminal.Coverage == nil || terminal.Comprehensive == nil {
		return deepCheckResult{}, errDeepAuditProtocol
	}
	coverage := terminal.Coverage
	comprehensive := terminal.Comprehensive
	if (coverage.Status != "complete" && coverage.Status != "partial") || (comprehensive.Status != "complete" && comprehensive.Status != "partial") ||
		len(coverage.Gaps) > deepMaxGaps || len(coverage.Conclusions) > deepMaxConclusions || len(terminal.Issues) > deepMaxIssues || comprehensive.Reviewed < 0 || comprehensive.Unresolved < 0 || comprehensive.Unresolved > comprehensive.Reviewed {
		return deepCheckResult{}, errDeepAuditProtocol
	}
	gaps := coverage.Gaps
	if gaps == nil {
		gaps = []deepCheckGap{}
	}
	limitations := comprehensive.Limitations
	if limitations == nil {
		limitations = []string{}
	}
	conclusions := coverage.Conclusions
	if conclusions == nil {
		conclusions = []deepCheckConclusion{}
	}
	for index := range conclusions {
		if conclusions[index].ID == "" || conclusions[index].Title == "" || conclusions[index].Conclusion == "" {
			return deepCheckResult{}, errDeepAuditProtocol
		}
		conclusions[index].Evidence = normalizeDeepEvidence(conclusions[index].Evidence)
		if len(conclusions[index].Evidence) > 32 {
			return deepCheckResult{}, errDeepAuditProtocol
		}
	}
	issues := terminal.Issues
	if issues == nil {
		issues = []deepCheckIssue{}
	}
	for index := range issues {
		if issues[index].IssueID == "" || issues[index].Message == "" || issues[index].Kind == "" || issues[index].Status == "" {
			return deepCheckResult{}, errDeepAuditProtocol
		}
		issues[index].Evidence = normalizeDeepEvidence(issues[index].Evidence)
		if len(issues[index].Evidence) > 32 {
			return deepCheckResult{}, errDeepAuditProtocol
		}
	}
	status := deepCheckPartial
	if coverage.Status == "complete" && comprehensive.Status == "complete" && len(gaps) == 0 && len(limitations) == 0 {
		status = deepCheckComplete
	}
	result := deepCheckResult{Status: status,
		Coverage:    deepCheckCoverage{Status: status, Gaps: gaps, Limitations: limitations, Reviewed: comprehensive.Reviewed, Unresolved: comprehensive.Unresolved, MaterialNotice: comprehensive.MaterialNotice},
		Conclusions: conclusions, Issues: issues}
	canonical, err := json.Marshal(result)
	if err != nil || len(canonical) > deepMaxStoredResultBytes {
		return deepCheckResult{}, errDeepAuditProtocol
	}
	return result, nil
}

func deepInputDigest(wire, form, report []byte) string {
	hash := sha256.New()
	hash.Write([]byte("filing-task-deep-check.v1\x00"))
	hash.Write(wire)
	hash.Write([]byte{0})
	hash.Write(form)
	hash.Write([]byte{0})
	hash.Write(report)
	return hex.EncodeToString(hash.Sum(nil))
}

func deepCheckViewFromStored(check storedDeepCheck) deepCheckView {
	coverage := check.Result.Coverage
	if coverage.Gaps == nil {
		coverage.Gaps = []deepCheckGap{}
	}
	if coverage.Limitations == nil {
		coverage.Limitations = []string{}
	}
	conclusions := check.Result.Conclusions
	if conclusions == nil {
		conclusions = []deepCheckConclusion{}
	}
	issues := check.Result.Issues
	if issues == nil {
		issues = []deepCheckIssue{}
	}
	return deepCheckView{CheckID: check.ID, Kind: deepCheckKind, TaskID: check.TaskID, Revision: check.Revision, ObjectIndex: check.ObjectIndex,
		ResourceVersion: check.ResourceVersion, InputDigest: check.InputDigest, ResultDigest: check.ResultDigest, Status: check.Result.Status,
		Coverage: coverage, Conclusions: conclusions, Issues: issues, CreatedAt: check.CreatedAt}
}
