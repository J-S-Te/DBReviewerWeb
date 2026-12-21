package filingassistant

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/httpx"
)

var errFormalLinkExists = errors.New("filing task object already linked to another formal filing")

type formalLink struct {
	LinkID           string    `json:"linkId"`
	TaskID           string    `json:"taskId"`
	ObjectIndex      int       `json:"objectIndex"`
	FilingID         string    `json:"filingId"`
	SystemName       string    `json:"systemName"`
	OrganizationName string    `json:"organizationName"`
	Status           string    `json:"status"`
	Note             string    `json:"note"`
	CreatedBy        string    `json:"createdBy"`
	CreatedAt        time.Time `json:"createdAt"`
}
type formalLinkPage struct {
	Items []formalLink `json:"items"`
}
type formalLinkBindCommand struct {
	TaskID                    string
	ObjectIndex               int
	FilingID, Note, CreatedBy string
}

// formalOperator 只从可信会话取得运营者账号/单位UUID/单位名称；Subject名称不trim且不接受客户端覆盖。
func (s *Service) formalOperator(ctx context.Context) (id, unit, subject string, err error) {
	if s.principal == nil {
		return "", "", "", errUnauthenticated
	}
	actor, ok := s.principal(ctx)
	if !ok || strings.TrimSpace(actor.ID) == "" {
		return "", "", "", errUnauthenticated
	}
	if actor.Role != access.Operator || strings.TrimSpace(actor.SubjectID) == "" {
		return "", "", "", errForbidden
	}
	return strings.TrimSpace(actor.ID), strings.TrimSpace(actor.SubjectID), actor.Subject, nil
}

func (s *Service) createFormalLink(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, subject, err := s.formalOperator(r.Context())
	if err != nil {
		s.writeError(w, "createFormalLink", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "createFormalLink", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "createFormalLink", errNotFound)
		return
	}
	if strings.TrimSpace(subject) == "" {
		s.writeError(w, "createFormalLink", errForbidden)
		return
	}
	body, err := readObject(w, r)
	if err != nil {
		s.writeError(w, "createFormalLink", err)
		return
	}
	if onlyKeys(body, "objectIndex", "filingId", "note") != nil {
		s.writeError(w, "createFormalLink", errInvalidInput)
		return
	}
	requestedIndex, err := parseOptionalObjectIndex(body)
	if err != nil || requestedIndex == nil {
		s.writeError(w, "createFormalLink", errInvalidInput)
		return
	}
	filingRaw, err := explicitString(body, "filingId")
	if err != nil || !uuidRE.MatchString(filingRaw) {
		s.writeError(w, "createFormalLink", errInvalidInput)
		return
	}
	filingID := strings.ToLower(filingRaw)
	note := ""
	if raw, present := body["note"]; present {
		var ok bool
		note, ok = raw.(string)
		if !ok || utf8.RuneCountInString(note) > 200 {
			s.writeError(w, "createFormalLink", errInvalidInput)
			return
		}
		for _, ch := range note {
			if unicode.IsControl(ch) {
				s.writeError(w, "createFormalLink", errInvalidInput)
				return
			}
		}
	}
	detail, err := s.store.get(r.Context(), unitID, ownerID, taskID)
	if err != nil {
		s.writeError(w, "createFormalLink", err)
		return
	}
	content, err := decodeStoredContent(detail.Content)
	if err != nil {
		s.writeError(w, "createFormalLink", errInvalidDraftContent)
		return
	}
	if *requestedIndex < 0 || *requestedIndex >= len(content.Objects) {
		s.writeError(w, "createFormalLink", errInvalidInput)
		return
	}
	link, created, err := s.store.bindFormalLink(r.Context(), unitID, ownerID, subject, formalLinkBindCommand{TaskID: taskID, ObjectIndex: *requestedIndex, FilingID: filingID, Note: note, CreatedBy: ownerID})
	if err != nil {
		s.writeError(w, "createFormalLink", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if created {
		w.Header().Set("X-Filing-Link-Created", "true")
		httpx.JSON(w, http.StatusCreated, link)
	} else {
		w.Header().Set("X-Filing-Link-Created", "false")
		httpx.JSON(w, http.StatusOK, link)
	}
}

func (s *Service) listFormalLinks(w http.ResponseWriter, r *http.Request) {
	ownerID, unitID, _, err := s.formalOperator(r.Context())
	if err != nil {
		s.writeError(w, "listFormalLinks", err)
		return
	}
	if r.URL.RawQuery != "" {
		s.writeError(w, "listFormalLinks", errInvalidInput)
		return
	}
	taskID, ok := pathTaskID(r)
	if !ok {
		s.writeError(w, "listFormalLinks", errNotFound)
		return
	}
	items, err := s.store.listFormalLinks(r.Context(), unitID, ownerID, taskID)
	if err != nil {
		s.writeError(w, "listFormalLinks", err)
		return
	}
	if items == nil {
		items = []formalLink{}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpx.JSON(w, http.StatusOK, formalLinkPage{Items: items})
}

const formalLinkSelect = `SELECT l.id::text,l.task_id::text,l.object_index,l.filing_id::text,c.system_name,c.organization_name,c.status,l.note,l.created_by::text,l.created_at FROM filing_task_formal_links l JOIN business_cases c ON c.id=l.filing_id AND c.kind='filing'`

func scanFormalLink(row interface{ Scan(dest ...any) error }) (formalLink, error) {
	var link formalLink
	err := row.Scan(&link.LinkID, &link.TaskID, &link.ObjectIndex, &link.FilingID, &link.SystemName, &link.OrganizationName, &link.Status, &link.Note, &link.CreatedBy, &link.CreatedAt)
	return link, err
}

// bindFormalLink 仅写平台链接表；事务锁任务、验证归档写边界/同对象唯一/可信Subject与正式filing精确归属。
func (s *postgresStore) bindFormalLink(ctx context.Context, unitID, ownerID, organizationSubject string, cmd formalLinkBindCommand) (formalLink, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return formalLink{}, false, err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3 FOR UPDATE`, cmd.TaskID, unitID, ownerID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return formalLink{}, false, errNotFound
	}
	if err != nil {
		return formalLink{}, false, err
	}
	existing, err := scanFormalLink(tx.QueryRow(ctx, formalLinkSelect+` WHERE l.task_id=$1 AND l.unit_id=$2 AND l.owner_user_id=$3 AND l.object_index=$4`, cmd.TaskID, unitID, ownerID, cmd.ObjectIndex))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return formalLink{}, false, err
	}
	if err == nil && existing.FilingID == cmd.FilingID {
		return existing, false, nil
	}
	if err := requireTaskWritable(status); err != nil {
		return formalLink{}, false, err
	}
	if err == nil {
		return formalLink{}, false, errFormalLinkExists
	}
	var allowed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_cases WHERE id=$1 AND kind='filing' AND organization_name COLLATE "C" = $2 COLLATE "C")`, cmd.FilingID, organizationSubject).Scan(&allowed); err != nil {
		return formalLink{}, false, err
	}
	if !allowed {
		return formalLink{}, false, errNotFound
	}
	id, err := newUUID()
	if err != nil {
		return formalLink{}, false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO filing_task_formal_links(id,task_id,unit_id,owner_user_id,object_index,filing_id,note,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, cmd.TaskID, unitID, ownerID, cmd.ObjectIndex, cmd.FilingID, cmd.Note, cmd.CreatedBy); err != nil {
		return formalLink{}, false, err
	}
	created, err := scanFormalLink(tx.QueryRow(ctx, formalLinkSelect+` WHERE l.id=$1`, id))
	if err != nil {
		return formalLink{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return formalLink{}, false, err
	}
	return created, true, nil
}

func (s *postgresStore) listFormalLinks(ctx context.Context, unitID, ownerID, taskID string) ([]formalLink, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM filing_tasks WHERE id=$1 AND unit_id=$2 AND owner_user_id=$3)`, taskID, unitID, ownerID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, errNotFound
	}
	rows, err := s.pool.Query(ctx, formalLinkSelect+` WHERE l.task_id=$1 AND l.unit_id=$2 AND l.owner_user_id=$3 ORDER BY l.object_index,l.created_at,l.id`, taskID, unitID, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]formalLink, 0)
	for rows.Next() {
		link, err := scanFormalLink(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, link)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
