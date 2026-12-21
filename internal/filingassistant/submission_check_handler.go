package filingassistant

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"grade-business/internal/cases"
	"grade-business/internal/httpx"
)

type submissionPairReader func(context.Context, string, int64, string, string) (cases.FilingSubmissionPair, error)

type submissionCheckRequest struct {
	taskID, handoffID, filingID string
	version                     int64
	pair                        cases.FilingSubmissionPair
}

// checkSubmission 用途 仅按运营者主动请求比对双件，不提交、不存档、不调用模型。
// 参数 w 为响应，r 携带可信会话和选中原件或已上传附件标识。
// 返回值 无，成功时返回按材料分列的摘要和有限原文；失败时返回业务错误。
func (s *Service) checkSubmission(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	owner, unit, subject, err := s.formalOperator(r.Context())
	if err == nil && strings.TrimSpace(subject) == "" {
		err = errForbidden
	}
	if err != nil {
		s.writeError(w, "checkSubmission", err)
		return
	}
	input, err := s.readSubmissionCheck(w, r)
	if err == nil {
		var result submissionCheck
		result, err = s.compareSubmission(r.Context(), unit, owner, subject, input)
		if err == nil {
			httpx.JSON(w, http.StatusOK, result)
			return
		}
	}
	switch {
	case errors.Is(err, cases.ErrConflict):
		httpx.Error(w, http.StatusConflict, "submission_changed", "关联对象、任务、导出或办件已变化，请刷新并核对最新材料。")
	case errors.Is(err, cases.ErrNotFound), errors.Is(err, errNotFound):
		httpx.Error(w, http.StatusNotFound, "not_found", "无法确定当前账号的唯一导出来源或有效双件。")
	default:
		s.writeError(w, "checkSubmission", err)
	}
}

// readSubmissionCheck 用途 仅接受两份本机文件或一对已上传附件标识，不接受客户端归属及摘要。
// 参数 w 用于请求限长，r 为当前核验请求。
// 返回值 唯一来源的有效原件，或输入、大小、权限及原件失效错误。
func (s *Service) readSubmissionCheck(w http.ResponseWriter, r *http.Request) (submissionCheckRequest, error) {
	var input submissionCheckRequest
	if r.URL.RawQuery != "" {
		return input, errInvalidInput
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2*maxOriginalDocumentBytes+(64<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			return input, errTooLarge
		}
		return input, errInvalidInput
	}
	form := r.MultipartForm
	defer form.RemoveAll()
	for key, values := range form.Value {
		if len(values) != 1 || (key != "expectedVersion" && !uuidRE.MatchString(values[0])) {
			return input, errInvalidInput
		}
	}
	fields := 0
	if form.Value["taskId"] != nil || form.Value["handoffId"] != nil {
		input.taskID = strings.ToLower(r.PostForm.Get("taskId"))
		input.handoffID = strings.ToLower(r.PostForm.Get("handoffId"))
		if input.taskID == "" || input.handoffID == "" {
			return input, errInvalidInput
		}
		fields = 2
	}
	if form.Value["filingId"] != nil {
		return s.readUploadedPair(r, input, fields)
	}
	if fields != 2 || len(form.Value) != fields || len(form.File) != 2 ||
		len(form.File["filingForm"]) != 1 || len(form.File["classificationReport"]) != 1 {
		return input, errInvalidInput
	}
	var err error
	input.pair.Form, err = readSelectedDocument(form.File["filingForm"][0])
	if err != nil {
		return input, err
	}
	input.pair.Report, err = readSelectedDocument(form.File["classificationReport"][0])
	return input, err
}

// readUploadedPair 用途 通过已装配的正式附件服务核对办件版本与附件身份。
// 参数 r 含已解析表单，input 为可选清单引用，fields 为清单占用字段数。
// 返回值 当前办件双件，或字段、版本及归属错误。
func (s *Service) readUploadedPair(r *http.Request, input submissionCheckRequest,
	fields int,
) (submissionCheckRequest, error) {
	form := r.PostForm
	input.filingID = strings.ToLower(form.Get("filingId"))
	version, err := strconv.ParseInt(form.Get("expectedVersion"), 10, 64)
	formID := strings.ToLower(form.Get("filingFormId"))
	reportID := strings.ToLower(form.Get("classificationReportId"))
	if len(form) != fields+4 || len(r.MultipartForm.File) != 0 || err != nil || version < 1 ||
		formID == "" || reportID == "" || formID == reportID {
		return input, errInvalidInput
	}
	if s.readSubmissionPair == nil {
		return input, errNotFound
	}
	input.version = version
	input.pair, err = s.readSubmissionPair(r.Context(), input.filingID, version, formID, reportID)
	return input, err
}

// readSelectedDocument 用途 限量读取直接选中的材料，非 DOCX 仅核验摘要。
// 参数 file 是单个材料槽的文件头。
// 返回值 原始字节与文件名，不合规或内容读取不完整返回错误。
func readSelectedDocument(file *multipart.FileHeader) (cases.FilingSubmissionDocument, error) {
	var doc cases.FilingSubmissionDocument
	if file.Size > maxOriginalDocumentBytes {
		return doc, errTooLarge
	}
	if file.Size <= 0 || len(file.Filename) > 255 || hasControl(file.Filename, false) {
		return doc, errInvalidInput
	}
	switch strings.ToLower(filepath.Ext(file.Filename)) {
	case ".docx", ".doc", ".pdf":
	default:
		return doc, errInvalidInput
	}
	stream, err := file.Open()
	if err != nil {
		return doc, err
	}
	defer stream.Close()
	data, err := io.ReadAll(io.LimitReader(stream, maxOriginalDocumentBytes+1))
	if err != nil || int64(len(data)) != file.Size {
		return doc, errInvalidInput
	}
	return cases.FilingSubmissionDocument{FileName: file.Filename, Content: data}, nil
}

// compareSubmission 用途 以本次清单或唯一原案关联确定对象，按类核对实际文件与最后导出。
// 参数 ctx 为请求，unit、owner、subject 为可信单位、账号与名称，input 含当前文件和引用。
// 返回值 本次核验投影；版本、绑定、归档任何一项失效时不沿用旧结果。
func (s *Service) compareSubmission(ctx context.Context, unit, owner, subject string,
	input submissionCheckRequest,
) (submissionCheck, error) {
	var empty submissionCheck
	target, err := s.submissionTarget(ctx, unit, owner, input)
	if err != nil {
		return empty, err
	}
	task, err := s.store.get(ctx, unit, owner, target.TaskID)
	if err != nil {
		return empty, err
	}
	stale := target.Revision != 0 && (target.Revision != task.CurrentRevision ||
		target.ResourceVersion != task.ResourceVersion)
	if task.Status != "active" || stale {
		return empty, cases.ErrConflict
	}
	content, err := decodeStoredContent(task.Content)
	if err != nil {
		return empty, errInvalidDraftContent
	}
	name, err := selectedObjectHintName(content, target.ObjectIndex)
	if err != nil || name == "" || input.filingID != "" && input.pair.SystemName != name {
		return empty, cases.ErrConflict
	}
	if target.ID != "" && input.filingID != "" &&
		!matchesHandoff(target.Manifest, input.pair.SystemName, input.pair.Level) {
		return empty, cases.ErrConflict
	}
	level := deriveHandoffLevel(content.Objects[target.ObjectIndex].Values)
	latest, err := s.store.latestExport(ctx, unit, owner, handoffCreateCommand{TaskID: task.ID, Revision: task.CurrentRevision,
		ObjectIndex: target.ObjectIndex, ResourceVersion: task.ResourceVersion})
	if err != nil {
		return empty, err
	}
	if target.ID != "" && (latest.ID != target.ExportCheckID || latest.ResultDigest != target.Manifest.Export.ResultDigest) {
		return empty, cases.ErrConflict
	}
	archive, err := s.store.getExportArchive(ctx, unit, owner, task.ID, latest.ID)
	if err != nil {
		return empty, err
	}
	form, report, err := unpackExportPair(bytes.NewReader(archive.Archive), archive.ArchiveSize)
	if err != nil {
		return empty, errExportArchiveUnavailable
	}
	if unitName := trimJS(content.Shared["form_cover_unit_name"]); unitName != "" {
		subject = unitName
	}
	clues := []fieldClue{{"系统名称", name}, {"单位名称", subject}, {"保护等级", level}}
	return checkSubmissionPair(input, archive, form, report, clues), nil
}

// submissionTarget 用途 显式清单须与已有关联相容，缺少清单时仅允许原办件唯一反查。
// 参数 ctx 为请求，unit 和 owner 限定任务归属，input 包含清单或已有原案标识。
// 返回值 冻结清单或只含关联对象的来源，越权、多义或错绑时返回错误。
func (s *Service) submissionTarget(ctx context.Context, unit, owner string,
	input submissionCheckRequest,
) (storedHandoff, error) {
	if input.taskID == "" {
		link, err := s.store.submissionLink(ctx, unit, owner, input.filingID)
		return storedHandoff{TaskID: link.TaskID, ObjectIndex: link.ObjectIndex}, err
	}
	target, err := s.store.getHandoff(ctx, unit, owner, input.taskID, input.handoffID)
	if err != nil {
		return storedHandoff{}, err
	}
	links, err := s.store.listFormalLinks(ctx, unit, owner, input.taskID)
	if err != nil {
		return storedHandoff{}, err
	}
	for _, link := range links {
		if link.ObjectIndex == target.ObjectIndex && link.FilingID != input.filingID {
			return storedHandoff{}, cases.ErrConflict
		}
	}
	return target, nil
}
