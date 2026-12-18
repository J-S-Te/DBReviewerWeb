package filingassistant

import (
	"net/http"
	"time"

	"grade-business/internal/httpx"
)

type taskUnarchiveResponse struct {
	TaskID     string     `json:"taskId"`
	Status     string     `json:"status"`
	ArchivedAt *time.Time `json:"archivedAt"`
	Revision   int64      `json:"revision"`
}

// unarchiveTask 仅恢复同归属、已归档且在30天窗口内的任务；请求不接受客户端时间、修订或归属声明。
func (s *Service) unarchiveTask(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, err := s.actor(r.Context())
	if err != nil {
		s.writeError(w, "unarchiveTask", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "unarchiveTask", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "unarchiveTask", errNotFound)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "unarchiveTask", err)
		return
	}
	if onlyKeys(body) != nil {
		s.writeError(w, "unarchiveTask", errInvalidInput)
		return
	}
	result, err := s.store.unarchive(r.Context(), unitID, ownerID, taskID, ownerID, s.currentTime())
	if err != nil {
		s.writeError(w, "unarchiveTask", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, taskUnarchiveResponse{TaskID: result.TaskID, Status: "active", ArchivedAt: nil, Revision: result.Revision})
}
