package filingassistant

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"grade-business/internal/httpx"
)

const docxMediaType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

var (
	errReviewerNotConfigured = errors.New("reviewer extraction not configured")
	proposalSelectorRE       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
)

type importUpload struct {
	historySource    *historySource
	expectedRevision int64
	materialKind     string
	objectIndex      *int
	fileName         string
	fileDigest       [32]byte
	original         []byte
}

func sanitizeUploadFileName(raw string) (string, bool) {
	normalized := strings.ReplaceAll(raw, "\\", "/")
	name := filepath.Base(normalized)
	if name == "" || name == "." || name == ".." || len([]byte(name)) > 255 || !utf8.ValidString(name) || strings.ContainsAny(name, "\x00\r\n/\\") {
		return "", false
	}
	for _, char := range name {
		if unicode.IsControl(char) {
			return "", false
		}
	}
	if !strings.EqualFold(filepath.Ext(name), ".docx") {
		return "", false
	}
	return name, true
}

// readImportUpload 只接受 multipart 中一个 request JSON 和一件 DOCX original；临时文件在返回前清理。
func readImportUpload(w http.ResponseWriter, r *http.Request) (importUpload, error) {
	var upload importUpload
	mediaType, parameters, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" || parameters["boundary"] == "" || r.ContentLength > maxImportMultipartBytes {
		if r.ContentLength > maxImportMultipartBytes {
			return upload, errTooLarge
		}
		return upload, errInvalidInput
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImportMultipartBytes)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return upload, errTooLarge
		}
		return upload, errInvalidInput
	}
	defer r.MultipartForm.RemoveAll()
	if len(r.MultipartForm.Value) != 1 || len(r.MultipartForm.File) != 1 ||
		len(r.MultipartForm.Value["request"]) != 1 || len(r.MultipartForm.File["original"]) != 1 {
		return upload, errInvalidInput
	}
	rawRequest := r.MultipartForm.Value["request"][0]
	if len(rawRequest) == 0 || len(rawRequest) > maxImportRequestPartBytes {
		return upload, errInvalidInput
	}
	request, err := parseJSONObject([]byte(rawRequest))
	if err != nil || onlyKeys(request, "expectedRevision", "objectIndex", "materialKind") != nil {
		return upload, errInvalidInput
	}
	upload.expectedRevision, err = parseExpectedRevision(request)
	if err != nil {
		return upload, err
	}
	upload.objectIndex, err = parseOptionalObjectIndex(request)
	if err != nil {
		return upload, err
	}
	upload.materialKind, err = explicitString(request, "materialKind")
	if err != nil || !importMaterialKinds[upload.materialKind] {
		return upload, errInvalidInput
	}
	file := r.MultipartForm.File["original"][0]
	upload.fileName, _ = sanitizeUploadFileName(file.Filename)
	if upload.fileName == "" || file.Size <= 0 || file.Size > maxOriginalDocumentBytes {
		if file.Size > maxOriginalDocumentBytes {
			return upload, errTooLarge
		}
		return upload, errInvalidDocument
	}
	partType := file.Header.Get("Content-Type")
	if parsed, _, parseErr := mime.ParseMediaType(partType); parseErr == nil && parsed != "" && parsed != "application/octet-stream" && parsed != docxMediaType {
		return upload, errInvalidDocument
	}
	stream, err := file.Open()
	if err != nil {
		return upload, errInvalidDocument
	}
	original, readErr := io.ReadAll(io.LimitReader(stream, maxOriginalDocumentBytes+1))
	_ = stream.Close()
	if readErr != nil || len(original) == 0 {
		return upload, errInvalidDocument
	}
	if len(original) > maxOriginalDocumentBytes {
		return upload, errTooLarge
	}
	// DOCX 是 ZIP 容器；平台先核对真实容器头，完整结构和内容范围最终由审核端校验。
	if len(original) < 4 || original[0] != 'P' || original[1] != 'K' || original[2] != 3 || original[3] != 4 {
		return upload, errInvalidDocument
	}
	upload.original = original
	upload.fileDigest = sha256.Sum256(original)
	return upload, nil
}

// selectedObjectHintName 只取已保存当前对象的系统名称作为审核端线索；不可用时只发送不透明对象引用。
func selectedObjectHintName(content Content, objectIndex int) (string, error) {
	if objectIndex < 0 || objectIndex >= len(content.Objects) {
		return "", errInvalidInput
	}
	values, err := decodeLogicalMap(content.Objects[objectIndex].Values)
	if err != nil {
		return "", errInvalidDraftContent
	}
	name := trimJS(values["form_t2_01_system_name"])
	if name == "" || utf8.RuneCountInString(name) > 200 || hasControl(name, false) {
		return "", nil
	}
	return name, nil
}

// createImport 用途 读取受控原件，经审核端只读取证和助手纯内存映射后归档；失败不制造候选或修订。
func (s *Service) createImport(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "createImport", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "createImport", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "createImport", errNotFound)
		return
	}
	if s.reviewer == nil {
		s.writeError(w, "createImport", errReviewerNotConfigured)
		return
	}
	if s.assistant == nil {
		s.writeError(w, "createImport", errAssistantUnavailable)
		return
	}
	upload, err := readImportUpload(w, r)
	if err != nil {
		s.writeError(w, "createImport", err)
		return
	}
	detail, err := s.store.get(r.Context(), unitID, ownerID, taskID)
	if err != nil {
		s.writeError(w, "createImport", err)
		return
	}
	if upload.expectedRevision != detail.CurrentRevision {
		s.writeError(w, "createImport", &revisionConflict{CurrentRevision: detail.CurrentRevision, UpdatedAt: detail.UpdatedAt})
		return
	}
	content, err := decodeStoredContent(detail.Content)
	if err != nil {
		s.writeError(w, "createImport", errInvalidDraftContent)
		return
	}
	objectIndex := content.Selected
	if upload.objectIndex != nil {
		if *upload.objectIndex < 0 || *upload.objectIndex >= len(content.Objects) {
			s.writeError(w, "createImport", errInvalidInput)
			return
		}
		objectIndex = *upload.objectIndex
	}
	if err := s.store.checkImportQuota(r.Context(), unitID, ownerID, taskID, int64(len(upload.original))); err != nil {
		s.writeError(w, "createImport", err)
		return
	}
	cmd, err := s.prepareImportCommand(r.Context(), content, taskID, detail.CurrentRevision, detail.ResourceVersion, objectIndex, upload.materialKind, upload.fileName, upload.fileDigest, upload.original)
	if err != nil {
		s.writeError(w, "createImport", err)
		return
	}
	record, err := s.store.createImport(r.Context(), unitID, ownerID, cmd)
	if err != nil {
		s.writeError(w, "createImport-archive", err)
		return
	}
	httpx.JSON(w, http.StatusCreated, importResponse(record))
}

// prepareImportCommand 复用同步与异步作业的审核取证、严格提取校验、助手映射、提案响应解析与计数序列化；不写库。
func (s *Service) prepareImportCommand(ctx context.Context, content Content, taskID string, revision int64, resourceVersion string, objectIndex int, materialKind, fileName string, fileDigest [32]byte, original []byte) (createImportCommand, error) {
	if s.reviewer == nil {
		return createImportCommand{}, errReviewerNotConfigured
	}
	if s.assistant == nil {
		return createImportCommand{}, errAssistantUnavailable
	}
	objectName, err := selectedObjectHintName(content, objectIndex)
	if err != nil {
		return createImportCommand{}, err
	}
	objectRef := "object:" + strconv.Itoa(objectIndex)
	result, err := s.reviewer.extract(ctx, materialKind, fileName, original, objectRef, objectName)
	if err != nil {
		return createImportCommand{}, err
	}
	extraction, err := validateReviewerExtraction(result.Raw, materialKind, objectRef)
	if err != nil {
		return createImportCommand{}, errExtractionFailed
	}
	proposalRaw, err := s.assistant.runExtractionProposals(ctx, resourceVersion, result.Raw)
	if err != nil {
		return createImportCommand{}, err
	}
	proposal, err := parseProposalResponse(proposalRaw, resourceVersion, extraction.Status)
	if err != nil {
		return createImportCommand{}, err
	}
	countsJSON, err := json.Marshal(proposal.Counts)
	if err != nil {
		return createImportCommand{}, errAssistantProtocol
	}
	return createImportCommand{TaskID: taskID, Revision: revision, ObjectIndex: objectIndex, MaterialKind: materialKind, FileName: fileName, FileDigest: fileDigest, OriginalBytes: original, ExtractionStatus: extraction.Status, ReviewerRevision: result.ReviewerRevision, ResourceVersion: resourceVersion, GuideVersion: proposal.GuideVersion, MappingVersion: proposal.MappingVersion, Extraction: result.Raw, Proposal: proposalRaw, Counts: countsJSON}, nil
}

type importHistoryPage struct {
	Items      []importSummary `json:"items"`
	NextCursor string          `json:"nextCursor,omitempty"`
}

// listImportHistory 用途 跨设备发现当前任务同账号同单位的归档导入摘要；不返回完整提取、候选或原件。
func (s *Service) listImportHistory(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "listImports", err)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "listImports", errNotFound)
		return
	}
	limit, after, filter, err := parseImportListQuery(r.URL.RawQuery)
	if err != nil {
		s.writeError(w, "listImports", err)
		return
	}
	items, next, err := s.store.listImports(r.Context(), unitID, ownerID, taskID, limit, after, filter)
	if err != nil {
		s.writeError(w, "listImports", err)
		return
	}
	if items == nil {
		items = []importSummary{}
	}
	page := importHistoryPage{Items: items}
	if next != nil {
		page.NextCursor = encodeImportListCursor(*next, filter)
	}
	httpx.JSON(w, http.StatusOK, page)
}

func pathImportID(r *http.Request) (string, bool) {
	id := r.PathValue("importId")
	if !uuidRE.MatchString(id) {
		return "", false
	}
	return strings.ToLower(id), true
}

func (s *Service) getImport(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "getImport", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "getImport", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "getImport", errNotFound)
		return
	}
	importID, ok := pathImportID(r)
	if !ok {
		s.writeError(w, "getImport", errNotFound)
		return
	}
	record, err := s.store.getImport(r.Context(), unitID, ownerID, taskID, importID)
	if err != nil {
		s.writeError(w, "getImport", err)
		return
	}
	httpx.JSON(w, http.StatusOK, importResponse(record))
}

// getImportOriginal 用途 逐次鉴权后下载同一任务导入的原始 DOCX；响应不携带内部路径、令牌或审核信息。
func (s *Service) getImportOriginal(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "getImportOriginal", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "getImportOriginal", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "getImportOriginal", errNotFound)
		return
	}
	importID, ok := pathImportID(r)
	if !ok {
		s.writeError(w, "getImportOriginal", errNotFound)
		return
	}
	original, err := s.store.getImportOriginal(r.Context(), unitID, ownerID, taskID, importID)
	if err != nil {
		s.writeError(w, "getImportOriginal", err)
		return
	}
	digest := sha256.Sum256(original.Data)
	if digestHex(digest[:]) != original.FileDigest {
		s.writeError(w, "getImportOriginal", errors.New("stored original digest mismatch"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", docxMediaType)
	w.Header().Set("Content-Disposition", `attachment; filename="original.docx"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(original.Data)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(original.Data); err != nil {
		slog.Warn("填报原件下载响应中断")
	}
}

func parseImportSelections(body map[string]any) ([]importSelection, error) {
	raw, exists := body["selections"]
	if !exists {
		return nil, errInvalidInput
	}
	entries, ok := raw.([]any)
	if !ok || len(entries) == 0 || len(entries) > 1024 {
		return nil, errInvalidInput
	}
	seen := make(map[string]bool, len(entries))
	selections := make([]importSelection, 0, len(entries))
	for _, entry := range entries {
		item, ok := entry.(map[string]any)
		if !ok || onlyKeys(item, "proposalId", "sheetIndex") != nil {
			return nil, errInvalidInput
		}
		proposalID, err := explicitString(item, "proposalId")
		if err != nil || !proposalSelectorRE.MatchString(proposalID) || seen[proposalID] {
			return nil, errInvalidInput
		}
		seen[proposalID] = true
		selection := importSelection{ProposalID: proposalID}
		if rawSheet, present := item["sheetIndex"]; present {
			parsed, err := jsonInteger(rawSheet)
			if err != nil || parsed < 0 || parsed > 1_000_000 {
				return nil, errInvalidInput
			}
			sheetIndex := int(parsed)
			selection.SheetIndex = &sheetIndex
		}
		selections = append(selections, selection)
	}
	return selections, nil
}

func (s *Service) applyImport(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "applyImport", err)
		return
	}
	if s.reviewer == nil {
		s.writeError(w, "applyImport", errReviewerNotConfigured)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "applyImport", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "applyImport", errNotFound)
		return
	}
	importID, ok := pathImportID(r)
	if !ok {
		s.writeError(w, "applyImport", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "applyImport", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "operationId", "selections") != nil {
		s.writeError(w, "applyImport", errInvalidInput)
		return
	}
	expectedRevision, err := parseExpectedRevision(body)
	if err != nil {
		s.writeError(w, "applyImport", err)
		return
	}
	operationRaw, err := explicitString(body, "operationId")
	if err != nil {
		s.writeError(w, "applyImport", err)
		return
	}
	operationID, err := normalizeOperationID(operationRaw)
	if err != nil {
		s.writeError(w, "applyImport", err)
		return
	}
	selections, err := parseImportSelections(body)
	if err != nil {
		s.writeError(w, "applyImport", err)
		return
	}
	digest, err := importRequestDigest(actionExtractionApply, taskID, importID, expectedRevision, selections)
	if err != nil {
		s.writeError(w, "applyImport", err)
		return
	}
	receipt, err := s.store.applyImport(r.Context(), unitID, ownerID, importApplyCommand{TaskID: taskID, ImportID: importID,
		ExpectedRevision: expectedRevision, OperationID: operationID, RequestDigest: digest, Selections: selections})
	if err != nil {
		s.writeError(w, "applyImport", err)
		return
	}
	httpx.JSON(w, http.StatusOK, receipt)
}

func (s *Service) undoImport(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "undoImport", err)
		return
	}
	if s.reviewer == nil {
		s.writeError(w, "undoImport", errReviewerNotConfigured)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "undoImport", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "undoImport", errNotFound)
		return
	}
	importID, ok := pathImportID(r)
	if !ok {
		s.writeError(w, "undoImport", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "undoImport", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "operationId", "importId") != nil {
		s.writeError(w, "undoImport", errInvalidInput)
		return
	}
	expectedRevision, err := parseExpectedRevision(body)
	if err != nil {
		s.writeError(w, "undoImport", err)
		return
	}
	operationRaw, err := explicitString(body, "operationId")
	if err != nil {
		s.writeError(w, "undoImport", err)
		return
	}
	operationID, err := normalizeOperationID(operationRaw)
	if err != nil {
		s.writeError(w, "undoImport", err)
		return
	}
	if rawImportID, present := body["importId"]; present {
		text, ok := rawImportID.(string)
		if !ok || !uuidRE.MatchString(text) || strings.ToLower(text) != importID {
			s.writeError(w, "undoImport", errInvalidInput)
			return
		}
	}
	digest, err := importRequestDigest(actionExtractionUndo, taskID, importID, expectedRevision, nil)
	if err != nil {
		s.writeError(w, "undoImport", err)
		return
	}
	receipt, err := s.store.undoImport(r.Context(), unitID, ownerID, importUndoCommand{TaskID: taskID, ImportID: importID,
		ExpectedRevision: expectedRevision, OperationID: operationID, RequestDigest: digest})
	if err != nil {
		s.writeError(w, "undoImport", err)
		return
	}
	httpx.JSON(w, http.StatusOK, receipt)
}
