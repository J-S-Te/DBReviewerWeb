package filingassistant

import (
	"context"
	"sort"
)

type memoryFormalFiling struct{ ID, Kind, SystemName, OrganizationName, Status string }
type memoryFormalLink struct {
	unitID, ownerID string
	link            formalLink
}

func (m *memoryStore) bindFormalLink(_ context.Context, unitID, ownerID, organizationSubject string, cmd formalLinkBindCommand) (formalLink, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, err := m.scopedLocked(unitID, ownerID, cmd.TaskID)
	if err != nil {
		return formalLink{}, false, err
	}
	for id := range m.formalLinks {
		entry := m.formalLinks[id]
		item := &entry
		if item.unitID == unitID && item.ownerID == ownerID && item.link.TaskID == cmd.TaskID && item.link.ObjectIndex == cmd.ObjectIndex {
			if item.link.FilingID == cmd.FilingID {
				link := item.link
				if filing, exists := m.formalFilings[link.FilingID]; exists {
					link.SystemName, link.OrganizationName, link.Status = filing.SystemName, filing.OrganizationName, filing.Status
				}
				return link, false, nil
			}
			if err := requireTaskWritable(task.status); err != nil {
				return formalLink{}, false, err
			}
			return formalLink{}, false, errFormalLinkExists
		}
	}
	if err := requireTaskWritable(task.status); err != nil {
		return formalLink{}, false, err
	}
	filing, ok := m.formalFilings[cmd.FilingID]
	if !ok || filing.Kind != "filing" || filing.OrganizationName != organizationSubject {
		return formalLink{}, false, errNotFound
	}
	now := m.now()
	id := testUUID()
	link := formalLink{LinkID: id, TaskID: cmd.TaskID, ObjectIndex: cmd.ObjectIndex, FilingID: cmd.FilingID, SystemName: filing.SystemName, OrganizationName: filing.OrganizationName, Status: filing.Status, Note: cmd.Note, CreatedBy: cmd.CreatedBy, CreatedAt: now}
	m.formalLinks[id] = memoryFormalLink{unitID: unitID, ownerID: ownerID, link: link}
	return link, true, nil
}

// refresh the current formal metadata without mutating the stored link identity/time/note.
func (m *memoryStore) listFormalLinks(_ context.Context, unitID, ownerID, taskID string) ([]formalLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.scopedLocked(unitID, ownerID, taskID); err != nil {
		return nil, err
	}
	items := make([]formalLink, 0)
	for _, entry := range m.formalLinks {
		link := entry.link
		if entry.unitID != unitID || entry.ownerID != ownerID || link.TaskID != taskID {
			continue
		}
		filing, ok := m.formalFilings[link.FilingID]
		if !ok || filing.Kind != "filing" {
			continue
		}
		link.SystemName = filing.SystemName
		link.OrganizationName = filing.OrganizationName
		link.Status = filing.Status
		items = append(items, link)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].ObjectIndex != items[j].ObjectIndex {
			return items[i].ObjectIndex < items[j].ObjectIndex
		}
		if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].CreatedAt.Before(items[j].CreatedAt)
		}
		return items[i].LinkID < items[j].LinkID
	})
	return items, nil
}
