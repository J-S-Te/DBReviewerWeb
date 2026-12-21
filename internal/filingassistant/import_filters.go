package filingassistant

import (
	"encoding/base64"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	importCursorVersion        = "import-filters-v1"
	importCursorMaxEncoded     = 512
	importCursorMaxRaw         = 384
	importFilterMaxObjectIndex = 1000000
)

// importListFilter 仅允许实际有归档字段的最小筛选集合；零值表示不筛选，保持默认历史和游标行为。
type importListFilter struct {
	MaterialKind     string
	ExtractionStatus string
	AdoptionStatus   string
	ObjectIndex      *int
}

func (filter importListFilter) empty() bool {
	return filter.MaterialKind == "" && filter.ExtractionStatus == "" && filter.AdoptionStatus == "" && filter.ObjectIndex == nil
}

// canonicalQuery 是固定键顺序的已编码条件，用于游标绑定；参数传入顺序或等价URL编码不影响结果。
func (filter importListFilter) canonicalQuery() string {
	values := url.Values{}
	if filter.AdoptionStatus != "" {
		values.Set("adoptionStatus", filter.AdoptionStatus)
	}
	if filter.ExtractionStatus != "" {
		values.Set("extractionStatus", filter.ExtractionStatus)
	}
	if filter.MaterialKind != "" {
		values.Set("materialKind", filter.MaterialKind)
	}
	if filter.ObjectIndex != nil {
		values.Set("objectIndex", strconv.Itoa(*filter.ObjectIndex))
	}
	return values.Encode()
}

func (filter importListFilter) matches(item importSummary) bool {
	if filter.MaterialKind != "" && item.MaterialKind != filter.MaterialKind {
		return false
	}
	if filter.ExtractionStatus != "" && item.ExtractionStatus != filter.ExtractionStatus {
		return false
	}
	if filter.AdoptionStatus != "" && item.AdoptionStatus != filter.AdoptionStatus {
		return false
	}
	if filter.ObjectIndex != nil && item.ObjectIndex != *filter.ObjectIndex {
		return false
	}
	return true
}

func parseImportListQuery(raw string) (int, *listPosition, importListFilter, error) {
	var filter importListFilter
	query, err := url.ParseQuery(raw)
	if err != nil {
		return 0, nil, filter, errInvalidInput
	}
	allowed := map[string]bool{"limit": true, "cursor": true, "materialKind": true, "extractionStatus": true, "adoptionStatus": true, "objectIndex": true}
	for key, values := range query {
		if !allowed[key] || len(values) != 1 {
			return 0, nil, filter, errInvalidInput
		}
	}
	limit := defaultPageSize
	if values, ok := query["limit"]; ok {
		parsed, err := strconv.Atoi(values[0])
		if err != nil || parsed < 1 || parsed > maximumPageSize || strconv.Itoa(parsed) != values[0] {
			return 0, nil, filter, errInvalidInput
		}
		limit = parsed
	}
	if values, ok := query["materialKind"]; ok {
		switch values[0] {
		case "filing_form", "classification_report":
			filter.MaterialKind = values[0]
		default:
			return 0, nil, filter, errInvalidInput
		}
	}
	if values, ok := query["extractionStatus"]; ok {
		switch values[0] {
		case "extracted", "partial", "ambiguous", "unsupported", "failed":
			filter.ExtractionStatus = values[0]
		default:
			return 0, nil, filter, errInvalidInput
		}
	}
	if values, ok := query["adoptionStatus"]; ok {
		switch values[0] {
		case adoptionNeverApplied, adoptionApplied, adoptionUndone:
			filter.AdoptionStatus = values[0]
		default:
			return 0, nil, filter, errInvalidInput
		}
	}
	if values, ok := query["objectIndex"]; ok {
		parsed, err := strconv.Atoi(values[0])
		if err != nil || parsed < 0 || parsed > importFilterMaxObjectIndex || strconv.Itoa(parsed) != values[0] {
			return 0, nil, filter, errInvalidInput
		}
		filter.ObjectIndex = &parsed
	}
	var after *listPosition
	if values, ok := query["cursor"]; ok {
		position, err := decodeImportListCursor(values[0], filter)
		if err != nil {
			return 0, nil, importListFilter{}, errInvalidInput
		}
		after = &position
	}
	return limit, after, filter, nil
}

func encodeImportListCursor(position listPosition, filter importListFilter) string {
	if filter.empty() {
		return encodeCursor(position)
	}
	raw := position.UpdatedAt.UTC().Format(time.RFC3339Nano) + "|" + strings.ToLower(position.ID) + "|" + importCursorVersion + "|" + filter.canonicalQuery()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeImportListCursor(encoded string, expected importListFilter) (listPosition, error) {
	var position listPosition
	if encoded == "" || len(encoded) > importCursorMaxEncoded {
		return position, errInvalidInput
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 || len(raw) > importCursorMaxRaw {
		return position, errInvalidInput
	}
	parts := strings.SplitN(string(raw), "|", 4)
	switch len(parts) {
	case 2:
		// 旧版无筛选游标只在当前也无筛选时有效；带筛选请求不得绕过绑定继续旧位置。
		if !expected.empty() {
			return position, errInvalidInput
		}
	case 4:
		if parts[2] != importCursorVersion || expected.empty() || parts[3] != expected.canonicalQuery() {
			return position, errInvalidInput
		}
	default:
		return position, errInvalidInput
	}
	if !uuidRE.MatchString(parts[1]) {
		return position, errInvalidInput
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return position, errInvalidInput
	}
	position.UpdatedAt = updatedAt
	position.ID = strings.ToLower(parts[1])
	return position, nil
}
