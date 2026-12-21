package dataset

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"grade-business/internal/access"
	"grade-business/internal/httpx"
)

var (
	invalid           = errors.New("请求无效，请核对材料、授权、裁决及原文依据")
	conflict          = errors.New("任务已变更或需要其他专家处理，请刷新任务")
	partitionConflict = errors.New("该来源已撤回，或同源材料已划入其他分区")
	labelConflict     = errors.New("同一原文输入对应不同裁决，请先复核或隔离冲突样本")
	emptySource       = errors.New("当前批次没有可提取的审核单元")
	noSamples         = errors.New("没有符合该格式的已核样本。偏好对还需同一输入的明确相反判定")
)

func validID(id string) bool {
	var u pgtype.UUID
	return len(id) == 36 && u.Scan(id) == nil && u.Valid && u.String() == id
}

type action func(http.ResponseWriter, *http.Request, pgx.Tx, string) (any, error)

// Register 将数据中心限定在主平台，复用会话、跨站请求防护和审计链。
func Register(mux *http.ServeMux, pool *pgxpool.Pool) {
	register := func(method, path string, fn action) {
		mux.HandleFunc(method+" /api/v1/admin/dataset/"+path, func(w http.ResponseWriter, r *http.Request) {
			actor, ok := access.Current(r.Context())
			if !ok || actor.Role != access.SystemAdmin || actor.ID == "" || actor.MustChange {
				httpx.Error(w, 403, "permission_denied", "仅系统管理员可进入数据中心")
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			if strings.Contains(path, "{id}") && !validID(r.PathValue("id")) {
				respondError(w, invalid)
				return
			}
			tx, err := pool.Begin(r.Context())
			if err != nil {
				respondError(w, err)
				return
			}
			defer tx.Rollback(r.Context())
			value, err := fn(w, r, tx, actor.ID)
			if err == nil {
				err = tx.Commit(r.Context())
			}
			if err != nil {
				respondError(w, err)
				return
			}
			if body, ok := value.([]byte); ok {
				w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
				w.Header().Set("Content-Disposition", "attachment; filename=dataset-"+r.PathValue("id")+".jsonl")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				_, _ = w.Write(body)
				return
			}
			httpx.JSON(w, 200, value)
		})
	}
	register("GET", "reasons", func(_ http.ResponseWriter, _ *http.Request, _ pgx.Tx, _ string) (any, error) {
		return reasonChoices, nil
	})
	register("POST", "imports", importHTTP)
	register("POST", "batches/{id}/feedback", feedbackHTTP)
	register("GET", "teacher", teacherInfo)
	register("POST", "batches/{id}/teach", teachHTTP)
	register("GET", "sources", sources)
	register("GET", "batches", batches)
	register("POST", "batches", func(w http.ResponseWriter, r *http.Request, tx pgx.Tx, a string) (any, error) {
		var p production
		if httpx.Decode(w, r, &p) != nil {
			return nil, invalid
		}
		return produce(r.Context(), tx, a, p)
	})
	register("POST", "batches/{id}/revoke", func(w http.ResponseWriter, r *http.Request, tx pgx.Tx, a string) (any, error) {
		var body struct {
			Confirmed bool `json:"confirmed"`
		}
		if httpx.Decode(w, r, &body) != nil || !body.Confirmed {
			return nil, invalid
		}
		var id string
		err := tx.QueryRow(r.Context(), "UPDATE dataset_batches SET revoked_at=clock_timestamp(),revoked_by=$2 WHERE id=$1 AND revoked_at IS NULL RETURNING id::text", r.PathValue("id"), a).Scan(&id)
		return id, err
	})
	register("GET", "batches/{id}/tasks", tasks)
	register("GET", "tasks/{id}", func(_ http.ResponseWriter, r *http.Request, tx pgx.Tx, a string) (any, error) {
		return readTask(r.Context(), tx, r.PathValue("id"), a, false)
	})
	register("POST", "tasks/{id}/labels", func(w http.ResponseWriter, r *http.Request, tx pgx.Tx, a string) (any, error) {
		var l label
		if httpx.Decode(w, r, &l) != nil {
			return nil, invalid
		}
		return annotate(r.Context(), tx, r.PathValue("id"), a, l)
	})
	register("POST", "batches/{id}/claims", manualClaim)
	register("GET", "releases", releases)
	register("GET", "releases/{id}/members", members)
	register("POST", "batches/{id}/releases", func(w http.ResponseWriter, r *http.Request, tx pgx.Tx, a string) (any, error) {
		var p struct {
			Format     string `json:"format"`
			Authorized bool   `json:"authorized"`
		}
		if httpx.Decode(w, r, &p) != nil || !p.Authorized {
			return nil, invalid
		}
		return publish(r.Context(), tx, r.PathValue("id"), a, p.Format)
	})
	register("GET", "releases/{id}/export", func(_ http.ResponseWriter, r *http.Request, tx pgx.Tx, _ string) (any, error) {
		return download(r.Context(), tx, r.PathValue("id"))
	})
}

func respondError(w http.ResponseWriter, err error) {
	switch err {
	case teacherUnavailable, teacherFailed:
		httpx.Error(w, 503, "teacher_unavailable", err.Error())
	case invalid, emptySource, noSamples:
		httpx.Error(w, 400, "invalid_dataset", err.Error())
	case partitionConflict, labelConflict, conflict:
		httpx.Error(w, 409, "dataset_conflict", err.Error())
	default:
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.Error(w, 404, "not_found", "记录不存在、已撤回或已失效")
			return
		}
		httpx.Error(w, 500, "dataset_failed", "数据中心操作失败，请检查当前服务与数据库状态")
	}
}

func offset(r *http.Request) (int, error) {
	raw := r.URL.Query().Get("offset")
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, invalid
	}
	return n, nil
}

// sources 列出已完成、可追溯的审核运行，不在列表中加载原件、证据和机器理由。
func sources(_ http.ResponseWriter, r *http.Request, tx pgx.Tx, _ string) (any, error) {
	n, err := offset(r)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(r.Context(), "SELECT "+sourceFields+sourceJoin+`
 WHERE ($1='' OR s.kind=$1) AND strpos(lower(s.title),lower($2))>0
 ORDER BY s.created_at DESC,s.job_id DESC LIMIT 21 OFFSET $3`, r.URL.Query().Get("kind"), r.URL.Query().Get("q"), n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[source])
}

func list(r *http.Request, tx pgx.Tx, query string, args ...any) ([]map[string]any, error) {
	rows, err := tx.Query(r.Context(), query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToMap)
}

// batches 将审核运行与独立标注进度对账，每条任务仅统计一次。
func batches(_ http.ResponseWriter, r *http.Request, tx pgx.Tx, _ string) (any, error) {
	return list(r, tx, `SELECT b.id::text,b.title,b.kind,b.partition,b.revision,b.created_at AS created,b.external,
 count(DISTINCT coalesce(nullif(t.group_key,''),t.id::text)) AS groups,
 count(*) FILTER(WHERE t.kind='appendix' AND b.partition<>'blind') AS appendix,
 count(*) FILTER(WHERE p.task_id IS NOT NULL AND t.stage='open') AS predicted,
 count(*) FILTER(WHERE p.disputed AND t.stage='open') AS disputed,
 b.resource_id::text AS resource,b.job_id::text AS job,b.revoked_at IS NOT NULL AS revoked,coalesce(s.uploaded,false) AS uploaded,
 count(*) FILTER(WHERE t.stage='open' AND t.lane='verify') AS verify,
 count(*) FILTER(WHERE t.stage='open' AND t.lane='expert') AS expert,
 count(*) FILTER(WHERE t.stage='open' AND t.lane='supplement') AS supplement,
 count(*) FILTER(WHERE t.stage='open' AND t.lane='coverage') AS coverage,
 count(*) FILTER(WHERE t.stage='ready' AND l.same_basis) AS preferences,
 count(*) FILTER(WHERE t.stage='ready' AND l.verdict='issue') AS confirmed,
 count(*) FILTER(WHERE t.stage='ready' AND l.verdict='clear') AS cleared,
 count(*) AS total,count(*) FILTER(WHERE t.stage='open') AS open,
 count(*) FILTER(WHERE t.stage='second') AS second,count(*) FILTER(WHERE t.stage='arbitrate') AS arbitrate,
 count(*) FILTER(WHERE t.stage='ready') AS ready,count(*) FILTER(WHERE t.stage='hold') AS hold
 FROM dataset_batches b JOIN dataset_tasks t ON t.batch_id=b.id
 LEFT JOIN dataset_predictions p ON p.task_id=t.id AND p.version=t.version
 LEFT JOIN dataset_labels l ON l.task_id=t.id AND l.version=t.version
 LEFT JOIN dataset_sources s ON s.kind=b.kind AND s.job_id=b.job_id
 GROUP BY b.id,s.uploaded ORDER BY b.created_at DESC,b.id`)
}

// tasks 在服务端隐藏盲审标签，随机抽取按固定种子分页，避免刷新后遗漏。
func tasks(_ http.ResponseWriter, r *http.Request, tx pgx.Tx, actor string) (any, error) {
	n, err := offset(r)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	rows, err := list(r, tx, `SELECT t.id::text,t.ordinal,t.version,t.stage,t.lane,p.disputed,
 CASE WHEN b.partition='blind' THEN 'blind' ELSE t.kind END kind,
 CASE WHEN b.partition='blind' THEN '' ELSE t.payload END snapshot
 FROM dataset_tasks t JOIN dataset_batches b ON b.id=t.batch_id LEFT JOIN dataset_predictions p ON p.task_id=t.id AND p.version=t.version
 WHERE b.id=$1 AND b.revoked_at IS NULL AND ($2='' OR t.stage=$2)
 AND ($3='' OR (b.partition<>'blind' AND t.kind=$3)) AND ($6='' OR t.lane=$6) AND ($7='' OR ($7='disputed' AND p.disputed) OR ($7='done' AND p.task_id IS NOT NULL) OR ($7='none' AND p.task_id IS NULL))
 ORDER BY CASE WHEN $4<>'' OR b.partition='blind' THEN md5(t.id::text||$4) END,
 p.disputed DESC NULLS LAST,CASE t.lane WHEN 'verify' THEN 1 WHEN 'expert' THEN 2 WHEN 'supplement' THEN 3 ELSE 4 END,t.ordinal,t.id
 LIMIT 31 OFFSET $5`, r.PathValue("id"), q.Get("stage"), q.Get("kind"), q.Get("seed"), n, q.Get("lane"), q.Get("prediction"))
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		var c candidate
		if row["kind"] == "blind" {
			c.Title = "独立核查"
			row["ordinal"] = n + i
		} else if err = openCandidate(r.Context(), row["snapshot"].(string), &c); err != nil {
			return nil, err
		}
		delete(row, "snapshot")
		row["group"] = c.Group
		row["title"], row["rule"], row["prior"] = c.Title, c.Rule, c.Prior
	}
	return rows, nil
}

func releases(_ http.ResponseWriter, r *http.Request, tx pgx.Tx, _ string) (any, error) {
	return list(r, tx, `SELECT r.id::text,b.id::text AS batch,r.created_at AS created,r.digest,b.title,r.format,b.partition,count(*) AS total,
 b.revoked_at IS NULL AND bool_and(t.stage='ready' AND t.version=m.version) AS active
 FROM dataset_releases r JOIN dataset_batches b ON b.id=r.batch_id JOIN dataset_members m ON m.release_id=r.id JOIN dataset_tasks t ON t.id=m.task_id
 GROUP BY r.id,b.id ORDER BY r.created_at DESC,r.id`)
}

// members 沿用导出顺序返回行号及内部标注链，已失效的版本不再提供定位入口。
func members(_ http.ResponseWriter, r *http.Request, tx pgx.Tx, _ string) (any, error) {
	n, err := offset(r)
	if err != nil {
		return nil, err
	}
	return list(r, tx, `SELECT row_number() OVER(ORDER BY m.input_hash) AS line,
   t.id::text AS task,m.version,t.ordinal,r.batch_id::text AS batch,
   CASE WHEN b.partition='blind' THEN 'blind' ELSE t.kind END kind
 FROM dataset_members m JOIN dataset_releases r ON r.id=m.release_id
 JOIN dataset_batches b ON b.id=r.batch_id JOIN dataset_tasks t ON t.id=m.task_id
 WHERE r.id=$1 AND b.revoked_at IS NULL AND NOT EXISTS (
   SELECT 1 FROM dataset_members x JOIN dataset_tasks d ON d.id=x.task_id
   WHERE x.release_id=r.id AND (d.version<>x.version OR d.stage<>'ready'))
 ORDER BY m.input_hash LIMIT 20 OFFSET $2`, r.PathValue("id"), n)
}

// manualClaim 从已冻结的证据新建漏报主张，手工补录仍须经过独立标注及原文授权。
func manualClaim(w http.ResponseWriter, r *http.Request, tx pgx.Tx, actor string) (any, error) {
	var in struct {
		Title string   `json:"title"`
		Tasks []string `json:"tasks"`
	}
	if httpx.Decode(w, r, &in) != nil || len(in.Tasks) < 1 || len(in.Tasks) > 20 {
		return nil, invalid
	}
	in.Title = strings.TrimSpace(in.Title)
	if len(in.Title) == 0 || len(in.Title) > 600 || strings.ContainsRune(in.Title, 0) {
		return nil, invalid
	}
	batch := r.PathValue("id")
	c := candidate{Kind: "manual", Title: in.Title, Outcome: "manual"}
	slices.Sort(in.Tasks)
	for i, id := range in.Tasks {
		if !validID(id) || (i > 0 && id == in.Tasks[i-1]) {
			return nil, invalid
		}
		t, err := readTask(r.Context(), tx, id, actor, true)
		if err != nil {
			return nil, err
		}
		if t.Batch != batch || t.Kind == "manual" || t.Partition == "blind" {
			return nil, invalid
		}
		c.Evidence = append(c.Evidence, t.Item.Evidence...)
	}
	if c.lane("train") == "supplement" {
		return nil, invalid
	}
	payload, err := sealCandidate(r.Context(), c)
	if err != nil {
		return nil, err
	}
	var id string
	err = tx.QueryRow(r.Context(), `INSERT INTO dataset_tasks(batch_id,item_key,kind,ordinal,lane,payload)
 SELECT $1,'manual:'||$2,'manual',count(*)::int,'expert',$3 FROM dataset_tasks WHERE batch_id=$1
 ON CONFLICT(batch_id,item_key) DO UPDATE SET item_key=excluded.item_key RETURNING id::text`, batch, hash([]byte(strings.Join(in.Tasks, ",")+":"+in.Title)), payload).Scan(&id)
	return id, err
}
