package aireview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"grade-business/internal/access"
	"grade-business/internal/cases"
	"grade-business/internal/geoarea"
	"grade-business/internal/httpx"
)

const uploadsPath = "/api/v1/ai-review/uploads"

type reviewUpload struct {
	cases.Attachment
	digest string
}

type reviewUploadSummary struct {
	cases.Attachment
	UploaderName     string     `json:"uploaderName"`
	AreaName         string     `json:"areaName,omitempty"`
	LatestRunID      string     `json:"latestRunId,omitempty"`
	LatestRunStatus  string     `json:"latestRunStatus,omitempty"`
	LatestRunAt      *time.Time `json:"latestRunAt,omitempty"`
	P0Count          *int       `json:"p0Count,omitempty"`
	P1Count          *int       `json:"p1Count,omitempty"`
	P2Count          *int       `json:"p2Count,omitempty"`
	ReviewQueueCount *int       `json:"reviewQueueCount,omitempty"`
	ReviewedCount    *int       `json:"reviewedCount,omitempty"`
}

type uploadCounts struct {
	Total     int `json:"total"`
	New       int `json:"new"`
	Active    int `json:"active"`
	Completed int `json:"completed"`
	Failed    int `json:"failed"`
	Other     int `json:"other"`
}

type uploadFilter struct {
	keyword, status, cursor string
	limit                   int
}

// parseUploadFilter 用途：校验独立目录的查询条件，保留上传页默认的最近 50 份记录。
// 参数：raw 为 URL 原始查询串，账号范围由服务端会话决定。
// 返回值：文件名、最近任务状态与翻页条件，未知或重复参数返回 ErrInput。
func parseUploadFilter(raw string) (uploadFilter, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return uploadFilter{}, ErrInput
	}
	f := uploadFilter{limit: 50}
	for key, entries := range values {
		if len(entries) != 1 {
			return f, ErrInput
		}
		switch key {
		case "q":
			f.keyword = entries[0]
			if !utf8.ValidString(f.keyword) || utf8.RuneCountInString(f.keyword) > 120 ||
				strings.ContainsRune(f.keyword, 0) {
				return f, ErrInput
			}
		case "status":
			f.status = entries[0]
			switch f.status {
			case "NEW", "QUEUED", "PARSING", "REVIEWING", "VALIDATING",
				"COMPLETED", "COMPLETED_WITH_GAPS", "FAILED", "CANCELLED", "INTERRUPTED":
			default:
				return f, ErrInput
			}
		case "cursor":
			f.cursor = entries[0]
			if !validID(f.cursor) {
				return f, ErrInput
			}
		case "limit":
			f.limit, err = strconv.Atoi(entries[0])
			if err != nil || f.limit < 1 || f.limit > 50 {
				return f, ErrInput
			}
		default:
			return f, ErrInput
		}
	}
	return f, nil
}

// listUploadsHTTP 用途：按授权辖区和最近审核状态分页查询独立上传记录。
// 参数：w、r 为受平台会话保护的响应和查询请求。
// 返回值：无，存在下一页时返回本页末条上传标识。
func (s *Service) listUploadsHTTP(w http.ResponseWriter, r *http.Request) {
	f, err := parseUploadFilter(r.URL.RawQuery)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	items, err := s.listUploads(r.Context(), f)
	var counts *uploadCounts
	if err == nil {
		var c uploadCounts
		c, err = s.countUploads(r.Context(), f.keyword)
		if err == nil {
			counts = &c
		}
	}
	page := struct {
		Items      []reviewUploadSummary `json:"items"`
		NextCursor string                `json:"nextCursor,omitempty"`
		Counts     *uploadCounts         `json:"counts,omitempty"`
	}{Items: items, Counts: counts}
	if len(items) > f.limit {
		page.Items = items[:f.limit]
		page.NextCursor = items[f.limit-1].ID
	}
	reply(w, 200, page, err)
}

// listUploads 用途：查询授权范围内的上传记录和最近任务，同一时间按标识稳定排序。
// 参数：ctx 提供登录账号和取消信号，f 为校验过的筛选与翻页条件。
// 返回值：多读一条用于识别下一页，越权游标无结果，读取错误向上传递。
func (s *Service) listUploads(ctx context.Context, f uploadFilter) ([]reviewUploadSummary, error) {
	actor, ok := access.Current(ctx)
	if !ok || (actor.Role != access.SystemAdmin && actor.Role != access.Regulator) {
		return nil, ErrNotFound
	}
	if s.db == nil {
		return nil, ErrUnavailable
	}
	rows, err := s.db.Query(ctx, `SELECT u.id::text, u.file_name, u.source_bytes, u.uploaded_at,
		a.display_name, COALESCE(u.area_code, ''), COALESCE(r.id::text, ''), COALESCE(r.status, ''), r.created_at,
		CASE WHEN r.status IN ('COMPLETED','COMPLETED_WITH_GAPS') AND r.result->>'contract'='dbdr-review-v2'
			AND jsonb_typeof(r.result->'summary'->'substantive_errors')='number'
			THEN (r.result->'summary'->>'substantive_errors')::int END,
		CASE WHEN r.status IN ('COMPLETED','COMPLETED_WITH_GAPS') AND r.result->>'contract'='dbdr-review-v2'
			AND jsonb_typeof(r.result->'summary'->'quality_defects')='number'
			THEN (r.result->'summary'->>'quality_defects')::int END,
		CASE WHEN r.status IN ('COMPLETED','COMPLETED_WITH_GAPS') AND r.result->>'contract'='dbdr-review-v2'
			AND jsonb_typeof(r.result->'summary'->'advisories')='number'
			THEN (r.result->'summary'->>'advisories')::int END,
		CASE WHEN r.status IN ('COMPLETED','COMPLETED_WITH_GAPS') AND r.result->>'contract'='dbdr-review-v2'
			AND jsonb_typeof(r.result->'summary'->'review_queue_items')='number'
			THEN (r.result->'summary'->>'review_queue_items')::int END,
		CASE WHEN r.status IN ('COMPLETED','COMPLETED_WITH_GAPS')
			THEN COALESCE(d.reviewed_count, 0) END
		FROM report_ai_review_uploads u
		JOIN access_accounts a ON a.id=u.owner_id
		LEFT JOIN LATERAL (
			SELECT id, status, created_at, result FROM report_ai_review_runs
			WHERE upload_id = u.id
			ORDER BY created_at DESC, id DESC
			LIMIT 1
		) r ON true
		LEFT JOIN LATERAL (
			SELECT COUNT(DISTINCT item_id)::int AS reviewed_count
			FROM report_ai_review_decisions
			WHERE run_id = r.id
		) d ON r.id IS NOT NULL AND r.status IN ('COMPLETED','COMPLETED_WITH_GAPS')
		WHERE `+access.ReviewUploadScope("$1")+`
		  AND ($2 = '' OR strpos(lower(u.file_name), lower($2)) > 0)
		  AND ($3 = '' OR ($3 = 'COMPLETED' AND r.status IN ('COMPLETED', 'COMPLETED_WITH_GAPS')) OR COALESCE(r.status, 'NEW') = $3)
		  AND ($4::text = '' OR (u.uploaded_at, u.id) < (
			SELECT u.uploaded_at, u.id FROM report_ai_review_uploads u
			WHERE `+access.ReviewUploadScope("$1")+` AND u.id = NULLIF($4::text, '')::uuid
		  ))
		ORDER BY u.uploaded_at DESC, u.id DESC
		LIMIT $5`, access.Districts(ctx), f.keyword, f.status, f.cursor, f.limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	areas := geoarea.RegulatorAreas()
	items := []reviewUploadSummary{}
	for rows.Next() {
		item := reviewUploadSummary{Attachment: cases.Attachment{Kind: "report_file"}}
		var areaCode string
		err = rows.Scan(&item.ID, &item.FileName, &item.Size, &item.UploadedAt,
			&item.UploaderName, &areaCode, &item.LatestRunID, &item.LatestRunStatus, &item.LatestRunAt,
			&item.P0Count, &item.P1Count, &item.P2Count, &item.ReviewQueueCount, &item.ReviewedCount)
		if err != nil {
			return nil, err
		}
		item.AreaName = areas[areaCode]
		items = append(items, item)
	}
	return items, rows.Err()
}

// countUploads 用途：按授权辖区与文件名关键词聚合独立报告的各审核状态计数。
// 参数：ctx 提供登录账号，keyword 为可选文件名子串。
// 返回值：总计、未审核、进行中、审核完成、审核失败及其他状态数量。
func (s *Service) countUploads(ctx context.Context, keyword string) (uploadCounts, error) {
	actor, ok := access.Current(ctx)
	if !ok || (actor.Role != access.SystemAdmin && actor.Role != access.Regulator) {
		return uploadCounts{}, ErrNotFound
	}
	if s.db == nil {
		return uploadCounts{}, ErrUnavailable
	}
	var c uploadCounts
	err := s.db.QueryRow(ctx, `SELECT
		COUNT(*)::int,
		COUNT(*) FILTER (WHERE COALESCE(r.status, 'NEW') = 'NEW')::int,
		COUNT(*) FILTER (WHERE r.status IN ('QUEUED', 'PARSING', 'REVIEWING', 'VALIDATING'))::int,
		COUNT(*) FILTER (WHERE r.status IN ('COMPLETED', 'COMPLETED_WITH_GAPS'))::int,
		COUNT(*) FILTER (WHERE r.status = 'FAILED')::int,
		COUNT(*) FILTER (WHERE r.status IN ('CANCELLED', 'INTERRUPTED'))::int
		FROM report_ai_review_uploads u
		LEFT JOIN LATERAL (
			SELECT status FROM report_ai_review_runs
			WHERE upload_id = u.id
			ORDER BY created_at DESC, id DESC
			LIMIT 1
		) r ON true
		WHERE `+access.ReviewUploadScope("$1")+`
		  AND ($2 = '' OR strpos(lower(u.file_name), lower($2)) > 0)`, access.Districts(ctx), keyword).
		Scan(&c.Total, &c.New, &c.Active, &c.Completed, &c.Failed, &c.Other)
	return c, err
}

// uploadHTTP 用途：接收一份独立审核 PDF，按上传时的辖区登记材料。
// 参数：w、r 为受平台会话保护的响应和单文件上传请求。
// 返回值：无。原文件及幂等重试通过校验后才能登记。
func (s *Service) uploadHTTP(w http.ResponseWriter, r *http.Request) {
	actor, ok := access.Current(r.Context())
	if !ok || (actor.Role != access.SystemAdmin && actor.Role != access.Regulator) {
		reply(w, 0, nil, ErrNotFound)
		return
	}
	if actor.Role == access.Regulator && access.RegulatorAreaNames(r.Context())[actor.AreaCode] == "" {
		reply(w, 0, nil, ErrNotFound)
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(values) != 1 || len(values["requestId"]) != 1 || !validID(values.Get("requestId")) {
		httpx.Error(w, 400, "invalid_upload_request", "上传请求已失效，请重新选择 PDF。")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, cases.MaxReportPDFSize+(64<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		httpx.Error(w, 400, "invalid_upload", "请选择一份 PDF 报告。")
		return
	}
	upload, err := s.saveUpload(r.Context(), actor, values.Get("requestId"), reader)
	var limit *http.MaxBytesError
	switch {
	case errors.Is(err, cases.ErrFileSize), errors.As(err, &limit):
		httpx.Error(w, 413, "invalid_upload_size", "请选择非空且不超过 200 MB 的 PDF。")
	case errors.Is(err, cases.ErrFileType), errors.Is(err, ErrInput):
		httpx.Error(w, 400, "invalid_upload", "请选择一份完整的 PDF 报告。")
	case errors.Is(err, ErrConflict):
		httpx.Error(w, 409, "upload_conflict", "本次上传的文件或辖区已变化，请重新选择。")
	default:
		reply(w, 201, upload.Attachment, err)
	}
}

// saveUpload 用途：流式验证 PDF、冻结内容摘要并按账号登记可重试的上传。
// 参数：ctx 控制请求，actor 为已鉴权的上传人及辖区，key 为上传标识，reader 提供文件。
// 返回值：冻结原件或同文件的已登记回执，格式、冲突或存储错误时拒绝登记。
// 副作用：明确失败时清理本次文件，提交结果不明时保留可能已登记的原件。
func (s *Service) saveUpload(ctx context.Context, actor access.Principal, key string, reader *multipart.Reader) (reviewUpload, error) {
	if s.root == "" {
		return reviewUpload{}, ErrUnavailable
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		return reviewUpload{}, ErrInput
	}
	id, err := newID()
	if err != nil {
		return reviewUpload{}, err
	}
	upload := reviewUpload{Attachment: cases.Attachment{ID: id, Kind: "report_file", FileName: part.FileName()}}
	path := s.uploadFile(id)
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return reviewUpload{}, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(path)
		}
	}()
	hash := sha256.New()
	upload.Size, err = cases.WriteReportPDF(file, upload.FileName, io.TeeReader(part, hash))
	closeErr := file.Close()
	if err != nil {
		return reviewUpload{}, err
	}
	if closeErr != nil {
		return reviewUpload{}, closeErr
	}
	if _, err = reader.NextPart(); err != io.EOF {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			return reviewUpload{}, err
		}
		return reviewUpload{}, ErrInput
	}
	upload.digest = hex.EncodeToString(hash.Sum(nil))
	keep = true
	err = s.db.QueryRow(ctx, `INSERT INTO report_ai_review_uploads
		(id,owner_id,request_id,file_name,source_sha256,source_bytes,area_code)
		VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')) ON CONFLICT(owner_id,request_id) DO NOTHING RETURNING uploaded_at`,
		id, actor.ID, key, upload.FileName, upload.digest, upload.Size, actor.AreaCode).Scan(&upload.UploadedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		keep = false
		var prior reviewUpload
		prior.Kind = upload.Kind
		err = s.db.QueryRow(ctx, `SELECT id::text,file_name,source_sha256,source_bytes,uploaded_at
			FROM report_ai_review_uploads WHERE owner_id=$1 AND request_id=$2
			AND area_code IS NOT DISTINCT FROM NULLIF($3,'')`, actor.ID, key, actor.AreaCode).
			Scan(&prior.ID, &prior.FileName, &prior.digest, &prior.Size, &prior.UploadedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return reviewUpload{}, ErrConflict
		}
		if err == nil && (prior.FileName != upload.FileName || prior.digest != upload.digest || prior.Size != upload.Size) {
			return reviewUpload{}, ErrConflict
		}
		return prior, err
	}
	var databaseError *pgconn.PgError
	if errors.As(err, &databaseError) {
		keep = false
	}
	return upload, err
}

func (s *Service) uploadFile(id string) string { return filepath.Join(s.root, "uploads", id+".pdf") }

// readUpload 用途：按当前授权范围读取独立原件元数据。
// 参数：ctx 提供平台身份，id 为服务器登记的材料标识。
// 返回值：可访问的原件，未知标识或越权访问返回 ErrNotFound。
func (s *Service) readUpload(ctx context.Context, id string) (reviewUpload, error) {
	actor, ok := access.Current(ctx)
	if !ok || (actor.Role != access.SystemAdmin && actor.Role != access.Regulator) || !validID(id) {
		return reviewUpload{}, ErrNotFound
	}
	upload := reviewUpload{Attachment: cases.Attachment{ID: id, Kind: "report_file"}}
	err := s.db.QueryRow(ctx, `SELECT file_name,source_bytes,source_sha256,uploaded_at
		FROM report_ai_review_uploads u WHERE id=$1 AND `+access.ReviewUploadScope("$2"), id, access.Districts(ctx)).
		Scan(&upload.FileName, &upload.Size, &upload.digest, &upload.UploadedAt)
	return upload, sourceError(err)
}

// reviewSource 用途：优先按授权辖区解析原件，独立任务不依赖平台办件表。
// 参数：ctx 为当前账号上下文，id 为报告或上传标识。
// 返回值：材料版本和可选的独立原件，访问受对应业务权限约束。
func (s *Service) reviewSource(ctx context.Context, id string) (int64, *reviewUpload, error) {
	if !validID(id) {
		return 0, nil, ErrNotFound
	}
	upload, err := s.readUpload(ctx, id)
	if err == nil {
		return 0, &upload, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return 0, nil, err
	}
	snapshot, err := s.records.ReportMaterials(ctx, id)
	return snapshot.Revision, nil, sourceError(err)
}

// uploadedPDFHTTP 用途：按当前账号和冻结材料身份提供原件预览及页码读取。
// 参数：w、r 为已鉴权的响应和预览请求。
// 返回值：无。支持 Range，HEAD 校验已保存的文件摘要。
func (s *Service) uploadedPDFHTTP(w http.ResponseWriter, r *http.Request) {
	upload, err := s.readUpload(r.Context(), r.PathValue("id"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if s.root == "" {
		reply(w, 0, nil, ErrUnavailable)
		return
	}
	file, err := os.Open(s.uploadFile(upload.ID))
	if err != nil {
		reply(w, 0, nil, sourceError(err))
		return
	}
	defer file.Close()
	if r.Method == http.MethodHead {
		hash := sha256.New()
		size, err := io.Copy(hash, io.LimitReader(file, upload.Size+1))
		if err != nil || size != upload.Size || hex.EncodeToString(hash.Sum(nil)) != upload.digest {
			reply(w, 0, nil, ErrConflict)
			return
		}
		w.Header().Set("X-Report-SHA256", upload.digest)
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, upload.FileName, upload.UploadedAt, file)
}
