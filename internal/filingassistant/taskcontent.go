package filingassistant

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

const (
	reservedPending = "_pendingChecks"
	reservedDetails = "_wordDetails"
	reservedCurrent = "_current"
)

// decodeStoredContent 重新核对持久化快照的基本结构；它不信任 JSON 列内一定仍是规范形状。
func decodeStoredContent(raw []byte) (Content, error) {
	parsed, err := parseJSONObject(raw)
	if err != nil {
		return Content{}, errInvalidDraftContent
	}
	normalized, _, _, err := normalizeContent(parsed)
	if err != nil {
		return Content{}, errInvalidDraftContent
	}
	return normalized, nil
}

// decodeLogicalMap 还原平台字符串映射中的 _chunk_* 分片。缺片、重号或非法编号均拒绝，不静默拼接损坏文本。
func decodeLogicalMap(raw map[string]string) (map[string]string, error) {
	decoded := make(map[string]string, len(raw))
	chunks := make(map[string]map[int]string)
	for key, value := range raw {
		if match := chunkKeyRE.FindStringSubmatch(key); match != nil {
			index, err := strconv.Atoi(match[2])
			if err != nil || index < 0 {
				return nil, errInvalidDraftContent
			}
			parts := chunks[match[1]]
			if parts == nil {
				parts = make(map[int]string)
				chunks[match[1]] = parts
			}
			if _, duplicate := parts[index]; duplicate {
				return nil, errInvalidDraftContent
			}
			parts[index] = value
			continue
		}
		decoded[key] = value
	}
	for logical, parts := range chunks {
		var builder strings.Builder
		for index := 0; index < len(parts); index++ {
			part, ok := parts[index]
			if !ok {
				return nil, errInvalidDraftContent
			}
			builder.WriteString(part)
		}
		decoded[logical] = builder.String()
	}
	return decoded, nil
}

func ordinaryValues(raw map[string]string) map[string]string {
	ordinary := make(map[string]string, len(raw))
	for id, value := range raw {
		if id == reservedPending || id == reservedDetails || id == reservedCurrent {
			continue
		}
		ordinary[id] = value
	}
	return ordinary
}

func filterGuideValues(raw map[string]string, allowed map[string]struct{}) map[string]string {
	filtered := make(map[string]string, len(raw))
	for id, value := range raw {
		if _, ok := allowed[id]; ok {
			filtered[id] = value
		}
	}
	return filtered
}

// restorePending 只解析平台新格式的核对标记对象。后端不据此制造规则问题，只保留待核字段是否使页面参与编号。
func restorePending(marker string, present bool) (map[string]pendingCheck, error) {
	pending := make(map[string]pendingCheck)
	if !present || marker == "" {
		return pending, nil
	}
	var decoded any
	if err := json.Unmarshal([]byte(marker), &decoded); err != nil {
		return nil, errInvalidDraftContent
	}
	items, ok := decoded.(map[string]any)
	if !ok || items == nil {
		return nil, errInvalidDraftContent
	}
	for id, rawItem := range items {
		item, ok := rawItem.(map[string]any)
		if !ok || item == nil {
			return nil, errInvalidDraftContent
		}
		risk := pendingCheck{Message: "上次核对未通过，请核实本栏。"}
		if message, ok := item["message"].(string); ok {
			risk.Message = message
		}
		if edited, ok := item["edited"].(bool); ok {
			risk.Edited = edited
		}
		if sources, ok := item["sources"].([]any); ok {
			for _, rawSource := range sources {
				if source, ok := rawSource.(string); ok {
					risk.Sources = append(risk.Sources, source)
				}
			}
		}
		pending[id] = risk
	}
	return pending, nil
}

func decodeWordDetails(raw string, present bool) (map[string]string, error) {
	if !present {
		return make(map[string]string), nil
	}
	var decoded any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil, errInvalidDraftContent
	}
	object, ok := decoded.(map[string]any)
	if !ok || object == nil {
		return nil, errInvalidDraftContent
	}
	details := make(map[string]string, len(object))
	for id, value := range object {
		text, ok := value.(string)
		if !ok {
			return nil, errInvalidDraftContent
		}
		details[id] = text
	}
	checked, err := checkedWordDetails(details)
	if err != nil {
		return nil, errInvalidDraftContent
	}
	return checked, nil
}

func decodeCurrent(marker string, present bool, sheetCount int) (int, error) {
	current := 0
	if present {
		trimmed := trimJS(marker)
		if trimmed != "" {
			value, err := strconv.ParseFloat(trimmed, 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || math.Trunc(value) != value || value < 0 || value > 1e6 {
				return 0, errInvalidDraftContent
			}
			current = int(value)
		}
	}
	if current < 0 || current >= sheetCount {
		return 0, errInvalidDraftContent
	}
	return current, nil
}

// buildDraftBatch 将平台规范内容还原成旧客户端 Batch 的语义形状，并只接受属于当前指引及正确范围的普通字段。
func buildDraftBatch(content Content, guides []assistantGuide) (draftBatch, error) {
	sharedIDs := make(map[string]struct{})
	dataIDs := make(map[string]struct{})
	ownIDs := make(map[string]struct{})
	for _, guide := range guides {
		id := guide.FieldID
		if automaticFieldRE.MatchString(id) {
			continue
		}
		switch {
		case sharedFieldRE.MatchString(id):
			sharedIDs[id] = struct{}{}
		case dataFieldRE.MatchString(id):
			dataIDs[id] = struct{}{}
		default:
			ownIDs[id] = struct{}{}
		}
	}
	sharedRaw, err := decodeLogicalMap(content.Shared)
	if err != nil {
		return draftBatch{}, errInvalidDraftContent
	}
	sharedPending, err := restorePending(sharedRaw[reservedPending], hasKey(sharedRaw, reservedPending))
	if err != nil {
		return draftBatch{}, errInvalidDraftContent
	}
	batch := draftBatch{
		Shared:   draftPage{Values: filterGuideValues(ordinaryValues(sharedRaw), sharedIDs), Pending: sharedPending},
		Objects:  make([]draftObject, 0, len(content.Objects)),
		Selected: content.Selected,
	}
	for _, object := range content.Objects {
		objectRaw, err := decodeLogicalMap(object.Values)
		if err != nil {
			return draftBatch{}, errInvalidDraftContent
		}
		pending, err := restorePending(objectRaw[reservedPending], hasKey(objectRaw, reservedPending))
		if err != nil {
			return draftBatch{}, errInvalidDraftContent
		}
		detailsRaw, detailsPresent := objectRaw[reservedDetails]
		details, err := decodeWordDetails(detailsRaw, detailsPresent)
		if err != nil {
			return draftBatch{}, errInvalidDraftContent
		}
		currentRaw, currentPresent := objectRaw[reservedCurrent]
		current, err := decodeCurrent(currentRaw, currentPresent, len(object.Sheets))
		if err != nil {
			return draftBatch{}, errInvalidDraftContent
		}
		entry := draftObject{
			Page:        draftPage{Values: filterGuideValues(ordinaryValues(objectRaw), ownIDs), Pending: pending},
			WordDetails: details,
			Sheets:      make([]draftPage, 0, len(object.Sheets)),
			Current:     current,
		}
		for _, sheet := range object.Sheets {
			sheetRaw, err := decodeLogicalMap(sheet)
			if err != nil {
				return draftBatch{}, errInvalidDraftContent
			}
			sheetPending, err := restorePending(sheetRaw[reservedPending], hasKey(sheetRaw, reservedPending))
			if err != nil {
				return draftBatch{}, errInvalidDraftContent
			}
			entry.Sheets = append(entry.Sheets, draftPage{Values: filterGuideValues(ordinaryValues(sheetRaw), dataIDs), Pending: sheetPending})
		}
		batch.Objects = append(batch.Objects, entry)
	}
	return batch, nil
}

func hasKey(values map[string]string, key string) bool {
	_, ok := values[key]
	return ok
}
