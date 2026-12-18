package filingassistant

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxRequestBytes    = 4 << 20
	maxContentBytes    = 2 << 20
	maxValueRunes      = 10000
	maxObjects         = 100
	maxSheets          = 100
	maxTitleRunes      = 200
	maxSummaryRunes    = 500
	maxVersionRunes    = 128
	maxOperationLength = 128
)

var (
	// errInvalidInput 仅用于内部判定，对外统一显示固定提示，不回显原始输入。
	errInvalidInput = errors.New("invalid filing assistant input")
	operationRE     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	fieldKeyRE      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)
	sourceRE        = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,31}$`)
)

// Content 是首版平台草稿的结构化快照。值映射只保存字符串，待核风险等编码仍由填报端负责。
type Content struct {
	SchemaVersion int               `json:"schemaVersion"`
	Shared        map[string]string `json:"shared"`
	Objects       []ContentObject   `json:"objects"`
	Selected      int               `json:"selected"`
}

// ContentObject 是一个稳定对象及其全部表六。
type ContentObject struct {
	Values map[string]string   `json:"values"`
	Sheets []map[string]string `json:"sheets"`
}

// parseJSONObject 严格按 JSON 语法读取一个对象并保留数字原文，拒绝重复键、非 UTF-8、尾随值和过深嵌套。
func parseJSONObject(data []byte) (map[string]any, error) {
	if !utf8.Valid(data) {
		return nil, errInvalidInput
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := readJSONValue(decoder, 0)
	if err != nil {
		return nil, errInvalidInput
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errInvalidInput
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, errInvalidInput
	}
	return object, nil
}

// readJSONValue 递归读取一个 JSON 值；只用于有限大小的受控请求体。
func readJSONValue(decoder *json.Decoder, depth int) (any, error) {
	if depth > 24 {
		return nil, errInvalidInput
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, errInvalidInput
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}
	switch delimiter {
	case '{':
		object := make(map[string]any)
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, errInvalidInput
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, errInvalidInput
			}
			if _, duplicate := object[key]; duplicate {
				return nil, errInvalidInput
			}
			value, err := readJSONValue(decoder, depth+1)
			if err != nil {
				return nil, errInvalidInput
			}
			object[key] = value
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim('}') {
			return nil, errInvalidInput
		}
		return object, nil
	case '[':
		array := make([]any, 0)
		for decoder.More() {
			value, err := readJSONValue(decoder, depth+1)
			if err != nil {
				return nil, errInvalidInput
			}
			array = append(array, value)
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim(']') {
			return nil, errInvalidInput
		}
		return array, nil
	default:
		return nil, errInvalidInput
	}
}

// onlyKeys 检查对象只含指定字段；缺项由各字段读取时单独判定。
func onlyKeys(object map[string]any, keys ...string) error {
	if len(object) > len(keys) {
		return errInvalidInput
	}
	allowed := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		allowed[key] = struct{}{}
	}
	for key := range object {
		if _, ok := allowed[key]; !ok {
			return errInvalidInput
		}
	}
	return nil
}

// jsonInteger 只接受 JSON 整数原文，不接受浮点、指数、字符串或布尔值。
func jsonInteger(value any) (int64, error) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, errInvalidInput
	}
	parsed, err := strconv.ParseInt(string(number), 10, 64)
	if err != nil {
		return 0, errInvalidInput
	}
	return parsed, nil
}

// positiveInteger 用于修订号等必须大于零的 JSON 整数。
func positiveInteger(value any) (int64, error) {
	parsed, err := jsonInteger(value)
	if err != nil || parsed <= 0 {
		return 0, errInvalidInput
	}
	return parsed, nil
}

// explicitString 要求字段必须存在且为字符串。
func explicitString(object map[string]any, key string) (string, error) {
	value, ok := object[key]
	if !ok {
		return "", errInvalidInput
	}
	text, ok := value.(string)
	if !ok {
		return "", errInvalidInput
	}
	return text, nil
}

func normalizeOperationID(input string) (string, error) {
	operationID := strings.TrimSpace(input)
	if operationID == "" || len(operationID) > maxOperationLength || !operationRE.MatchString(operationID) {
		return "", errInvalidInput
	}
	return operationID, nil
}

func normalizeTitle(input string) (string, error) {
	title := strings.TrimSpace(input)
	if title == "" || utf8.RuneCountInString(title) > maxTitleRunes || hasControl(title, false) {
		return "", errInvalidInput
	}
	return title, nil
}

func normalizeResourceVersion(input string) (string, error) {
	version := strings.TrimSpace(input)
	if version == "" || utf8.RuneCountInString(version) > maxVersionRunes || hasControl(version, false) {
		return "", errInvalidInput
	}
	return version, nil
}

func normalizeSource(input string) (string, error) {
	source := strings.TrimSpace(input)
	if !sourceRE.MatchString(source) || source == "create" || source == "restore" {
		return "", errInvalidInput
	}
	return source, nil
}

func normalizeSummary(input string) (string, error) {
	summary := strings.TrimSpace(input)
	if utf8.RuneCountInString(summary) > maxSummaryRunes || hasControl(summary, true) {
		return "", errInvalidInput
	}
	return summary, nil
}

// hasControl 禁止标题和版本中的控制符；摘要只允许常规制表与换行。
func hasControl(text string, allowMultiline bool) bool {
	return strings.ContainsFunc(text, func(r rune) bool {
		if allowMultiline && (r == '\n' || r == '\r' || r == '\t') {
			return false
		}
		return unicode.IsControl(r)
	})
}

func normalizeValues(value any) (map[string]string, error) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, errInvalidInput
	}
	values := make(map[string]string, len(object))
	for key, raw := range object {
		if !fieldKeyRE.MatchString(key) {
			return nil, errInvalidInput
		}
		text, ok := raw.(string)
		if !ok || utf8.RuneCountInString(text) > maxValueRunes || strings.ContainsRune(text, '\x00') {
			return nil, errInvalidInput
		}
		values[key] = text
	}
	return values, nil
}

// normalizeContent 校验批次结构并返回规范化对象、固定 JSON 字节和摘要。
func normalizeContent(raw any) (Content, []byte, [sha256.Size]byte, error) {
	var empty Content
	var digest [sha256.Size]byte
	root, ok := raw.(map[string]any)
	if !ok || onlyKeys(root, "schemaVersion", "shared", "objects", "selected") != nil {
		return empty, nil, digest, errInvalidInput
	}
	versionRaw, ok := root["schemaVersion"]
	if !ok {
		return empty, nil, digest, errInvalidInput
	}
	version, err := positiveInteger(versionRaw)
	if err != nil || version != 1 {
		return empty, nil, digest, errInvalidInput
	}
	sharedRaw, ok := root["shared"]
	if !ok {
		return empty, nil, digest, errInvalidInput
	}
	shared, err := normalizeValues(sharedRaw)
	if err != nil {
		return empty, nil, digest, errInvalidInput
	}
	objectsRaw, ok := root["objects"].([]any)
	if !ok || len(objectsRaw) < 1 || len(objectsRaw) > maxObjects {
		return empty, nil, digest, errInvalidInput
	}
	objects := make([]ContentObject, 0, len(objectsRaw))
	for _, entry := range objectsRaw {
		item, ok := entry.(map[string]any)
		if !ok || onlyKeys(item, "values", "sheets") != nil {
			return empty, nil, digest, errInvalidInput
		}
		valuesRaw, valuesOK := item["values"]
		sheetsRaw, sheetsOK := item["sheets"].([]any)
		if !valuesOK || !sheetsOK || len(sheetsRaw) < 1 || len(sheetsRaw) > maxSheets {
			return empty, nil, digest, errInvalidInput
		}
		values, err := normalizeValues(valuesRaw)
		if err != nil {
			return empty, nil, digest, errInvalidInput
		}
		sheets := make([]map[string]string, 0, len(sheetsRaw))
		for _, sheetRaw := range sheetsRaw {
			sheet, err := normalizeValues(sheetRaw)
			if err != nil {
				return empty, nil, digest, errInvalidInput
			}
			sheets = append(sheets, sheet)
		}
		objects = append(objects, ContentObject{Values: values, Sheets: sheets})
	}
	selectedRaw, ok := root["selected"]
	if !ok {
		return empty, nil, digest, errInvalidInput
	}
	selected, err := jsonInteger(selectedRaw)
	if err != nil || selected < 0 || selected >= int64(len(objects)) {
		return empty, nil, digest, errInvalidInput
	}
	normalized := Content{SchemaVersion: 1, Shared: shared, Objects: objects, Selected: int(selected)}
	data, err := json.Marshal(normalized)
	if err != nil || len(data) > maxContentBytes {
		return empty, nil, digest, errInvalidInput
	}
	digest = sha256.Sum256(data)
	return normalized, data, digest, nil
}

// requestFingerprint 只参与摘要计算，避免把操作编号或原始请求正文存入修订。
type requestFingerprint struct {
	Action           string `json:"action"`
	TaskID           string `json:"taskId"`
	Title            string `json:"title"`
	ExpectedRevision int64  `json:"expectedRevision"`
	FromRevision     int64  `json:"fromRevision"`
	Source           string `json:"source"`
	ChangeSummary    string `json:"changeSummary"`
	ResourceVersion  string `json:"resourceVersion"`
	ContentDigest    string `json:"contentDigest"`
	// 以下字段仅事实确认请求填写，omitempty 保证既有 save/restore 的请求摘要序列化完全不变。
	Fact            string `json:"fact,omitempty"`
	FactValueDigest string `json:"factValueDigest,omitempty"`
	FactObjectIndex int    `json:"factObjectIndex,omitempty"`
}

func requestDigest(input requestFingerprint) ([sha256.Size]byte, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return [sha256.Size]byte{}, errInvalidInput
	}
	return sha256.Sum256(data), nil
}
