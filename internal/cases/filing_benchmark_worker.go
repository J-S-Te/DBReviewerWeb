package cases

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/benchmarksample"
	"grade-business/internal/filingpolicy"
)

type benchmarkTask struct {
	id, filing, job string
	revision        int64
	attempt         int
	evidence        []string
	assertion       benchmarksample.Assertion
}

// RunBenchmarkSamples 用途 单并发处理持久化脱敏队列，进程中断后按租约恢复。
// 参数 ctx 控制工作进程的生命周期。
// 返回值 无，失败任务保留安全状态供管理员查看。
func (s *Service) RunBenchmarkSamples(ctx context.Context) {
	for ctx.Err() == nil {
		err := s.processBenchmarkSample(ctx)
		if err == nil {
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			slog.Warn("纠偏样本暂未生成，队列将在租约到期后恢复")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

// processBenchmarkSample 用途 原子领取一个任务，在事务外转换材料，限次重试并隔离过期写入。
// 参数 ctx 为队列上下文。
// 返回值 队列为空、数据库或生命周期错误，处理完成时为空。
func (s *Service) processBenchmarkSample(ctx context.Context) error {
	var t benchmarkTask
	a := &t.assertion
	err := s.db.QueryRow(ctx, `UPDATE filing_benchmark_samples SET status='processing',
 attempts=attempts+1, available_at=clock_timestamp()+interval '3 minutes'
 WHERE id=(SELECT id FROM filing_benchmark_samples WHERE status IN ('pending','processing')
 AND available_at<=clock_timestamp() ORDER BY available_at,id LIMIT 1 FOR UPDATE SKIP LOCKED)
 RETURNING id,filing_id,job_id,material_revision,attempts,evidence_ids,category,rule_id,check_key,severity,requires_model,quality`).
		Scan(&t.id, &t.filing, &t.job, &t.revision, &t.attempt, &t.evidence, &a.Kind, &a.RuleID, &a.CheckKey, &a.Severity, &a.RequiresModel, &a.Quality)
	if err != nil {
		return err
	}
	var sample benchmarksample.Sample
	status := "failed"
	if t.attempt <= 3 {
		taskCtx, cancel := context.WithTimeout(access.InternalTaskContext(ctx), 2*time.Minute)
		defer cancel()
		sample, err = s.redactedBatch(taskCtx, t)
		if err == nil {
			status = "ready"
		} else {
			sample = benchmarksample.Sample{}
			if t.attempt < 3 && !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrNotFound) {
				status = "pending"
			}
		}
	}
	_, err = s.db.Exec(ctx, `UPDATE filing_benchmark_samples SET status=$3,form_copy=$4,
 report_copy=$5,expected_json=$6,direct_copy=$7,available_at=clock_timestamp()+attempts*interval '15 seconds'
 WHERE id=$1 AND attempts=$2 AND status='processing'`, t.id, t.attempt, status, sample.Form, sample.Report, sample.Expected, sample.Direct)
	return err
}

// redactedBatch 用途 从同一冻结批次获取经归属、版本、摘要校验的原件，不混用当前其他批次。
// 参数 ctx 限制本地读取和脱敏时长，t 为已领取的任务。
// 返回值 可供导出的脱敏样本，或材料无法确定及处理错误。
func (s *Service) redactedBatch(ctx context.Context, t benchmarkTask) (benchmarksample.Sample, error) {
	var empty benchmarksample.Sample
	var materials []filingpolicy.Material
	err := s.db.QueryRow(ctx, `SELECT materials FROM filing_prechecks WHERE filing_id=$1 AND id=$2 AND revision=$3
 UNION ALL SELECT materials FROM filing_precheck_history WHERE filing_id=$1 AND id=$2 AND revision=$3`,
		t.filing, t.job, t.revision).Scan(&materials)
	if err != nil {
		return empty, err
	}
	var single []filingpolicy.Material
	pair := false
	for _, item := range materials {
		switch item.Kind {
		case filingpolicy.PackageKind, filingpolicy.DirectDocumentKind:
			single = append(single, item)
		case materialKindForm, materialKindReport:
			pair = true
		}
	}
	if len(single) > 0 {
		if pair || len(single) != 1 {
			return empty, ErrInvalid
		}
		if single[0].Kind == filingpolicy.PackageKind {
			return s.benchmarkArchive(ctx, t, single[0])
		}
		doc, err := s.benchmarkDocument(ctx, t, single, filingpolicy.DirectDocumentKind)
		if err != nil {
			return empty, err
		}
		return benchmarksample.BuildDirect(ctx, doc, t.assertion)
	}
	form, err := s.benchmarkDocument(ctx, t, materials, materialKindForm)
	if err != nil {
		return empty, err
	}
	report, err := s.benchmarkDocument(ctx, t, materials, materialKindReport)
	if err != nil {
		return empty, err
	}
	return benchmarksample.Build(ctx, form, report, t.assertion)
}

// benchmarkArchive 用途 在校验过摘要的归档上读取两份主件，不提取额外内容。
// 参数 ctx 为转换上下文，t 为任务，m 为已确定来自本批的单个压缩包。
// 返回值 双件样本或归属及读取错误。
func (s *Service) benchmarkArchive(ctx context.Context, t benchmarkTask, m filingpolicy.Material) (benchmarksample.Sample, error) {
	var empty benchmarksample.Sample
	stream, err := s.OpenReviewAttachment(ctx, t.filing, m)
	if err != nil {
		return empty, err
	}
	defer stream.Close()
	file, ok := stream.(interface {
		io.ReaderAt
		io.Seeker
	})
	if !ok {
		return empty, ErrInvalid
	}
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return empty, err
	}
	docs, err := benchmarkPackage(file, size)
	if err != nil {
		return empty, err
	}
	return benchmarksample.Build(ctx, docs[0], docs[1], t.assertion)
}

// benchmarkPackage 用途 复用上传时的 ZIP 路径、目录、重复和解压上限校验。
// 参数 source 为受控归档，size 为实际文件大小。
// 返回值 按表单、报告顺序的文档或归档错误。
func benchmarkPackage(source io.ReaderAt, size int64) ([2]benchmarksample.Document, error) {
	var docs [2]benchmarksample.Document
	archive, err := zip.NewReader(source, size)
	if err != nil {
		return docs, ErrInvalid
	}
	members, err := filingPackageMembers(archive, maxPackageSize)
	if err != nil {
		return docs, ErrInvalid
	}
	files, err := requiredFilingPackageFiles(members)
	if err != nil {
		return docs, ErrInvalid
	}
	for i, kind := range []string{filingPackageForm, filingPackageReport} {
		file := files[kind]
		if file == nil || file.UncompressedSize64 == 0 || file.UncompressedSize64 > maxDocumentSize {
			return docs, ErrInvalid
		}
		var data bytes.Buffer
		if err = readFilingPackageMember(file, &data); err != nil {
			return docs, ErrInvalid
		}
		docs[i] = benchmarksample.Document{Name: file.Name, Data: data.Bytes()}
	}
	return docs, nil
}

// benchmarkDocument 用途 同类原件多份时要求证据唯一命中，无法确定归属时停止，避免串案。
// 参数 ctx 为执行上下文，t 为已领取任务，materials 为冻结附件列表，kind 为原件类型。
// 返回值 经校验的内存文档或读取错误。
func (s *Service) benchmarkDocument(ctx context.Context, t benchmarkTask, materials []filingpolicy.Material, kind string) (benchmarksample.Document, error) {
	var doc benchmarksample.Document
	var all, linked []filingpolicy.Material
	for _, m := range materials {
		if m.Kind != kind {
			continue
		}
		all = append(all, m)
		if slices.Contains(t.evidence, m.ID) {
			linked = append(linked, m)
		}
	}
	if len(all) > 1 {
		all = linked
	}
	if len(all) != 1 {
		return doc, ErrInvalid
	}
	src, err := s.OpenReviewAttachment(ctx, t.filing, all[0])
	if err != nil {
		return doc, err
	}
	defer src.Close()
	doc.Name = all[0].FileName
	doc.Data, err = io.ReadAll(io.LimitReader(src, maxDocumentSize+1))
	if len(doc.Data) > maxDocumentSize {
		return benchmarksample.Document{}, ErrFileSize
	}
	return doc, err
}
