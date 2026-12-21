// Package dataset 在系统管理员授权的范围内从冻结的审核结果生成独立标注任务。
package dataset

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/aireview"
	"grade-business/internal/filingcontract"
	"grade-business/internal/privacy"
)

type source struct {
	Kind     string    `json:"kind"`
	Job      string    `json:"job"`
	Resource string    `json:"resource"`
	Revision int64     `json:"revision"`
	Title    string    `json:"title"`
	Uploaded bool      `json:"uploaded"`
	Created  time.Time `json:"created"`
	Batch    string    `json:"batch"`
	Family   string    `json:"-"`
	Origin   string    `json:"-"`
	Digest   string    `json:"-"`
}

const sourceFields = `s.kind,s.job_id::text,s.resource_id::text,s.revision,s.title,s.uploaded,s.created_at,
coalesce(b.id::text,''),s.family,s.origin_key,s.source_digest`
const sourceJoin = ` FROM dataset_sources s LEFT JOIN dataset_batches b USING(kind,job_id) `

type evidence struct {
	Attachment string `json:"attachment,omitempty"`
	Location   string `json:"location"`
	Pages      []int  `json:"pages,omitempty"`
	Quote      string `json:"quote"`
	Status     string `json:"status,omitempty"`
}
type candidate struct {
	Group    string     `json:"group,omitempty"`
	Ref      string     `json:"ref,omitempty"`
	Digest   string     `json:"digest,omitempty"`
	Key      string     `json:"-"`
	Kind     string     `json:"-"`
	Rule     string     `json:"rule"`
	Title    string     `json:"title"`
	Message  string     `json:"message"`
	Outcome  string     `json:"outcome"`
	Prior    string     `json:"prior,omitempty"`
	Evidence []evidence `json:"evidence"`
}

// lane 根据审核运行的显式来源与可引用性分派任务，不替专家作结论。
func (c candidate) lane(partition string) string {
	if partition == "blind" {
		return "blind"
	}
	if c.Kind == "ledger" || c.Prior == "checked" || c.Outcome == "not_applicable" || c.Outcome == "NOT_RUN" || c.Outcome == "FAILED" {
		return "coverage"
	}
	if c.Kind == "gap" || c.Outcome == "incomplete" {
		return "supplement"
	}
	for _, e := range c.Evidence {
		if usable(e) {
			if c.Prior != "" && c.Kind != "manual" {
				return "verify"
			}
			return "expert"
		}
	}
	return "supplement"
}

// sealCandidate 在已配置平台加密的环境中按业务域保护完整原文。
func sealCandidate(ctx context.Context, c candidate) (string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return privacy.SealText(ctx, "dataset.snapshot", string(raw))
}

// openCandidate 读取已授权任务，密文异常时停止处理。
func openCandidate(ctx context.Context, raw string, c *candidate) error {
	value, err := privacy.OpenText(ctx, "dataset.snapshot", raw)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(value), c)
}

// reportTasks 只读经过原审核器身份校验的 V2 快照，判定按运行及正式条目标识精确关联。
func reportTasks(ctx context.Context, tx pgx.Tx, s source) ([]candidate, error) {
	var job aireview.Job
	var publication string
	var raw, appendix []byte
	var effective string
	err := tx.QueryRow(ctx, `SELECT coalesce(report_id,upload_id)::text,source_sha256,pages,mode,publication_sha256,result,appendix_d_snapshot,result->'run'->>'source_sha256'
 FROM report_ai_review_runs WHERE id=$1 AND status IN ('COMPLETED','COMPLETED_WITH_GAPS')`, s.Job).Scan(&job.ReportID, &job.SourceSHA256, &job.Pages, &job.Mode, &publication, &raw, &appendix, &effective)
	if err != nil {
		return nil, err
	}
	records, err := aireview.DatasetRecords(raw, job, publication)
	if err != nil {
		return nil, invalid
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT ON (item_id) item_id,decision FROM report_ai_review_decisions WHERE run_id=$1 ORDER BY item_id,id DESC`, s.Job)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	decisions := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		decisions[k] = v
	}
	tasks := make([]candidate, 0, len(records))
	for _, rec := range records {
		c := candidate{Key: rec.Key, Kind: rec.Kind, Rule: rec.Rule, Title: rec.Title, Message: rec.Message, Outcome: rec.Outcome, Prior: decisions[rec.Key]}
		for _, e := range rec.References {
			c.Evidence = append(c.Evidence, evidence{Location: e.Path, Pages: e.Pages, Quote: e.Quote, Status: e.Status})
		}
		tasks = append(tasks, c)
	}
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	if len(appendix) > 0 {
		details, e := appendixTasks(appendix, effective)
		if e != nil {
			return nil, e
		}
		tasks = append(tasks, details...)
	}
	return tasks, nil
}

// filingEvidence 保留附件、物理页及 Word 结构位置，不把预览摘要替代原文。
func filingEvidence(refs []filingcontract.Evidence) []evidence {
	var out []evidence
	for _, e := range refs {
		loc := e.Location
		w := e.WordAnchor
		if w.Paragraph > 0 {
			loc += fmt.Sprintf(" · 段落 %d", w.Paragraph)
		}
		if w.Table > 0 {
			loc += fmt.Sprintf(" · 表 %d 行 %d 列 %d", w.Table, w.Row, w.Column)
		}
		ev := evidence{Attachment: e.AttachmentID, Location: loc, Quote: e.Quote, Status: e.VerificationStatus}
		if e.PDFAnchor.Page > 0 {
			ev.Pages = []int{e.PDFAnchor.Page}
		}
		out = append(out, ev)
	}
	return out
}

// filingTasks 汇集当前和历史批次的冻结结论、问题、人工漏报与规则回执，覆盖核验单独留存。
func filingTasks(ctx context.Context, tx pgx.Tx, s source) ([]candidate, error) {
	var issues []filingcontract.Issue
	var coverage *filingcontract.Coverage
	var checks []filingcontract.Result
	err := tx.QueryRow(ctx, `SELECT audit_issues,audit_coverage,check_results FROM dataset_filings WHERE id=$1 AND filing_id=$2 AND revision=$3`, s.Job, s.Resource, s.Revision).Scan(&issues, &coverage, &checks)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT ON (k) k,decision,issue FROM (
 SELECT 'issue:'||issue_id k,decision,issue,version FROM filing_precheck_issue_reviews WHERE job_id=$1 AND filing_id=$2 AND material_revision=$3
 UNION ALL
 SELECT 'conclusion:'||conclusion_id,decision,NULL,version FROM filing_precheck_conclusion_reviews WHERE job_id=$1 AND filing_id=$2 AND material_revision=$3
 ) a ORDER BY k,version DESC`, s.Job, s.Resource, s.Revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prior := map[string]string{}
	for rows.Next() {
		var key, v string
		var manual *filingcontract.Issue
		if err := rows.Scan(&key, &v, &manual); err != nil {
			return nil, err
		}
		prior[key] = v
		if manual != nil && manual.Source == "human" && key == "issue:"+manual.ID {
			issues = append(issues, *manual)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	titles := map[string]string{}
	for _, r := range filingcontract.Rules() {
		titles[r.ID] = r.Title
	}
	var out []candidate
	for _, issue := range issues {
		if issue.ID == "" {
			return nil, invalid
		}
		k := "issue:" + issue.ID
		kind := "issue"
		if issue.Source == "human" {
			kind = "manual"
		} else if issue.Kind == "coverage" {
			kind = "gap"
		}
		outcome := issue.Kind
		if issue.Status == "pending" {
			outcome = "pending"
		}
		out = append(out, candidate{Key: k, Kind: kind, Rule: issue.RuleID, Title: titles[issue.RuleID], Message: issue.Message, Outcome: outcome, Prior: prior[k], Evidence: filingEvidence(issue.Evidence)})
	}
	if coverage != nil {
		for _, c := range coverage.Conclusions {
			if c.ID == "" {
				return nil, invalid
			}
			key := "conclusion:" + c.ID
			out = append(out, candidate{Key: key, Kind: "conclusion", Rule: strings.Join(c.RuleIDs, "、"), Title: c.Title, Message: c.Reason, Outcome: c.Conclusion, Prior: prior[key], Evidence: filingEvidence(c.Evidence)})
		}
		for i, g := range coverage.Gaps {
			out = append(out, candidate{Key: fmt.Sprintf("gap:%d", i), Kind: "gap", Rule: g.SubcheckRuleID, Title: "备案覆盖缺口", Message: g.Reason, Outcome: "GAP", Evidence: []evidence{{Attachment: g.AttachmentID, Location: g.Location}}})
		}
	}
	for i, c := range checks {
		out = append(out, candidate{Key: fmt.Sprintf("rule:%d", i), Kind: "rule", Rule: c.RuleID, Title: titles[c.RuleID], Message: c.Message, Outcome: c.Status, Evidence: filingEvidence(c.Evidence)})
	}
	return out, nil
}

type production struct {
	Kind       string `json:"kind"`
	Job        string `json:"job"`
	Partition  string `json:"partition"`
	Authorized bool   `json:"authorized"`
}

// produce 在同一事务内完成授权登记、同源隔离和任务创建。重复导入返回原批次。
func produce(ctx context.Context, tx pgx.Tx, actor string, p production) (string, error) {
	if !p.Authorized || !validID(p.Job) || (p.Partition != "train" && p.Partition != "dev" && p.Partition != "blind") {
		return "", invalid
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE dataset_batches IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return "", err
	}
	rows, err := tx.Query(ctx, "SELECT "+sourceFields+sourceJoin+" WHERE s.kind=$1 AND s.job_id=$2", p.Kind, p.Job)
	if err != nil {
		return "", err
	}
	s, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[source])
	if err != nil {
		return "", err
	}
	bindings := []string{s.Family, s.Origin}
	if validDigest(s.Digest) {
		bindings = append(bindings, "result:"+s.Digest)
	}
	if err = checkBindings(ctx, tx, bindings, p.Partition); err != nil {
		return "", err
	}
	var conflict bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dataset_batches WHERE
 ((family=$1 OR origin_key=$2) AND partition<>$3) OR (kind=$4 AND job_id=$5 AND revoked_at IS NOT NULL))`, s.Family, s.Origin, p.Partition, s.Kind, s.Job).Scan(&conflict)
	if err != nil {
		return "", err
	}
	if conflict {
		return "", partitionConflict
	}
	if s.Batch != "" {
		return s.Batch, nil
	}
	var tasks []candidate
	if s.Kind == "report" {
		tasks, err = reportTasks(ctx, tx, s)
	} else {
		tasks, err = filingTasks(ctx, tx, s)
	}
	if err != nil {
		return "", err
	}
	if len(tasks) == 0 {
		return "", emptySource
	}
	err = tx.QueryRow(ctx, `INSERT INTO dataset_batches(kind,job_id,resource_id,revision,family,origin_key,source_digest,title,partition,created_by,bindings)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id::text`, s.Kind, s.Job, s.Resource, s.Revision, s.Family, s.Origin, s.Digest, s.Title, p.Partition, actor, bindings).Scan(&s.Batch)
	if err != nil {
		return "", err
	}
	if err = insertTasks(ctx, tx, s.Batch, p.Partition, tasks, 0); err != nil {
		return "", err
	}
	if p.Partition != "blind" {
		if _, err = collectFeedback(ctx, tx, s, actor, false); err != nil {
			return "", err
		}
	}
	return s.Batch, nil
}
