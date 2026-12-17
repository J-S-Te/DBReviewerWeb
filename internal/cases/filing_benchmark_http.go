package cases

import (
	"bytes"
	"net/http"
	"strings"
	"time"

	"grade-business/internal/access"
	"grade-business/internal/benchmarksample"
	"grade-business/internal/filingcontract"
	"grade-business/internal/httpx"
)

type benchmarkRow struct {
	RuleTitle string    `json:"ruleTitle,omitempty"`
	ID        string    `json:"id"`
	Category  string    `json:"correctionCategory"`
	RuleID    string    `json:"ruleId"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

const benchmarkPageSize = 20

// sampleAdmin 用途 将跨案件的纠偏样本库限定给系统管理员。
// 参数 w、r 为响应与已认证请求。
// 返回值 会话是否可读取样本。
func sampleAdmin(w http.ResponseWriter, r *http.Request) bool {
	actor, ok := access.Current(r.Context())
	if !ok || actor.ID == "" || actor.Role != access.SystemAdmin {
		httpx.Error(w, http.StatusForbidden, "permission_denied", "当前账号无权管理纠偏样本。")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return true
}

// listBenchmarkSamples 用途 按创建时间分页列出脱敏任务，不返回办件、人员、原件信息或备注。
// 参数 w 为响应，r 提供可选的上一页游标。
// 返回值 无。
func (s *Service) listBenchmarkSamples(w http.ResponseWriter, r *http.Request) {
	if !sampleAdmin(w, r) {
		return
	}
	cursor := r.URL.Query().Get("before")
	if cursor != "" && !validID(cursor) {
		respondError(w, ErrInvalid)
		return
	}
	rows, err := s.db.Query(r.Context(), `SELECT id,category,rule_id,status,created_at FROM filing_benchmark_samples
 WHERE $1::text='' OR (created_at,id)<(SELECT created_at,id FROM filing_benchmark_samples WHERE id=NULLIF($1,'')::uuid)
 ORDER BY created_at DESC,id DESC LIMIT $2`, cursor, benchmarkPageSize+1)
	if err != nil {
		respondError(w, err)
		return
	}
	defer rows.Close()
	titles := map[string]string{"text": "文字质量", "system_description": "系统描述", "classification": "定级准确性"}
	for _, rule := range filingcontract.Rules() {
		titles[rule.ID] = rule.Title
	}
	page := make([]benchmarkRow, 0, benchmarkPageSize)
	for rows.Next() {
		var rec benchmarkRow
		if err := rows.Scan(&rec.ID, &rec.Category, &rec.RuleID, &rec.Status, &rec.CreatedAt); err != nil {
			respondError(w, err)
			return
		}
		rec.RuleTitle = titles[rec.RuleID]
		page = append(page, rec)
	}
	if err := rows.Err(); err != nil {
		respondError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"items": page[:min(len(page), benchmarkPageSize)], "hasMore": len(page) > benchmarkPageSize})
}

// exportBenchmarkSamples 用途 仅导出选中且已完成的脱敏副本，所有校验通过后再发送完整 ZIP。
// 参数 w 为归档响应，r 为用逗号分隔样本标识的管理员请求。
// 返回值 无，未就绪、超限或无法验证的样本不返回部分内容。
func (s *Service) exportBenchmarkSamples(w http.ResponseWriter, r *http.Request) {
	if !sampleAdmin(w, r) {
		return
	}
	ids := strings.Split(r.URL.Query().Get("ids"), ",")
	if len(ids) > benchmarkPageSize {
		respondError(w, ErrInvalid)
		return
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !validID(id) || seen[id] || strings.ToLower(id) != id {
			respondError(w, ErrInvalid)
			return
		}
		seen[id] = true
	}
	samples, err := s.exportableSamples(r, ids)
	if err != nil {
		respondError(w, err)
		return
	}
	var archive bytes.Buffer
	if err := benchmarksample.WriteZIP(&archive, samples); err != nil {
		httpx.Error(w, http.StatusConflict, "invalid_sample", "样本未通过脱敏校验，无法导出。")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="benchmark-samples.zip"`)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = archive.WriteTo(w)
}

// exportableSamples 用途 按选择顺序读取脱敏副本，统一限制单次导出的总大小。
// 参数 r 为管理员请求，ids 为已验证的唯一标识列表。
// 返回值 可导出的完整样本或查询、状态及大小错误。
func (s *Service) exportableSamples(r *http.Request, ids []string) ([]benchmarksample.Sample, error) {
	rows, err := s.db.Query(r.Context(), `SELECT status,form_copy,report_copy,direct_copy,expected_json
 FROM unnest($1::text[]) WITH ORDINALITY AS requested(key,ord)
 JOIN filing_benchmark_samples s ON s.id=requested.key::uuid ORDER BY ord`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var samples []benchmarksample.Sample
	total := 0
	for rows.Next() {
		var status string
		var sample benchmarksample.Sample
		if err := rows.Scan(&status, &sample.Form, &sample.Report, &sample.Direct, &sample.Expected); err != nil {
			return nil, err
		}
		if status != "ready" {
			return nil, ErrConflict
		}
		total += len(sample.Form) + len(sample.Report) + len(sample.Direct) + len(sample.Expected)
		if total > 32<<20 {
			return nil, ErrFileSize
		}
		samples = append(samples, sample)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(samples) != len(ids) {
		return nil, ErrNotFound
	}
	return samples, nil
}
