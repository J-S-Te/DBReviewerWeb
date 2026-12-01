package cases

import (
	"errors"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"

	"grade-business/internal/httpx"
)

const maxReportImportFiles = 50

// registerInstitutionReportImport 用途为接入机构测评报告的文件名预检及草稿上传。
// 参数 mux 为受机构权限网关保护的业务路由。
// 返回值 无。
func (s *Service) registerInstitutionReportImport(mux *http.ServeMux) {
	const path = "/api/v1/institution/reports"
	mux.HandleFunc("POST "+path+"/import-matches", withInstitution(s.matchReportImportsHTTP))
	mux.HandleFunc("POST "+path+"/import-drafts", withInstitution(s.createReportImportHTTP))
}

// matchReportImportsHTTP 用途为批量精准匹配或在指定单件上重新检索最新实施计划。
// 参数 w、r 为响应及名称和可选检索词，institution 为已验证机构范围。
// 返回值 与原文件顺序一致的定位结果，失败时返回业务错误。
func (s *Service) matchReportImportsHTTP(w http.ResponseWriter, r *http.Request, institution string) {
	var form struct {
		FileNames []string `json:"fileNames"`
		Query     string   `json:"query,omitempty"`
	}
	if httpx.Decode(w, r, &form) != nil || len(form.FileNames) == 0 || len(form.FileNames) > maxReportImportFiles ||
		(form.Query != "" && (len(form.FileNames) != 1 || !validText(form.Query, 200))) {
		respondError(w, ErrInvalid)
		return
	}
	items := make([]reportPlanMatch, len(form.FileNames))
	names := make([]reportFileIdentity, len(form.FileNames))
	valid := make([]reportFileIdentity, 0, len(form.FileNames))
	for i, file := range form.FileNames {
		identity, ok := reportFileNames(file)
		if !ok {
			items[i].State = "invalid_name"
			continue
		}
		names[i] = identity
		valid = append(valid, identity)
	}
	matches, err := s.batchReportPlans(r.Context(), institution, valid)
	if err != nil {
		respondError(w, err)
		return
	}
	for i, identity := range names {
		if items[i].State == "invalid_name" {
			continue
		}
		match, found := matches[identity]
		if !found || (form.Query != "" && !matchesImportQuery(form.Query, identity, match)) {
			match = reportPlanMatch{State: "unmatched"}
		}
		items[i] = match
	}
	respond(w, http.StatusOK, itemResponse[reportPlanMatch]{Items: items}, nil)
}

// matchesImportQuery 用途为按检索词收窄当前文件的最新精确匹配结果。
// 参数 query 为手工输入的词，identity 为文件名，match 为本机构匹配记录。
// 返回值 单位、系统、备案编号或实施记录标识命中时为真。
func matchesImportQuery(query string, identity reportFileIdentity, match reportPlanMatch) bool {
	value := strings.ToLower(strings.TrimSpace(query))
	return strings.Contains(strings.ToLower(identity.organization), value) ||
		strings.Contains(strings.ToLower(identity.system), value) ||
		strings.Contains(strings.ToLower(match.FilingNumber), value) || strings.Contains(match.ImplementationID, value)
}

// createReportImportHTTP 用途为独立上传单份报告并登记可继续编辑的草稿。
// 参数 w、r 为响应和限量表单，institution 为机构会话范围。
// 返回值 无，成功提供草稿回执或返回可逐行处理的错误。
func (s *Service) createReportImportHTTP(w http.ResponseWriter, r *http.Request, institution string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxDocumentSize+(64<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			respondError(w, ErrFileSize)
			return
		}
		respondError(w, ErrInvalid)
		return
	}
	defer r.MultipartForm.RemoveAll()
	part, selection, err := importUploadFields(r.MultipartForm)
	if err != nil {
		respondError(w, err)
		return
	}
	identity, ok := reportFileNames(part.Filename)
	if !ok {
		respondError(w, errReportImportName)
		return
	}
	if part.Size == 0 || part.Size > maxDocumentSize {
		respondError(w, ErrFileSize)
		return
	}
	result, err := s.stageReportImport(r, part, institution, selection, identity)
	respond(w, http.StatusCreated, result, err)
}

// importUploadFields 用途为拒绝重复、缺失及不受支持的上传字段。
// 参数 form 为受大小限制的已解析表单。
// 返回值 报告文件、请求及计划与人员的选择，或参数错误。
func importUploadFields(form *multipart.Form) (*multipart.FileHeader, reportImportSelection, error) {
	request, selected, file := form.Value["requestId"], form.Value["implementationId"], form.File["file"]
	people, hasPerson := form.Value["assessmentPersonId"]
	fieldCount := 2
	var person string
	if hasPerson {
		if len(people) != 1 || !validID(people[0]) {
			return nil, reportImportSelection{}, ErrInvalid
		}
		fieldCount++
		person = strings.ToLower(people[0])
	}
	if len(form.Value) != fieldCount || len(form.File) != 1 || len(request) != 1 ||
		len(selected) != 1 || len(file) != 1 || !validID(request[0]) || !validID(selected[0]) {
		return nil, reportImportSelection{}, ErrInvalid
	}
	return file[0], reportImportSelection{requestID: strings.ToLower(request[0]),
		implementationID: strings.ToLower(selected[0]), assessmentPersonID: person}, nil
}

// stageReportImport 用途为复用机构报告的内容校验及附件目录，失败时清理未入库文件。
// 参数 r、part 为导入请求及文件，institution、selection、identity 描述机构、关联选择及文件名。
// 返回值 草稿回执或校验、写入错误。
func (s *Service) stageReportImport(r *http.Request, part *multipart.FileHeader,
	institution string, selection reportImportSelection, identity reportFileIdentity,
) (mutation, error) {
	source, err := part.Open()
	if err != nil {
		return mutation{}, err
	}
	defer source.Close()
	h := endpoint{service: s, kind: report}
	file, err := h.stageCaseMaterial(attachmentRow{Attachment: Attachment{Kind: "report_file", FileName: part.Filename}}, source, true)
	if err != nil {
		return mutation{}, err
	}
	result, replayed, err := s.importReportDraft(r.Context(), institution, selection, identity, file)
	if err != nil || replayed {
		if cleanup := s.discardUnreferenced(r.Context(), file.fileKey); cleanup != nil {
			slog.Warn("未登记的导入报告暂待清理")
		}
	}
	return result, err
}
