package filingassistant

import (
	"crypto/sha256"
	"errors"
	"sort"
)

const (
	sourceFactConfirm  = "fact_confirm"
	actionFactConfirm  = "fact_confirm"
	factConfirmSummary = "确认统一事实"
	maxFactNameRunes   = 64
)

var (
	errUnknownFact      = errors.New("filing assistant fact not published")
	errFactValueInvalid = errors.New("filing assistant fact value invalid")
)

type factConfirmResponse struct {
	TaskID           string   `json:"taskId"`
	Revision         int64    `json:"revision"`
	Fact             string   `json:"fact"`
	AffectedFieldIDs []string `json:"affectedFieldIds"`
}

// factGuideGroup 只使用当前固定资源版本 guides 发布的 fact 分组，不内嵌第二份同事实名单；不存在或空组时明确拒绝。
func factGuideGroup(guides []assistantGuide, fact string) ([]assistantGuide, error) {
	group := make([]assistantGuide, 0)
	for _, guide := range guides {
		if guide.Fact == fact && fact != "" {
			group = append(group, guide)
		}
	}
	if len(group) == 0 {
		return nil, errUnknownFact
	}
	return group, nil
}

// factRequestFingerprint 仅含请求语义与值摘要；明文值不参与摘要以外的任何持久化，且同操作号重放不依赖当前草稿。
func factRequestFingerprint(taskID string, expectedRevision int64, fact, value string, effectiveObjectIndex int) ([sha256.Size]byte, error) {
	valueHash := sha256.Sum256([]byte(value))
	return requestDigest(requestFingerprint{Action: actionFactConfirm, TaskID: taskID, ExpectedRevision: expectedRevision,
		Source: sourceFactConfirm, ChangeSummary: factConfirmSummary, Fact: fact, FactValueDigest: digestHex(valueHash[:]), FactObjectIndex: effectiveObjectIndex})
}

// setFactFieldValue 在原始字符串映射中更新一个普通逻辑字段；若旧值使用 _chunk_* 分片则只清除该字段的旧分片，其它字段/待核/wordDetails 分片原样保留。
func setFactFieldValue(raw map[string]string, field, value string) {
	for key := range raw {
		if match := chunkKeyRE.FindStringSubmatch(key); match != nil && match[1] == field {
			delete(raw, key)
		}
	}
	raw[field] = value
}

// applyFactConfirmation 按 guides 中同一 fact 的全部字段写入同一个原值：shared前缀写shared；unit下非shared字段同步所有对象；其余fact只写选定对象。
// 其它字段、对象、表六、_pendingChecks/_wordDetails/_current及不相关分片保持原样；返回按字典序排列的全部目标字段。
func applyFactConfirmation(content Content, group []assistantGuide, fact, value string, objectIndex int) (Content, []byte, [32]byte, []string, error) {
	if len(group) == 0 || fact == "" {
		return Content{}, nil, [32]byte{}, nil, errUnknownFact
	}
	if fact != "unit" && (objectIndex < 0 || objectIndex >= len(content.Objects)) {
		return Content{}, nil, [32]byte{}, nil, errInvalidInput
	}
	updated := Content{SchemaVersion: content.SchemaVersion, Shared: make(map[string]string, len(content.Shared)), Selected: content.Selected}
	for key, raw := range content.Shared {
		updated.Shared[key] = raw
	}
	updated.Objects = make([]ContentObject, len(content.Objects))
	for index, object := range content.Objects {
		values := make(map[string]string, len(object.Values))
		for key, raw := range object.Values {
			values[key] = raw
		}
		updated.Objects[index] = ContentObject{Values: values, Sheets: object.Sheets}
	}
	affected := make([]string, 0, len(group))
	for _, guide := range group {
		field := guide.FieldID
		if !fieldKeyRE.MatchString(field) || field == reservedPending || field == reservedDetails || field == reservedCurrent {
			return Content{}, nil, [32]byte{}, nil, errInvalidInput
		}
		switch {
		case sharedFieldRE.MatchString(field):
			setFactFieldValue(updated.Shared, field, value)
		case fact == "unit":
			for index := range updated.Objects {
				setFactFieldValue(updated.Objects[index].Values, field, value)
			}
		default:
			setFactFieldValue(updated.Objects[objectIndex].Values, field, value)
		}
		affected = append(affected, field)
	}
	sort.Strings(affected)
	canonical, digest, err := normalizeUpdatedContent(updated)
	if err != nil {
		return Content{}, nil, [32]byte{}, nil, errInvalidInput
	}
	return updated, canonical, digest, affected, nil
}
