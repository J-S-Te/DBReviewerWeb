package precheck

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"

	"grade-business/internal/filingcontract"
)

// ReviewCorrections 用途 只把同案两个送审快照的有效原件交给受信审核服务，不复用普通预审授权。
// 参数 ctx 为限时任务，id 为原案，req 为两轮清单和退回事项，files 与 open 限定可读原件，
// 参数 authorized 仅允许本次复审使用脱敏文字，不允许发送图像。
// 返回值 已校验版本和来源的逐项结果，或服务、原件及回执错误。
func (s *Service) ReviewCorrections(ctx context.Context, id string, req filingcontract.CorrectionRequest,
	files []Material, open func(Material) (io.ReadCloser, error), authorized bool) (filingcontract.CorrectionReport, error) {
	var report filingcontract.CorrectionReport
	if s.reviewer == nil {
		return report, errReviewerUnavailable
	}
	profile, err := s.reviewer.inspect(ctx)
	if err != nil {
		return report, err
	}
	manifest := reviewerManifest{correction: &req, openCorrection: open, Attachments: reviewerFiles(files),
		AuthorizeText: authorized, Level: filingcontract.FilingLevel(s.filingLevel(ctx, id))}
	if s.unit != nil {
		unit, err := s.unit(ctx, id)
		if err != nil {
			return report, err
		}
		manifest.Unit = &unit
	}
	names := make(map[string]string, len(files))
	for _, f := range manifest.Attachments {
		names[f.ID] = f.Material.FileName
	}
	excluded := func(id string) bool { return names[id] == "" }
	req.BeforeIDs = slices.DeleteFunc(slices.Clone(req.BeforeIDs), excluded)
	req.AfterIDs = slices.DeleteFunc(slices.Clone(req.AfterIDs), excluded)
	if len(req.BeforeIDs) == 0 || len(req.AfterIDs) == 0 {
		return report, errReviewStream
	}
	resp, err := s.reviewer.send(ctx, "/v1/corrections", id, profile.Revision, manifest, nil)
	if err != nil {
		return report, err
	}
	defer resp.Body.Close()
	limited := &io.LimitedReader{R: resp.Body, N: 32 << 20}
	dec := json.NewDecoder(limited)
	if dec.Decode(&report) != nil || dec.Decode(new(any)) != io.EOF || limited.N == 0 ||
		!validCorrectionReport(report, req, names, authorized) {
		return filingcontract.CorrectionReport{}, errReviewStream
	}
	if len(manifest.Attachments) < len(files) {
		report.Warnings = append(report.Warnings, "存在不支持文字核对的附件，未纳入本次比对。")
	}
	return report, nil
}

// validCorrectionReport 用途 校验每条原文的送审轮次及包内来源，拒收越界、漏项和无依据的通过结论。
// 参数 report 为服务回执，req 为送审范围，names 为实际文件名，authorized 为单次文本授权。
// 返回值 所有来源、状态及调用信息与送审范围一致时为真。
func validCorrectionReport(report filingcontract.CorrectionReport, req filingcontract.CorrectionRequest,
	names map[string]string, authorized bool) bool {
	if report.Calls < 0 || report.Tokens < 0 || !slices.Contains([]string{"ai", "partial", "local"}, report.Mode) ||
		!authorized && (report.Mode != "local" || report.Calls != 0 || report.Tokens != 0) {
		return false
	}
	valid := func(q filingcontract.CorrectionQuote, ids []string) bool {
		name := names[q.AttachmentID]
		return name != "" && slices.Contains(ids, q.AttachmentID) && q.Location != "" &&
			(name == q.FileName || strings.HasPrefix(q.FileName, name+" / "))
	}
	for i, item := range report.Items {
		if !validCorrectionLink(report.Items, i) || item.Title == "" || item.Reason == "" || i < len(req.Requirements) && item.Source != "requirement" ||
			i >= len(req.Requirements) && item.Source != "issue" {
			return false
		}
		switch item.Status {
		case "unverified":
		case "introduced":
			if item.Source != "issue" || len(item.After) == 0 {
				return false
			}
		case "resolved", "partial", "unresolved":
			if len(item.Before) == 0 || len(item.After) == 0 {
				return false
			}
		default:
			return false
		}
		for _, q := range item.Before {
			if !valid(q, req.BeforeIDs) {
				return false
			}
		}
		for _, q := range item.After {
			if !valid(q, req.AfterIDs) {
				return false
			}
		}
	}
	for _, row := range report.Changes {
		if row.Kind != "field" && row.Kind != "paragraph" ||
			row.Before != nil && !valid(*row.Before, req.BeforeIDs) || row.After != nil && !valid(*row.After, req.AfterIDs) {
			return false
		}
		switch row.Change {
		case "added":
			if row.After == nil || row.Before != nil {
				return false
			}
		case "removed":
			if row.Before == nil || row.After != nil {
				return false
			}
		case "modified":
			if row.Before == nil || row.After == nil {
				return false
			}
		default:
			return false
		}
	}
	return len(report.Items) >= len(req.Requirements)
}

// validCorrectionLink 用途 验证待核类别及重复结论关联，禁止回环或用一处通过覆盖另一项。
// 参数 items 是未经筛选的回执，index 是当前下标。
// 返回值 无分类的旧回执可兼容，非法分类、越界或不一致的关联返回假。
func validCorrectionLink(items []filingcontract.CorrectionItem, index int) bool {
	item := items[index]
	switch item.ReviewKind {
	case "":
	case "missing_evidence", "ambiguous", "technical", "routine_manual", "external", "pending":
		if item.Status != "unverified" {
			return false
		}
	default:
		return false
	}
	if item.PriorPending && (item.Source != "issue" || item.Status == "introduced") {
		return false
	}
	if item.GroupedWith == 0 {
		return true
	}
	if item.GroupedWith < 1 || item.GroupedWith > index || item.Source != "issue" ||
		len(item.Before) == 0 || len(item.Before) != len(item.After) {
		return false
	}
	for i := range item.Before {
		if strings.TrimSpace(item.Before[i].Quote) == "" || strings.TrimSpace(item.After[i].Quote) == "" {
			return false
		}
	}
	main := items[item.GroupedWith-1]
	return main.GroupedWith == 0 && main.PriorPending == item.PriorPending &&
		main.Status == item.Status && main.Reason == item.Reason &&
		main.ReviewKind == item.ReviewKind && slices.Equal(main.Before, item.Before) &&
		slices.Equal(main.After, item.After)
}
