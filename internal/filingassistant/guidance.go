package filingassistant

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"unicode/utf16"
)

const (
	guidanceTurnContract = "guidance-turn.v1"
	guidanceStateVersion = 1
	guidanceMaxStep      = 5
	guidanceStateKey     = "_guidanceState"
)

// guidanceTurnRequest 是平台从已提交任务快照构造的只读状态；不携带guides、规则或客户端草稿。
type guidanceTurnRequest struct {
	Values      map[string]string `json:"values,omitempty"`
	Answers     map[string]string `json:"answers,omitempty"`
	Answered    []string          `json:"answered,omitempty"`
	Deferred    []string          `json:"deferred,omitempty"`
	ObjectIndex *int              `json:"objectIndex,omitempty"`
}

type guidanceQuestion struct {
	QuestionID    string   `json:"questionId"`
	FieldID       string   `json:"fieldId"`
	Stage         int      `json:"stage"`
	StageLabel    string   `json:"stageLabel"`
	Section       string   `json:"section"`
	Prompt        string   `json:"prompt"`
	Reason        string   `json:"reason"`
	ReasonMessage string   `json:"reasonMessage"`
	Priority      int      `json:"priority"`
	Required      bool     `json:"required"`
	FactKey       string   `json:"factKey,omitempty"`
	Options       []string `json:"options,omitempty"`
	Codes         []string `json:"codes,omitempty"`
	State         string   `json:"state"`
	Answered      bool     `json:"answered"`
	Deferred      bool     `json:"deferred"`
}

type guidanceCounts struct {
	Applicable int `json:"applicable"`
	Pending    int `json:"pending"`
	Answered   int `json:"answered"`
	Deferred   int `json:"deferred"`
	Urgent     int `json:"urgent"`
	Required   int `json:"required"`
	Optional   int `json:"optional"`
}

type guidanceTurnResponse struct {
	ContractVersion string             `json:"contractVersion"`
	GuideVersion    string             `json:"guideVersion"`
	GuidanceVersion string             `json:"guidanceVersion"`
	ResourceVersion string             `json:"resourceVersion"`
	ObjectIndex     *int               `json:"objectIndex,omitempty"`
	Questions       []guidanceQuestion `json:"questions"`
	Answered        []guidanceQuestion `json:"answered"`
	Deferred        []guidanceQuestion `json:"deferred"`
	Counts          guidanceCounts     `json:"counts"`
}

// guidanceTurnView 是平台稳定响应：附任务快照身份，不附草稿状态或任何回写内容。
type guidanceTurnView struct {
	TaskID          string             `json:"taskId"`
	Revision        int64              `json:"revision"`
	ObjectIndex     int                `json:"objectIndex"`
	ContractVersion string             `json:"contractVersion"`
	GuideVersion    string             `json:"guideVersion"`
	GuidanceVersion string             `json:"guidanceVersion"`
	ResourceVersion string             `json:"resourceVersion"`
	Questions       []guidanceQuestion `json:"questions"`
	Answered        []guidanceQuestion `json:"answered"`
	Deferred        []guidanceQuestion `json:"deferred"`
	Counts          guidanceCounts     `json:"counts"`
}

type guidanceExtraction struct {
	Answers  map[string]string
	Answered []string
	Deferred []string
}

func newGuidanceExtraction() guidanceExtraction {
	return guidanceExtraction{Answers: map[string]string{}, Answered: []string{}, Deferred: []string{}}
}

type signedGuide struct {
	FieldID       string          `json:"fieldId"`
	DocType       string          `json:"docType"`
	Section       string          `json:"section"`
	ValidatorRule guideRule       `json:"validatorRule"`
	ShowWhen      *guideCondition `json:"showWhen"`
	Fact          string          `json:"fact"`
	ContextFields []string        `json:"contextFields"`
	HowToFill     string          `json:"howToFill"`
}

// guidanceGuideSignature 复现 web guidanceState.ts 的 guideSignature：固定属性顺序、缺省归一、无HTML转义、UTF-16码元FNV混合。
func guidanceGuideSignature(guides []assistantGuide) (string, error) {
	signed := make([]signedGuide, 0, len(guides))
	for _, guide := range guides {
		contextFields := guide.ContextFields
		if contextFields == nil {
			contextFields = []string{}
		}
		signed = append(signed, signedGuide{FieldID: guide.FieldID, DocType: guide.DocType, Section: guide.Section, ValidatorRule: guide.ValidatorRule, ShowWhen: guide.ShowWhen, Fact: guide.Fact, ContextFields: contextFields, HowToFill: guide.HowToFill})
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(signed); err != nil {
		return "", err
	}
	text := strings.TrimSuffix(buffer.String(), "\n")
	var a uint32 = 0x811c9dc5
	var b uint32 = 0x9e3779b9
	for _, code := range utf16.Encode([]rune(text)) {
		a = (a ^ uint32(code)) * 0x01000193
		b = (b ^ uint32(code)) * 0x85ebca6b
		b = (b << 13) | (b >> 19)
	}
	return fmt.Sprintf("%08x%08x", a, b), nil
}

// extractGuidanceDraft 仅从当前对象已存逻辑字段 _guidanceState 读取 v1 草稿；任何损坏/版本/归属/对象/表六/签名不符均整体按空，不影响正式values。
// answers是未确认草稿；answered仅由有效answers键派生，adopted已采纳字段只体现在正式values中，不作为草稿回答发送。
func extractGuidanceDraft(raw, taskID string, objectIndex, sheetIndex int, guides []assistantGuide, signature string) guidanceExtraction {
	empty := newGuidanceExtraction()
	if raw == "" {
		return empty
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return empty
	}
	root, ok := value.(map[string]any)
	if !ok {
		return empty
	}
	if version, ok := root["version"].(float64); !ok || version != guidanceStateVersion {
		return empty
	}
	if savedTask, ok := root["taskId"].(string); !ok || taskID == "" || savedTask != taskID {
		return empty
	}
	if savedObject, ok := guidanceJSONInteger(root["objectIndex"]); !ok || savedObject != objectIndex {
		return empty
	}
	if savedSheet, ok := guidanceJSONInteger(root["sheetIndex"]); !ok || savedSheet != sheetIndex {
		return empty
	}
	if savedSignature, ok := root["guideSignature"].(string); !ok || savedSignature == "" || savedSignature != signature {
		return empty
	}
	if step, ok := guidanceJSONInteger(root["step"]); !ok || step < 0 || step > guidanceMaxStep {
		return empty
	}
	answersAny, ok := root["answers"].(map[string]any)
	if !ok {
		return empty
	}
	sourcesAny, ok := root["sources"].(map[string]any)
	if !ok {
		return empty
	}
	basisAny, ok := root["basis"].(map[string]any)
	if !ok {
		return empty
	}
	adoptedAny, ok := root["adopted"].(map[string]any)
	if !ok {
		return empty
	}
	deferredAny, ok := root["deferred"].(map[string]any)
	if !ok {
		return empty
	}
	allowed := make(map[string]struct{}, len(guides))
	for _, guide := range guides {
		allowed[guide.FieldID] = struct{}{}
	}
	answers := make(map[string]string, len(answersAny))
	for id, rawAnswer := range answersAny {
		if _, ok := allowed[id]; !ok {
			return empty
		}
		answer, ok := rawAnswer.(string)
		if !ok || strings.TrimSpace(answer) == "" {
			return empty
		}
		if _, ok := sourcesAny[id].(string); !ok {
			return empty
		}
		if _, ok := basisAny[id].(string); !ok {
			return empty
		}
		answers[id] = answer
	}
	for id, rawSource := range sourcesAny {
		if _, inAnswers := answers[id]; !inAnswers {
			return empty
		}
		if _, ok := rawSource.(string); !ok {
			return empty
		}
	}
	for id, rawBasis := range basisAny {
		if _, inAnswers := answers[id]; !inAnswers {
			return empty
		}
		if _, ok := rawBasis.(string); !ok {
			return empty
		}
	}
	for id, rawAdopted := range adoptedAny {
		if _, ok := allowed[id]; !ok {
			return empty
		}
		answer, ok := rawAdopted.(string)
		if !ok || strings.TrimSpace(answer) == "" {
			return empty
		}
		if _, inAnswers := answers[id]; inAnswers {
			return empty
		}
	}
	deferredKeys := make([]string, 0, len(deferredAny))
	for id, rawEntry := range deferredAny {
		if _, ok := allowed[id]; !ok {
			return empty
		}
		if _, inAnswers := answers[id]; inAnswers {
			return empty
		}
		if _, adopted := adoptedAny[id]; adopted {
			return empty
		}
		entry, ok := rawEntry.(map[string]any)
		if !ok {
			return empty
		}
		reason, ok := entry["reason"].(string)
		if !ok || (reason != "later" && reason != "unclear") {
			return empty
		}
		if _, ok := entry["basis"].(string); !ok {
			return empty
		}
		deferredKeys = append(deferredKeys, id)
	}
	answeredKeys := make([]string, 0, len(answers))
	for id := range answers {
		answeredKeys = append(answeredKeys, id)
	}
	sort.Strings(answeredKeys)
	sort.Strings(deferredKeys)
	return guidanceExtraction{Answers: answers, Answered: answeredKeys, Deferred: deferredKeys}
}

func guidanceJSONInteger(value any) (int, bool) {
	number, ok := value.(float64)
	if !ok || math.IsNaN(number) || math.IsInf(number, 0) || math.Trunc(number) != number || number < math.MinInt32 || number > math.MaxInt32 {
		return 0, false
	}
	return int(number), true
}

// buildGuidanceValues 对齐工作台当前values：共享普通字段→所选对象普通字段→该对象当前表六普通字段，只取固定guides白名单并排除平台自动编号及保留状态。
func buildGuidanceValues(guides []assistantGuide, decodedShared, decodedObject, decodedSheet map[string]string) map[string]string {
	allowed := make(map[string]struct{}, len(guides))
	for _, guide := range guides {
		allowed[guide.FieldID] = struct{}{}
	}
	values := make(map[string]string)
	merge := func(source map[string]string) {
		for id, value := range ordinaryValues(source) {
			if _, ok := allowed[id]; !ok || automaticFieldRE.MatchString(id) {
				continue
			}
			values[id] = value
		}
	}
	merge(decodedShared)
	merge(decodedObject)
	if decodedSheet != nil {
		merge(decodedSheet)
	}
	return values
}

func plainTextVersion(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= 256 && !strings.ContainsAny(value, "\x00\r\n")
}

func validGuidanceQuestion(q guidanceQuestion, expectedState string, allowed map[string]struct{}) bool {
	if _, ok := allowed[q.FieldID]; !ok || strings.TrimSpace(q.QuestionID) == "" || len(q.QuestionID) > 512 || strings.ContainsAny(q.QuestionID, "\x00\r\n") {
		return false
	}
	if q.Stage < 0 || q.Stage > 4 || strings.TrimSpace(q.StageLabel) == "" || len(q.StageLabel) > 256 || strings.ContainsRune(q.StageLabel, '\x00') {
		return false
	}
	if len(q.Section) > 512 || strings.ContainsRune(q.Section, '\x00') || strings.TrimSpace(q.Prompt) == "" || len(q.Prompt) > 4096 || strings.TrimSpace(q.ReasonMessage) == "" || len(q.ReasonMessage) > 4096 {
		return false
	}
	if q.FactKey != "" && !guideFactRE.MatchString(q.FactKey) {
		return false
	}
	for _, option := range q.Options {
		if option == "" || len(option) > 1024 {
			return false
		}
	}
	for _, code := range q.Codes {
		if len(code) > 256 {
			return false
		}
	}
	if q.State != expectedState {
		return false
	}
	switch expectedState {
	case "pending":
		if q.Answered || q.Deferred {
			return false
		}
		switch q.Reason {
		case "same_fact_conflict", "answer_changed", "basis_missing":
			if q.Priority != 1 {
				return false
			}
		case "required_missing":
			if q.Priority != 2 {
				return false
			}
		case "optional_missing":
			if q.Priority != 3 {
				return false
			}
		default:
			return false
		}
	case "answered":
		if !q.Answered || q.Deferred || q.Reason != "answered" || q.Priority != 0 {
			return false
		}
	case "deferred":
		if q.Answered || !q.Deferred || q.Reason != "deferred" || q.Priority != 0 {
			return false
		}
	default:
		return false
	}
	return true
}

// validateGuidanceTurnResponse 校验固定资源版本计划的结构、分区、计数与字段边界；任何异常协议均不直接透传给前端。
func validateGuidanceTurnResponse(response guidanceTurnResponse, resourceVersion string, objectIndex int, guides []assistantGuide) error {
	if response.ContractVersion != guidanceTurnContract || !plainTextVersion(response.GuideVersion) || !plainTextVersion(response.GuidanceVersion) || response.ResourceVersion != resourceVersion || response.ObjectIndex == nil || *response.ObjectIndex != objectIndex {
		return errAssistantProtocol
	}
	if response.Questions == nil || response.Answered == nil || response.Deferred == nil {
		return errAssistantProtocol
	}
	allowed := make(map[string]struct{}, len(guides))
	for _, guide := range guides {
		allowed[guide.FieldID] = struct{}{}
	}
	seenQuestions := make(map[string]struct{})
	seenFields := make(map[string]struct{})
	checkList := func(items []guidanceQuestion, state string) bool {
		for _, question := range items {
			if !validGuidanceQuestion(question, state, allowed) {
				return false
			}
			if _, exists := seenQuestions[question.QuestionID]; exists {
				return false
			}
			if _, exists := seenFields[question.FieldID]; exists {
				return false
			}
			seenQuestions[question.QuestionID] = struct{}{}
			seenFields[question.FieldID] = struct{}{}
		}
		return true
	}
	if !checkList(response.Questions, "pending") || !checkList(response.Answered, "answered") || !checkList(response.Deferred, "deferred") {
		return errAssistantProtocol
	}
	for index := 1; index < len(response.Questions); index++ {
		if response.Questions[index].Priority < response.Questions[index-1].Priority {
			return errAssistantProtocol
		}
	}
	counts := response.Counts
	if counts.Applicable < 0 || counts.Pending < 0 || counts.Answered < 0 || counts.Deferred < 0 || counts.Urgent < 0 || counts.Required < 0 || counts.Optional < 0 {
		return errAssistantProtocol
	}
	if counts.Applicable != len(response.Questions)+len(response.Answered)+len(response.Deferred) || counts.Pending != len(response.Questions) || counts.Answered != len(response.Answered) || counts.Deferred != len(response.Deferred) {
		return errAssistantProtocol
	}
	urgent, required, optional := 0, 0, 0
	for _, question := range response.Questions {
		switch question.Priority {
		case 1:
			urgent++
		case 2:
			required++
		case 3:
			optional++
		}
	}
	if counts.Urgent != urgent || counts.Required != required || counts.Optional != optional {
		return errAssistantProtocol
	}
	return nil
}

func decodeGuidanceTurnResponse(data []byte) (guidanceTurnResponse, error) {
	var response guidanceTurnResponse
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&response); err != nil {
		return guidanceTurnResponse{}, errAssistantProtocol
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return guidanceTurnResponse{}, errAssistantProtocol
	}
	return response, nil
}
