package filingassistant

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"grade-business/internal/httpx"
)

const checkPersistTimeout = 15 * time.Second

func parseExpectedRevision(body map[string]any) (int64, error) {
	raw, ok := body["expectedRevision"]
	if !ok {
		return 0, errInvalidInput
	}
	return positiveInteger(raw)
}

func parseOptionalObjectIndex(body map[string]any) (*int, error) {
	raw, present := body["objectIndex"]
	if !present {
		return nil, nil
	}
	index, err := jsonInteger(raw)
	if err != nil || index < 0 || index > 1_000_000 {
		return nil, errInvalidInput
	}
	converted := int(index)
	return &converted, nil
}

func parseSkipItems(body map[string]any) ([]skipItem, error) {
	raw, present := body["skip"]
	if !present {
		return []skipItem{}, nil
	}
	entries, ok := raw.([]any)
	if !ok {
		return nil, errInvalidInput
	}
	items := make([]skipItem, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		object, ok := entry.(map[string]any)
		if !ok || onlyKeys(object, "fieldId", "sheetIndex") != nil {
			return nil, errInvalidInput
		}
		fieldID, err := explicitString(object, "fieldId")
		if err != nil || !guideIDRE.MatchString(fieldID) {
			return nil, errInvalidInput
		}
		sheetIndex := int64(0)
		if rawIndex, hasIndex := object["sheetIndex"]; hasIndex {
			parsed, err := jsonInteger(rawIndex)
			if err != nil || parsed < 0 || parsed > 1_000_000 {
				return nil, errInvalidInput
			}
			sheetIndex = parsed
		}
		key := fieldID + "\x00" + strconv.FormatInt(sheetIndex, 10)
		if seen[key] {
			return nil, errInvalidInput
		}
		seen[key] = true
		items = append(items, skipItem{FieldID: fieldID, SheetIndex: int(sheetIndex)})
	}
	return items, nil
}

func validReport(report preflightReport, guides []assistantGuide, additionalCount int) error {
	expected := len(guides)
	t6Count := 0
	known := make(map[string]struct{}, len(guides))
	for _, guide := range guides {
		known[guide.FieldID] = struct{}{}
		if dataFieldRE.MatchString(guide.FieldID) {
			t6Count++
		}
	}
	expected += t6Count * additionalCount
	if report.CheckedCount != expected || report.Issues == nil {
		return errAssistantProtocol
	}
	for _, issue := range report.Issues {
		if _, ok := known[issue.FieldID]; !ok || issue.SheetIndex < 0 || issue.SheetIndex > additionalCount {
			return errAssistantProtocol
		}
		for _, related := range issue.RelatedFieldIDs {
			if _, ok := known[related]; !ok {
				return errAssistantProtocol
			}
		}
	}
	return nil
}

func digestBytes(data []byte) string {
	digest := sha256.Sum256(data)
	return digestHex(digest[:])
}

func persistContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), checkPersistTimeout)
}

// resolveGeneration 按同一固定任务修订和固定资源版本生成当前对象的编号页；失败时不回退到最新资源版本。
func (s *Service) resolveGeneration(ctx context.Context, unitID, ownerID, taskID string, expected int64, requestedIndex *int) (TaskDetail, Content, []assistantGuide, []numberedPage, int, error) {
	detail, err := s.store.get(ctx, unitID, ownerID, taskID)
	if err != nil {
		return TaskDetail{}, Content{}, nil, nil, 0, err
	}
	if expected != detail.CurrentRevision {
		return TaskDetail{}, Content{}, nil, nil, 0, &revisionConflict{CurrentRevision: detail.CurrentRevision, UpdatedAt: detail.UpdatedAt}
	}
	if s.assistant == nil {
		return TaskDetail{}, Content{}, nil, nil, 0, errAssistantUnavailable
	}
	content, err := decodeStoredContent(detail.Content)
	if err != nil {
		return TaskDetail{}, Content{}, nil, nil, 0, errInvalidDraftContent
	}
	objectIndex := content.Selected
	if requestedIndex != nil {
		if *requestedIndex < 0 || *requestedIndex >= len(content.Objects) {
			return TaskDetail{}, Content{}, nil, nil, 0, errInvalidInput
		}
		objectIndex = *requestedIndex
	}
	guides, err := s.assistant.getGuides(ctx, detail.ResourceVersion)
	if err != nil {
		return TaskDetail{}, Content{}, nil, nil, 0, err
	}
	batch, err := buildDraftBatch(content, guides)
	if err != nil {
		return TaskDetail{}, Content{}, nil, nil, 0, errInvalidDraftContent
	}
	batch.Selected = objectIndex
	pages, err := numberedPages(batch, guides)
	if err != nil {
		return TaskDetail{}, Content{}, nil, nil, 0, errInvalidDraftContent
	}
	return detail, content, guides, pages, objectIndex, nil
}

// preflight 用途 对已保存版本生成与旧客户端一致的预检输入，按固定资源版本调用助手并归档规则报告。
func (s *Service) preflight(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "preflight", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "preflight", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "preflight", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "preflight", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "objectIndex") != nil {
		s.writeError(w, "preflight", errInvalidInput)
		return
	}
	expectedRevision, err := parseExpectedRevision(body)
	if err != nil {
		s.writeError(w, "preflight", err)
		return
	}
	requestedIndex, err := parseOptionalObjectIndex(body)
	if err != nil {
		s.writeError(w, "preflight", err)
		return
	}
	detail, _, guides, pages, objectIndex, err := s.resolveGeneration(r.Context(), unitID, ownerID, taskID, expectedRevision, requestedIndex)
	if err != nil {
		s.writeError(w, "preflight", err)
		return
	}
	generated, err := packet(pages, nil, false)
	if err != nil {
		s.writeError(w, "preflight", errInvalidDraftContent)
		return
	}
	wire, err := generated.preflightBody()
	if err != nil {
		s.writeError(w, "preflight", errInvalidDraftContent)
		return
	}
	report, err := s.assistant.runPreflight(r.Context(), detail.ResourceVersion, wire)
	if err != nil {
		s.writeError(w, "preflight", err)
		return
	}
	if err := validReport(report, guides, len(generated.Additional)); err != nil {
		s.writeError(w, "preflight", err)
		return
	}
	canonicalReport, err := json.Marshal(report)
	if err != nil {
		s.writeError(w, "preflight", errAssistantProtocol)
		return
	}
	archive := storedCheck{Kind: checkKindPreflight, TaskID: detail.ID, Revision: detail.CurrentRevision,
		ObjectIndex: objectIndex, ResourceVersion: detail.ResourceVersion, InputDigest: digestBytes(wire),
		ResultDigest: digestBytes(canonicalReport), Report: &report, SkipItems: []skipItem{}}
	persistCtx, cancel := persistContext(r.Context())
	defer cancel()
	stored, err := s.store.createCheck(persistCtx, unitID, ownerID, archive)
	if err != nil {
		s.writeError(w, "preflight-archive", err)
		return
	}
	httpx.JSON(w, http.StatusOK, preflightView(stored))
}

func skipKey(fieldID string, sheetIndex int) string {
	return fieldID + "\x00" + strconv.Itoa(sheetIndex)
}

// validateSkips 只接受已归档且绑定同一任务修订、对象、资源版本和生成输入的 invalid_option 问题。
func (s *Service) validateSkips(ctx context.Context, unitID, ownerID string, detail TaskDetail, objectIndex int, pages []numberedPage, skipped []skipItem) error {
	if len(skipped) == 0 {
		return nil
	}
	for _, item := range skipped {
		if item.SheetIndex < 0 || item.SheetIndex >= len(pages) {
			return errSkipNotAllowed
		}
		if _, exists := pages[item.SheetIndex].Values[item.FieldID]; !exists {
			return errSkipNotAllowed
		}
	}
	check, found, err := s.store.latestPreflight(ctx, unitID, ownerID, detail.ID, detail.CurrentRevision, objectIndex, detail.ResourceVersion)
	if err != nil {
		return err
	}
	if !found || check.Report == nil {
		return errSkipNotAllowed
	}
	allowed := make(map[string]bool)
	for _, issue := range check.Report.Issues {
		if issue.Code == "invalid_option" {
			allowed[skipKey(issue.FieldID, issue.SheetIndex)] = true
		}
	}
	for _, item := range skipped {
		if !allowed[skipKey(item.FieldID, item.SheetIndex)] {
			return errSkipNotAllowed
		}
	}
	return nil
}

// exports 用途 按同一编号算法生成导出请求，记录跳过项后调用固定助手；仅在ZIP字节与检查元数据原子归档成功后向客户端写出同一ZIP。
func (s *Service) exports(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "exports", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "exports", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "exports", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "exports", err)
		return
	}
	if onlyKeys(body, "expectedRevision", "objectIndex", "skip") != nil {
		s.writeError(w, "exports", errInvalidInput)
		return
	}
	expectedRevision, err := parseExpectedRevision(body)
	if err != nil {
		s.writeError(w, "exports", err)
		return
	}
	requestedIndex, err := parseOptionalObjectIndex(body)
	if err != nil {
		s.writeError(w, "exports", err)
		return
	}
	skipped, err := parseSkipItems(body)
	if err != nil {
		s.writeError(w, "exports", err)
		return
	}
	detail, _, _, pages, objectIndex, err := s.resolveGeneration(r.Context(), unitID, ownerID, taskID, expectedRevision, requestedIndex)
	if err != nil {
		s.writeError(w, "exports", err)
		return
	}
	if err := s.validateSkips(r.Context(), unitID, ownerID, detail, objectIndex, pages, skipped); err != nil {
		s.writeError(w, "exports", err)
		return
	}
	generated, err := packet(pages, skipped, true)
	if err != nil {
		s.writeError(w, "exports", errInvalidDraftContent)
		return
	}
	wire, err := generated.exportBody()
	if err != nil {
		s.writeError(w, "exports", errInvalidDraftContent)
		return
	}
	archive, err := s.assistant.runExport(r.Context(), detail.ResourceVersion, wire)
	if err != nil {
		s.writeError(w, "exports", err)
		return
	}
	defer archive.Close()
	check := storedCheck{Kind: checkKindExport, TaskID: detail.ID, Revision: detail.CurrentRevision, ObjectIndex: objectIndex,
		ResourceVersion: detail.ResourceVersion, InputDigest: digestBytes(wire), ResultDigest: archive.digest, SkipItems: skipped}
	persistCtx, cancel := persistContext(r.Context())
	defer cancel()
	// 只有ZIP字节、原始大小/摘要与检查元数据在同一事务成功持久化后才写响应；失败/超配额/加密失败不泄露ZIP或留下半成品。
	stored, err := s.store.createExportCheck(persistCtx, unitID, ownerID, check, archive.file)
	if err != nil {
		s.writeError(w, "export-archive", err)
		return
	}
	if _, err := archive.file.Seek(0, io.SeekStart); err != nil {
		slog.Error("已归档导出临时文件不可重读", "error_type", fmt.Sprintf("%T", err))
		s.writeError(w, "export-archive", errors.New("export archive reread failed"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="DBFiling.zip"`)
	w.Header().Set("Content-Length", strconv.FormatInt(archive.size, 10))
	w.Header().Set("X-Filing-Check-Id", stored.ID)
	w.Header().Set("X-Filing-Revision", strconv.FormatInt(stored.Revision, 10))
	w.Header().Set("X-Filing-Object-Index", strconv.Itoa(stored.ObjectIndex))
	w.Header().Set("X-Filing-Result-Digest", stored.ResultDigest)
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, archive.file); err != nil {
		slog.Warn("填报导出响应中断")
	}
}

// getCheck 用途 返回所属任务的预检报告或导出元数据；不返回 ZIP、任务正文或跨账号记录。
func (s *Service) getCheck(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "getCheck", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "getCheck", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "getCheck", errNotFound)
		return
	}
	checkID := r.PathValue("checkId")
	if !uuidRE.MatchString(checkID) {
		s.writeError(w, "getCheck", errNotFound)
		return
	}
	checkID = strings.ToLower(checkID)
	stored, err := s.store.getCheck(r.Context(), unitID, ownerID, taskID, checkID)
	if err != nil {
		s.writeError(w, "getCheck", err)
		return
	}
	switch stored.Kind {
	case checkKindPreflight:
		httpx.JSON(w, http.StatusOK, preflightView(stored))
	case checkKindExport:
		httpx.JSON(w, http.StatusOK, exportView(stored))
	default:
		s.writeError(w, "getCheck", errAssistantProtocol)
	}
}
