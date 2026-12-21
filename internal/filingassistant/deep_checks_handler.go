package filingassistant

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"grade-business/internal/httpx"
)

const (
	deepFormDOCXName     = "1_网络安全等级保护备案表.docx"
	deepReportDOCXName   = "2_信息系统安全等级保护定级报告.docx"
	deepLegacyDOCName    = "1_网络安全等级保护备案表.doc"
	deepFormAttachment   = "deep-filing-form"
	deepReportAttachment = "deep-classification-report"
)

func readDeepDOCX(entry *zip.File) ([]byte, error) {
	if entry.UncompressedSize64 == 0 || entry.UncompressedSize64 > maxOriginalDocumentBytes {
		return nil, errAssistantProtocol
	}
	reader, err := entry.Open()
	if err != nil {
		return nil, errAssistantProtocol
	}
	data, readErr := io.ReadAll(io.LimitReader(reader, maxOriginalDocumentBytes+1))
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil || len(data) == 0 || len(data) > maxOriginalDocumentBytes || uint64(len(data)) != entry.UncompressedSize64 {
		return nil, errAssistantProtocol
	}
	// 只核对导出 DOCX 的必要 OPC 容器成员，不提取或持久化正文。
	inner, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errAssistantProtocol
	}
	hasTypes, hasDocument := false, false
	for _, part := range inner.File {
		switch part.Name {
		case "[Content_Types].xml":
			hasTypes = true
		case "word/document.xml":
			hasDocument = true
		}
	}
	if !hasTypes || !hasDocument {
		return nil, errAssistantProtocol
	}
	return data, nil
}

// unpackDeepAuditDocuments 用途 提取自查时刚生成的双件。
// 参数 artifact 为平台校验通过的临时导出。
// 返回值 备案表、报告或导出协议错误。
func unpackDeepAuditDocuments(artifact *exportArtifact) ([]byte, []byte, error) {
	if artifact == nil || artifact.file == nil {
		return nil, nil, errAssistantProtocol
	}
	return unpackExportPair(artifact.file, artifact.size)
}

// unpackExportPair 用途 共用导出件白名单、唯一性与解压上限，忽略可选旧 DOC。
// 参数 source、size 为临时或已解密的归档及真实长度。
// 返回值 两份 DOCX 原始字节，非法归档返回协议错误。
func unpackExportPair(source io.ReaderAt, size int64) ([]byte, []byte, error) {
	archive, err := zip.NewReader(source, size)
	if err != nil {
		return nil, nil, errAssistantProtocol
	}
	var form, report []byte
	seenLegacy := false
	for _, entry := range archive.File {
		switch entry.Name {
		case deepFormDOCXName:
			if form != nil {
				return nil, nil, errAssistantProtocol
			}
			form, err = readDeepDOCX(entry)
		case deepReportDOCXName:
			if report != nil {
				return nil, nil, errAssistantProtocol
			}
			report, err = readDeepDOCX(entry)
		case deepLegacyDOCName:
			if seenLegacy {
				return nil, nil, errAssistantProtocol
			}
			seenLegacy = true
		default:
			return nil, nil, errAssistantProtocol
		}
		if err != nil {
			return nil, nil, err
		}
	}
	if len(form) == 0 || len(report) == 0 {
		return nil, nil, errAssistantProtocol
	}
	return form, report, nil
}

// deepCheck 只读生成当前对象双件并调用一次无模型综合自查，归档公开投影；不保存草稿修订或正式审核记录。
func (s *Service) deepCheck(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "deepCheck", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "deepCheck", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "deepCheck", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "deepCheck", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "objectIndex") != nil {
		s.writeError(w, "deepCheck", errInvalidInput)
		return
	}
	expectedRevision, err := parseExpectedRevision(body)
	if err != nil {
		s.writeError(w, "deepCheck", err)
		return
	}
	requestedIndex, err := parseOptionalObjectIndex(body)
	if err != nil {
		s.writeError(w, "deepCheck", err)
		return
	}
	detail, _, _, pages, objectIndex, err := s.resolveGeneration(r.Context(), unitID, ownerID, taskID, expectedRevision, requestedIndex)
	if err != nil {
		s.writeError(w, "deepCheck", err)
		return
	}
	deepReviewer := s.deepReviewer
	if deepReviewer == nil {
		if configured, ok := s.reviewer.(deepReviewerGateway); ok {
			deepReviewer = configured
		}
	}
	if deepReviewer == nil {
		s.writeError(w, "deepCheck", errDeepReviewerUnavailable)
		return
	}
	if err := s.store.checkDeepCheckQuota(r.Context(), unitID, ownerID, taskID); err != nil {
		s.writeError(w, "deepCheck", err)
		return
	}
	operationCtx, cancel := context.WithTimeout(r.Context(), deepCheckOperationTimeout)
	defer cancel()
	record, err := s.buildDeepCheckRecord(operationCtx, detail, pages, objectIndex, deepReviewer)
	if err != nil {
		s.writeError(w, "deepCheck", err)
		return
	}
	persistCtx, cancelPersist := persistContext(r.Context())
	defer cancelPersist()
	stored, err := s.store.createDeepCheck(persistCtx, unitID, ownerID, record)
	if err != nil {
		s.writeError(w, "deepCheck-archive", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusCreated, deepCheckViewFromStored(stored))
}

// buildDeepCheckRecord 复用同一固定修订双件生成/无模型comprehensive审核/公开投影逻辑；仅返回待归档记录，不写库。
func (s *Service) buildDeepCheckRecord(ctx context.Context, detail TaskDetail, pages []numberedPage, objectIndex int, deepReviewer deepReviewerGateway) (storedDeepCheck, error) {
	if s.assistant == nil || deepReviewer == nil {
		return storedDeepCheck{}, errAssistantUnavailable
	}
	generated, err := packet(pages, nil, true)
	if err != nil {
		return storedDeepCheck{}, errInvalidDraftContent
	}
	wire, err := generated.exportBody()
	if err != nil {
		return storedDeepCheck{}, errInvalidDraftContent
	}
	archive, err := s.assistant.runExport(ctx, detail.ResourceVersion, wire)
	if err != nil {
		return storedDeepCheck{}, err
	}
	if archive == nil {
		return storedDeepCheck{}, errAssistantProtocol
	}
	defer archive.Close()
	form, report, err := unpackDeepAuditDocuments(archive)
	if err != nil {
		return storedDeepCheck{}, err
	}
	manifest := deepAuditManifest{ReviewProfile: deepReviewProfile, Level: 0, AuthorizeText: false, AuthorizeImages: false, Attachments: []deepAuditAttachment{{ID: deepFormAttachment, Kind: "filing_form"}, {ID: deepReportAttachment, Kind: "classification_report"}}}
	attachments := []deepAuditAttachment{{ID: deepFormAttachment, Kind: "filing_form", FileName: deepFormDOCXName, Data: form}, {ID: deepReportAttachment, Kind: "classification_report", FileName: deepReportDOCXName, Data: report}}
	result, err := deepReviewer.auditComprehensive(ctx, manifest, attachments)
	if err != nil {
		return storedDeepCheck{}, err
	}
	canonical, err := json.Marshal(result)
	if err != nil || len(canonical) > deepMaxStoredResultBytes {
		return storedDeepCheck{}, errDeepAuditProtocol
	}
	return storedDeepCheck{TaskID: detail.ID, Revision: detail.CurrentRevision, ObjectIndex: objectIndex, ResourceVersion: detail.ResourceVersion, InputDigest: deepInputDigest(wire, form, report), ResultDigest: digestBytes(canonical), Result: result}, nil
}

// listDeepCheckHistory 只读返回当前归属任务已归档的深度检查摘要；不解密、不返回结论/问题/证据正文，也不因任务前进隐藏旧修订结果。
func (s *Service) listDeepCheckHistory(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "listDeepChecks", err)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "listDeepChecks", errNotFound)
		return
	}
	limit, after, err := parseListQuery(r.URL.RawQuery)
	if err != nil {
		s.writeError(w, "listDeepChecks", err)
		return
	}
	items, next, err := s.store.listDeepChecks(r.Context(), unitID, ownerID, taskID, limit, after)
	if err != nil {
		s.writeError(w, "listDeepChecks", err)
		return
	}
	if items == nil {
		items = []deepCheckSummary{}
	}
	page := deepCheckHistoryPage{Items: items}
	if next != nil {
		page.NextCursor = encodeCursor(*next)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, page)
}

// getDeepCheck 只按当前归属返回当时的不可变检查投影；任务后续前进不使归档失效。
func (s *Service) getDeepCheck(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "getDeepCheck", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "getDeepCheck", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "getDeepCheck", errNotFound)
		return
	}
	checkID := r.PathValue("checkId")
	if !uuidRE.MatchString(checkID) {
		s.writeError(w, "getDeepCheck", errNotFound)
		return
	}
	checkID = strings.ToLower(checkID)
	stored, err := s.store.getDeepCheck(r.Context(), unitID, ownerID, taskID, checkID)
	if err != nil {
		s.writeError(w, "getDeepCheck", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, deepCheckViewFromStored(stored))
}
