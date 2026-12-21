package filingassistant

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// 本文件只移植张次、表六顺序和请求取值生成；字段是否必填、格式及选项对错仍由固定版本的助手判定。
var (
	errInvalidDraftContent = errors.New("invalid filing task content for generation")
	automaticFieldRE       = regexp.MustCompile(`^form_t[2-6]_(?:index|total)$`)
	sharedFieldRE          = regexp.MustCompile(`^form_(?:cover|t1)_`)
	dataFieldRE            = regexp.MustCompile(`^form_t6_`)
	technologyUsedRE       = regexp.MustCompile(`^form_t4_.*_used$`)
	submissionProvidedRE   = regexp.MustCompile(`^form_t5_.*_provided$`)
	chunkKeyRE             = regexp.MustCompile(`^_chunk_(.+)_([0-9]+)$`)
)

var proofFieldIDs = []string{"form_t4_cloud_proof", "form_t4_bigdata_proof"}

type pendingCheck struct {
	Message string
	Edited  bool
	Sources []string
}

type draftPage struct {
	Values  map[string]string
	Pending map[string]pendingCheck
}

type draftObject struct {
	Page        draftPage
	WordDetails map[string]string
	Sheets      []draftPage
	Current     int
}

type draftBatch struct {
	Shared   draftPage
	Objects  []draftObject
	Selected int
}

type applicablePage struct {
	Values   map[string]string
	Pending  map[string]pendingCheck
	Source   map[string]string
	Inactive map[string]bool
}

type applicableObject struct {
	Page    *applicablePage
	Sheets  []*applicablePage
	Current int
}

// numberedPage 与旧 NumberedPage 同义；Slot 是当前对象原稿中的表六下标。
type numberedPage struct {
	Slot        int
	WordDetails map[string]string
	Values      map[string]string
	Pending     map[string]pendingCheck
}

// skipItem 是显式排除的字段及预检问题所在页；页面下标 0 为首张、其后对应 additionalDataSheets。
type skipItem struct {
	FieldID    string `json:"fieldId"`
	SheetIndex int    `json:"sheetIndex"`
}

func cloneStringMap(input map[string]string) map[string]string {
	cloned := make(map[string]string, len(input))
	for key, value := range input {
		cloned[key] = value
	}
	return cloned
}

func clonePending(input map[string]pendingCheck) map[string]pendingCheck {
	cloned := make(map[string]pendingCheck, len(input))
	for key, value := range input {
		copied := value
		copied.Sources = append([]string(nil), value.Sources...)
		cloned[key] = copied
	}
	return cloned
}

// optionValues 与旧 fields.ts 一致：按中文分号拆分，忽略空段，先按 codes 映射到选项全名。
func optionValues(rule guideRule, value string) []string {
	parts := strings.Split(value, "；")
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		item := trimJS(part)
		if item == "" {
			continue
		}
		label := item
		if rule.Codes != nil {
			for index, code := range rule.Codes {
				if code == item {
					if index < len(rule.Options) {
						label = rule.Options[index]
					}
					break
				}
			}
		}
		names = append(names, label)
	}
	return names
}

// inactiveFields 移植旧 fields.ts 的条件失活算法，所有选项及条件均取自本次固定的助手目录。
func inactiveFields(guides []assistantGuide, values map[string]string) map[string]bool {
	inactive := make(map[string]bool)
	rules := make(map[string]*guideRule, len(guides))
	for index := range guides {
		rules[guides[index].FieldID] = &guides[index].ValidatorRule
	}
	for _, guide := range guides {
		when := guide.ShowWhen
		if when == nil {
			continue
		}
		parentID := ""
		if trimJS(values[when.FieldID]) != "" {
			parentID = when.FieldID
		} else {
			for _, fallback := range when.Fallback {
				if trimJS(values[fallback]) != "" {
					parentID = fallback
					break
				}
			}
		}
		rule := rules[parentID]
		if parentID == "" || rule == nil || len(rule.Options) == 0 || inactive[parentID] {
			inactive[guide.FieldID] = true
			continue
		}
		raw := values[parentID]
		names := optionValues(*rule, raw)
		invalid := len(names) != len(strings.Split(raw, "；"))
		if !invalid {
			seen := make(map[string]struct{}, len(names))
			for _, name := range names {
				if _, duplicate := seen[name]; duplicate {
					invalid = true
				}
				seen[name] = struct{}{}
				allowed := false
				for _, option := range rule.Options {
					if option == name {
						allowed = true
						break
					}
				}
				if !allowed {
					invalid = true
				}
			}
		}
		if !invalid && len(names) > 1 {
			if rule.Type != "multi_select" {
				invalid = true
			} else {
				for _, name := range names {
					if name == "无交互" || name == "不涉及" {
						invalid = true
					}
				}
			}
		}
		matched := false
		if !invalid {
			for _, name := range names {
				if name == when.Option {
					matched = true
				}
				for _, alternative := range when.Alternatives {
					if name == alternative {
						matched = true
					}
				}
			}
		}
		if invalid || !matched {
			inactive[guide.FieldID] = true
		}
	}
	return inactive
}

func applicable(page draftPage, guides []assistantGuide) *applicablePage {
	inactive := inactiveFields(guides, page.Values)
	values := cloneStringMap(page.Values)
	pending := clonePending(page.Pending)
	for id := range inactive {
		delete(values, id)
		delete(pending, id)
	}
	return &applicablePage{Values: values, Pending: pending, Source: page.Values, Inactive: inactive}
}

func pageStarted(values map[string]string, pending map[string]pendingCheck) bool {
	if len(pending) > 0 {
		return true
	}
	for _, value := range values {
		if trimJS(value) != "" {
			return true
		}
	}
	return false
}

func mergeStringMaps(parts ...map[string]string) map[string]string {
	merged := make(map[string]string)
	for _, part := range parts {
		for key, value := range part {
			merged[key] = value
		}
	}
	return merged
}

func mergePendingMaps(parts ...map[string]pendingCheck) map[string]pendingCheck {
	merged := make(map[string]pendingCheck)
	for _, part := range parts {
		for key, value := range part {
			merged[key] = value
		}
	}
	return merged
}

func indexOfPage(pages []*applicablePage, target *applicablePage) int {
	for index, page := range pages {
		if page == target {
			return index
		}
	}
	return -1
}

func indexOfObject(objects []*applicableObject, target *applicableObject) int {
	for index, object := range objects {
		if object == target {
			return index
		}
	}
	return -1
}

// numberedPages 与旧 batch.ts 同名算法同序执行：先条件过滤，再跨对象编号、选择当前对象表六并携带附加项。
func numberedPages(batch draftBatch, guides []assistantGuide) ([]numberedPage, error) {
	if batch.Selected < 0 || batch.Selected >= len(batch.Objects) {
		return nil, errInvalidDraftContent
	}
	sheetGuides := make([]assistantGuide, 0)
	for _, guide := range guides {
		if dataFieldRE.MatchString(guide.FieldID) {
			sheetGuides = append(sheetGuides, guide)
		}
	}
	shared := applicable(batch.Shared, guides)
	all := make([]*applicableObject, 0, len(batch.Objects))
	for _, object := range batch.Objects {
		if object.Current < 0 || object.Current >= len(object.Sheets) {
			return nil, errInvalidDraftContent
		}
		active := &applicableObject{Page: applicable(object.Page, guides), Current: object.Current, Sheets: make([]*applicablePage, 0, len(object.Sheets))}
		for _, sheet := range object.Sheets {
			active.Sheets = append(active.Sheets, applicable(sheet, sheetGuides))
		}
		all = append(all, active)
	}
	current := all[batch.Selected]
	sheets := make([]*applicablePage, 0)
	for _, object := range all {
		for _, sheet := range object.Sheets {
			if pageStarted(sheet.Values, sheet.Pending) {
				sheets = append(sheets, sheet)
			}
		}
	}
	numbered := make(map[string]string)
	objects := make([]*applicableObject, 0)
	for _, object := range all {
		started := pageStarted(object.Page.Values, object.Page.Pending)
		for _, sheet := range object.Sheets {
			if pageStarted(sheet.Values, sheet.Pending) {
				started = true
			}
		}
		if started {
			objects = append(objects, object)
		}
	}
	technology := make([]*applicableObject, 0)
	submissions := make([]*applicableObject, 0)
	hasConditionalSubmissionIndex := false
	for _, guide := range guides {
		if guide.FieldID == "form_t5_index" && guide.ShowWhen != nil {
			hasConditionalSubmissionIndex = true
		}
	}
	for _, object := range objects {
		values := object.Page.Values
		if trimJS(values["form_t2_03_technology"]) != "" {
			technology = append(technology, object)
		} else {
			for id, value := range values {
				if technologyUsedRE.MatchString(id) && value == "是" {
					technology = append(technology, object)
					break
				}
			}
		}
		if hasConditionalSubmissionIndex {
			if !object.Page.Inactive["form_t5_index"] {
				submissions = append(submissions, object)
			}
			continue
		}
		level := values["form_t3_03_level"]
		if level == "" {
			level = values["report_conclusion_level"]
		}
		if level == "" {
			level = values["report_summary_level"]
		}
		if level != "" {
			if level == "第三级" || level == "第四级" || level == "第五级" {
				submissions = append(submissions, object)
			}
			continue
		}
		for id, value := range values {
			if submissionProvidedRE.MatchString(id) && value == "有" {
				submissions = append(submissions, object)
				break
			}
		}
	}
	for _, group := range []struct {
		suffix string
		list   []*applicableObject
	}{
		{"t2", objects}, {"t3", objects}, {"t4", technology}, {"t5", submissions},
	} {
		position := indexOfObject(group.list, current)
		if position < 0 {
			continue
		}
		numbered["form_"+group.suffix+"_index"] = strconv.Itoa(position + 1)
		numbered["form_"+group.suffix+"_total"] = strconv.Itoa(len(group.list))
	}
	filled := make([]*applicablePage, 0)
	for _, sheet := range current.Sheets {
		if pageStarted(sheet.Values, sheet.Pending) {
			filled = append(filled, sheet)
		}
	}
	selected := filled
	if len(selected) == 0 {
		selected = []*applicablePage{current.Sheets[current.Current]}
	}
	originalObject := batch.Objects[batch.Selected]
	wordDetails := applicableDetails(originalObject.WordDetails, guides, current.Page.Values)
	pages := make([]numberedPage, 0, len(selected))
	for index, page := range selected {
		globalIndex := indexOfPage(sheets, page)
		values := cloneStringMap(page.Values)
		if globalIndex >= 0 {
			values["form_t6_index"] = strconv.Itoa(globalIndex + 1)
			values["form_t6_total"] = strconv.Itoa(len(sheets))
		}
		item := numberedPage{Slot: indexOfPage(current.Sheets, page), Values: values}
		if index == 0 {
			item.Values = mergeStringMaps(shared.Values, current.Page.Values, numbered, values)
			item.Pending = mergePendingMaps(shared.Pending, current.Page.Pending, page.Pending)
			if len(wordDetails) > 0 {
				item.WordDetails = cloneStringMap(wordDetails)
			}
		} else {
			item.Pending = clonePending(page.Pending)
		}
		pages = append(pages, item)
	}
	return pages, nil
}

// generatedPacket 是预检/导出的公共中间值，序列化时再按各自助手契约裁剪可选字段。
type generatedPacket struct {
	WordDetails map[string]string
	FieldValues map[string]string
	Additional  []map[string]string
	FormFormat  string
	ProofImages map[string]string
}

type preflightRequestWire struct {
	FieldValues          map[string]string   `json:"fieldValues"`
	AdditionalDataSheets []map[string]string `json:"additionalDataSheets,omitempty"`
}

type exportRequestWire struct {
	WordDetails          map[string]string   `json:"wordDetails,omitempty"`
	FieldValues          map[string]string   `json:"fieldValues"`
	AdditionalDataSheets []map[string]string `json:"additionalDataSheets,omitempty"`
	FormFormat           string              `json:"formFormat"`
	ProofImages          map[string]string   `json:"proofImages"`
}

func jsNumberGreaterThanOne(text string) bool {
	trimmed := trimJS(text)
	if trimmed == "" {
		return false
	}
	value, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(value) {
		return false
	}
	return value > 1
}

// packet 与旧 batch.ts packet 同序处理：按张排除已接受跳过项、证明图分流、版式及互联备注的适用性。
func packet(pages []numberedPage, skip []skipItem, download bool) (generatedPacket, error) {
	if len(pages) == 0 {
		return generatedPacket{}, errInvalidDraftContent
	}
	copies := make([]map[string]string, len(pages))
	for index := range pages {
		copies[index] = cloneStringMap(pages[index].Values)
	}
	for _, item := range skip {
		if item.SheetIndex < 0 || item.SheetIndex >= len(copies) {
			return generatedPacket{}, errInvalidDraftContent
		}
		delete(copies[item.SheetIndex], item.FieldID)
	}
	fieldValues := copies[0]
	var additional []map[string]string
	if len(copies) > 1 {
		additional = copies[1:]
	}
	proofImages := make(map[string]string)
	for _, id := range proofFieldIDs {
		raw := fieldValues[id]
		if download && raw != "" && proofDataRE.MatchString(raw) {
			proofImages[id] = raw
		}
		delete(fieldValues, id)
	}
	wordDetails := make(map[string]string)
	if download {
		wordDetails = cloneStringMap(pages[0].WordDetails)
	}
	if jsNumberGreaterThanOne(fieldValues["form_t2_total"]) {
		delete(wordDetails, wordFormLayout)
	}
	if fieldValues[wordLinksID] == "" {
		for id := range wordDetails {
			if wordNoteIDRE.MatchString(id) {
				delete(wordDetails, id)
			}
		}
	}
	result := generatedPacket{FieldValues: fieldValues, Additional: additional, WordDetails: wordDetails, ProofImages: proofImages}
	if download {
		result.FormFormat = "doc+docx"
	}
	return result, nil
}

func (packet generatedPacket) preflightBody() ([]byte, error) {
	return json.Marshal(preflightRequestWire{FieldValues: packet.FieldValues, AdditionalDataSheets: packet.Additional})
}

func (packet generatedPacket) exportBody() ([]byte, error) {
	proofImages := packet.ProofImages
	if proofImages == nil {
		proofImages = make(map[string]string)
	}
	return json.Marshal(exportRequestWire{
		WordDetails: packet.WordDetails, FieldValues: packet.FieldValues, AdditionalDataSheets: packet.Additional,
		FormFormat: packet.FormFormat, ProofImages: proofImages,
	})
}
