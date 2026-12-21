package dataset

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type material struct {
	SHA   string `json:"sha256"`
	Pages int    `json:"pages"`
	Form  struct {
		SHA string `json:"sha256"`
	} `json:"filing_form"`
	Report struct {
		SHA string `json:"sha256"`
	} `json:"classification_report"`
	Review string `json:"reviewSHA256"`
	Parsed string `json:"parsedSHA256"`
}
type occurrence struct {
	Source, Reference, SourceKey, Rule, Title string
	Evidence                                  []evidence
}
type packRow struct {
	CandidateID, Task, Source, Category, Subcategory, Section string
	RecordIndex                                               *int
	Fields                                                    map[string]fact
	Occurrences                                               []occurrence
	TrainingApproved                                          bool
	ExpertVerdict                                             *string
	ExpertReason                                              *string
	ExpertEvidence                                            []int
}
type importGroup struct {
	kind     string
	tasks    []candidate
	bindings []string
}

func (g *importGroup) bind(keys ...string) {
	g.bindings = append(g.bindings, keys...)
}

// parsePack 将复核包拆成逐来源任务，主张组只用于导航，任何来源均须独立判定。
func parsePack(data, idx []byte) ([]importGroup, error) {
	var index map[string]material
	if json.Unmarshal(idx, &index) != nil {
		return nil, invalid
	}
	groups := map[string]*importGroup{"report": {kind: "report"}, "filing": {kind: "filing"}}
	seen := map[string]bool{}
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var r packRow
		if json.Unmarshal(line, &r) != nil || strings.TrimSpace(r.CandidateID) == "" || len(r.CandidateID) > 160 || seen[r.CandidateID] || r.TrainingApproved || r.ExpertVerdict != nil || r.ExpertReason != nil || len(r.ExpertEvidence) != 0 {
			return nil, invalid
		}
		seen[r.CandidateID] = true
		switch r.Task {
		case "appendix_d_consistency":
			m := index[r.Source]
			if !validDigest(m.SHA) || !validDigest(m.Parsed) || m.Pages < 1 || r.RecordIndex == nil || *r.RecordIndex < 0 || len(r.Fields) != 6 {
				return nil, invalid
			}
			var fields []fact
			for _, k := range fieldKeys {
				v, ok := r.Fields[k]
				if !ok {
					return nil, invalid
				}
				fields = append(fields, v)
			}
			c := detailCandidate(*r.RecordIndex, r.Section, r.Category, r.Subcategory, fields, m.Pages, false, true)
			if c.Outcome != "record" {
				return nil, invalid
			}
			c.Key = r.Source + ":" + c.Key
			c.Group, c.Ref, c.Digest = r.CandidateID, r.Source+" · "+c.Ref, m.SHA
			g := groups["report"]
			g.bind("pdf:"+m.SHA, "parsed:"+m.Parsed)
			g.tasks = append(g.tasks, c)
		case "filing_conclusion", "report_review":
			if len(r.Occurrences) == 0 {
				return nil, invalid
			}
			for _, o := range r.Occurrences {
				m := index[o.Source]
				if !validDigest(m.Review) || o.SourceKey == "" || o.Reference == "" || len(o.SourceKey) > 512 || o.Title == "" || len(o.Evidence) == 0 {
					return nil, invalid
				}
				c := candidate{Key: o.Source + ":" + o.SourceKey, Group: r.CandidateID, Ref: o.Reference + " · " + o.SourceKey, Rule: o.Rule, Title: o.Title, Digest: m.Review, Kind: "conclusion", Evidence: o.Evidence, Outcome: "unlabeled"}
				g := groups["filing"]
				if r.Task == "report_review" {
					g = groups["report"]
					c.Kind = "review"
					if !validDigest(m.SHA) || m.Pages <= 0 {
						return nil, invalid
					}
					g.bind("pdf:" + m.SHA)
				} else {
					if !validDigest(m.Form.SHA) || !validDigest(m.Report.SHA) {
						return nil, invalid
					}
					g.bind("file:"+m.Form.SHA, "file:"+m.Report.SHA)
				}
				g.bind("result:" + m.Review)
				for _, e := range o.Evidence {
					if !usable(e) {
						return nil, invalid
					}
					if g.kind == "report" {
						if len(e.Pages) == 0 {
							return nil, invalid
						}
						for _, n := range e.Pages {
							if n > m.Pages {
								return nil, invalid
							}
						}
					} else if e.Attachment != "filing_form" && e.Attachment != "classification_report" {
						return nil, invalid
					}
				}
				g.tasks = append(g.tasks, c)
			}
		default:
			return nil, invalid
		}
	}
	var out []importGroup
	for _, k := range []string{"filing", "report"} {
		if len(groups[k].tasks) > 0 {
			out = append(out, *groups[k])
		}
	}
	if len(out) == 0 {
		return nil, emptySource
	}
	return out, nil
}

// groupDigest 同时绑定原文、来源键和任务类型，避免序列化快照时省略的键造成不同位置共用批次。
func groupDigest(g importGroup) (string, error) {
	type entry struct {
		Key, Kind string
		Item      candidate
	}
	items := make([]entry, len(g.tasks))
	for i, c := range g.tasks {
		items[i] = entry{c.Key, c.Kind, c}
	}
	sort.Strings(g.bindings)
	payload, err := json.Marshal(items)
	if err != nil {
		return "", err
	}
	return hash(append(payload, []byte(strings.Join(g.bindings, ","))...)), nil
}

// storeGroup 按内容和来源冻结外部任务，不伪造业务案件或原审核判定。
func storeGroup(ctx context.Context, tx pgx.Tx, g importGroup, part, title, actor string) (string, error) {
	if len(g.tasks) == 0 {
		return "", emptySource
	}
	digest, err := groupDigest(g)
	if err != nil {
		return "", err
	}
	g.bind("pack:" + digest)
	if err = checkBindings(ctx, tx, g.bindings, part); err != nil {
		return "", err
	}
	var id string
	err = tx.QueryRow(ctx, `SELECT id::text FROM dataset_batches WHERE external AND kind=$1 AND source_digest=$2 AND revoked_at IS NULL`, g.kind, digest).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != pgx.ErrNoRows {
		return "", err
	}
	label := "备案"
	if g.kind == "report" {
		label = "报告"
	}
	err = tx.QueryRow(ctx, `INSERT INTO dataset_batches(kind,job_id,resource_id,revision,family,origin_key,source_digest,title,partition,created_by,external,bindings)
 VALUES($1,gen_random_uuid(),gen_random_uuid(),0,$2,$2,$3,$4,$5,$6,true,$7) RETURNING id::text`, g.kind, "pack:"+digest, digest, title+" · "+label, part, actor, g.bindings).Scan(&id)
	if err != nil {
		return "", err
	}
	return id, insertTasks(ctx, tx, id, part, g.tasks, 0)
}

// checkBindings 以原件、解析和审核摘要约束同一材料用途，跨分区或已撤回时拒绝重入。
func checkBindings(ctx context.Context, tx pgx.Tx, keys []string, partition string) error {
	var bad bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dataset_batches WHERE
 (bindings && $1::text[] OR origin_key=ANY($1) OR family=ANY($1)) AND (partition<>$2 OR revoked_at IS NOT NULL))`, keys, partition).Scan(&bad)
	if err != nil {
		return err
	}
	if bad {
		return partitionConflict
	}
	return nil
}

// importHTTP 只接受管理员选取的本地材料，不根据索引路径访问文件系统。
func importHTTP(w http.ResponseWriter, r *http.Request, tx pgx.Tx, actor string) (any, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 132<<20)
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, invalid
	}
	args := map[string][]byte{}
	limits := map[string]int{"data": 128 << 20, "index": 3 << 20, "partition": 8, "title": 300, "authorized": 8, "mode": 16}
	for {
		part, e := reader.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, invalid
		}
		key := part.FormName()
		limit := limits[key]
		if limit == 0 || args[key] != nil {
			return nil, invalid
		}
		raw, e := io.ReadAll(io.LimitReader(part, int64(limit+1)))
		if e != nil || len(raw) > limit || !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
			return nil, invalid
		}
		args[key] = raw
	}
	partition := string(args["partition"])
	title := strings.TrimSpace(string(args["title"]))
	if title == "" || string(args["authorized"]) != "true" || (partition != "train" && partition != "dev" && partition != "blind") {
		return nil, invalid
	}
	var groups []importGroup
	switch string(args["mode"]) {
	case "pack":
		groups, err = parsePack(args["data"], args["index"])
	case "publication":
		var p publication
		if json.Unmarshal(args["data"], &p) != nil {
			return nil, invalid
		}
		tasks, e := appendixTasks(args["data"], p.Meta.Source)
		if e != nil {
			return nil, e
		}
		groups = []importGroup{{kind: "report", tasks: tasks, bindings: []string{"pdf:" + p.Meta.Source, "parsed:" + hash(args["data"])}}}
	default:
		return nil, invalid
	}
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(r.Context(), "LOCK TABLE dataset_batches IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return nil, err
	}
	var ids []string
	for _, g := range groups {
		id, e := storeGroup(r.Context(), tx, g, partition, title, actor)
		if e != nil {
			return nil, e
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// insertTasks 为每个来源分配独立任务，按序批量写入并保留分组标识。
func insertTasks(ctx context.Context, tx pgx.Tx, batch, partition string, tasks []candidate, start int) error {
	seen := map[string]bool{}
	items := make([][]any, 0, len(tasks))
	for i, c := range tasks {
		if c.Key == "" || seen[c.Key] || strings.ContainsRune(c.Key+c.Group, 0) || len(c.Key) > 1500 {
			return invalid
		}
		seen[c.Key] = true
		raw, err := sealCandidate(ctx, c)
		if err != nil {
			return err
		}
		group := c.Group
		if group == "" {
			group = fmt.Sprintf("task:%d", i+start)
		}
		items = append(items, []any{batch, c.Key, c.Kind, i + start, c.lane(partition), raw, group})
	}
	_, err := tx.CopyFrom(ctx, pgx.Identifier{"dataset_tasks"}, []string{"batch_id", "item_key", "kind", "ordinal", "lane", "payload", "group_key"}, pgx.CopyFromRows(items))
	return err
}
