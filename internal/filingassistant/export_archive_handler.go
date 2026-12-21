package filingassistant

import (
	"net/http"
	"strconv"
	"strings"
)

// downloadExportArchive 只读返回已归档导出ZIP原字节；不解明文回写、不记录ZIP、不支持Range。
func (s *Service) downloadExportArchive(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "downloadExportArchive", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "downloadExportArchive", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "downloadExportArchive", errNotFound)
		return
	}
	checkID := r.PathValue("checkId")
	if !uuidRE.MatchString(checkID) {
		s.writeError(w, "downloadExportArchive", errNotFound)
		return
	}
	checkID = strings.ToLower(checkID)
	archive, err := s.store.getExportArchive(r.Context(), unitID, ownerID, taskID, checkID)
	if err != nil {
		s.writeError(w, "downloadExportArchive", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="DBFiling.zip"`)
	w.Header().Set("Content-Length", strconv.FormatInt(archive.ArchiveSize, 10))
	w.Header().Set("Accept-Ranges", "none")
	w.Header().Set("X-Filing-Check-Id", archive.CheckID)
	w.Header().Set("X-Filing-Revision", strconv.FormatInt(archive.Revision, 10))
	w.Header().Set("X-Filing-Object-Index", strconv.Itoa(archive.ObjectIndex))
	w.Header().Set("X-Filing-Result-Digest", archive.ResultDigest)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(archive.Archive)
	}
}
