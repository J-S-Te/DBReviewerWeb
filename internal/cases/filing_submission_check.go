package cases

import (
	"context"
	"io"
	"strings"

	"grade-business/internal/access"
)

// FilingSubmissionDocument 仅在进程内传递原件，不对外暴露存储路径或登记摘要。
type FilingSubmissionDocument struct {
	ID, FileName string
	Content      []byte
}

type FilingSubmissionPair struct {
	SystemName, Level string
	Form, Report      FilingSubmissionDocument
}

// ReadFilingSubmissionPair 用途 读取当前运营者在可编辑原案中选定的两份有效附件。
// 参数 ctx 含已认证会话，id、version 为办件版本，formID 和 reportID 为两类当前附件。
// 返回值 校验过的原件和表单字段，越权或失效返回未找到，版本或办理状态变化返回冲突。
func (s *Service) ReadFilingSubmissionPair(ctx context.Context, id string, version int64, formID, reportID string) (FilingSubmissionPair, error) {
	actor, ok := access.Current(ctx)
	if !ok || actor.Role != access.Operator || !validID(actor.SubjectID) || strings.TrimSpace(actor.Subject) == "" {
		return FilingSubmissionPair{}, ErrNotFound
	}
	scoped := context.WithValue(ctx, operatorFilingScopeKey{}, actor.Subject)
	var pair FilingSubmissionPair
	var err error
	pair.Form, err = s.readSubmissionDocument(scoped, id, formID, "filing_form")
	if err != nil {
		return FilingSubmissionPair{}, err
	}
	pair.Report, err = s.readSubmissionDocument(scoped, id, reportID, "classification_report")
	if err != nil {
		return FilingSubmissionPair{}, err
	}
	// 在两份原件均已读完后校验版本，避免并发换件拼接出跨版本双件。
	detail, err := s.detail(scoped, filing, id)
	if err != nil {
		return FilingSubmissionPair{}, err
	}
	if detail.Version != version || !caseEditable(scoped, filing, detail.Status, detail.operatorOrigin) {
		return FilingSubmissionPair{}, ErrConflict
	}
	pair.SystemName, pair.Level = detail.SystemName, detail.Level
	return pair, nil
}

// readSubmissionDocument 用途 复用运营者附件范围及登记文件大小、摘要校验。
// 参数 ctx 为绑定可信单位的会话，id、attachmentID 和 kind 确定办件、附件与业务类别。
// 返回值 经核验的原件；类别不符、已被替换或内容不完整时不返回原文。
func (s *Service) readSubmissionDocument(ctx context.Context, id, attachmentID, kind string) (FilingSubmissionDocument, error) {
	item, err := s.readAttachment(ctx, filing, id, attachmentID, "")
	if err != nil {
		return FilingSubmissionDocument{}, err
	}
	if item.Kind != kind {
		return FilingSubmissionDocument{}, ErrNotFound
	}
	stream, err := openReviewFile(s.attachmentDir, item)
	if err != nil {
		return FilingSubmissionDocument{}, err
	}
	defer stream.Close()
	data, err := io.ReadAll(io.LimitReader(stream, maxDocumentSize+1))
	if err != nil {
		return FilingSubmissionDocument{}, err
	}
	if int64(len(data)) != item.Size {
		return FilingSubmissionDocument{}, ErrNotFound
	}
	return FilingSubmissionDocument{ID: item.ID, FileName: item.FileName, Content: data}, nil
}
