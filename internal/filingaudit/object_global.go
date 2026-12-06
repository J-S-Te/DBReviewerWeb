package filingaudit

import "strings"

// globalPublicFields 是可跨对象共享的公共单位信息字段。
var globalPublicFields = []string{"单位名称", "统一社会信用代码", "行政区划", "隶属关系", "单位类型", "行业类别"}

// globalPublicSource 用途 判断来源是否为公共单位信息，协议对象标识应标 GLOBAL。
func globalPublicSource(source preparedSource) bool {
	text := comparable(source.Prompt.Text)
	return text != "" && containsOne(text, globalPublicFields)
}

// globalPublicEvidence 用途 判断引文是否落在公共单位信息字段，终审/问题卡不按对象丢弃。
func globalPublicEvidence(ref Evidence) bool {
	text := comparable(ref.Quote + " " + ref.Location)
	return text != "" && containsOne(text, globalPublicFields)
}

// markSourceObjectID 用途 为来源写协议级对象标识，公共单位信息统一标 GLOBAL。
func markSourceObjectID(source *preparedSource, objectID string) {
	if objectID == "" {
		return
	}
	if globalPublicSource(*source) {
		source.Prompt.ObjectID = "GLOBAL"
		return
	}
	source.Prompt.ObjectID = objectID
}

// isGlobalObjectID 用途 判断对象标识是否为公共 GLOBAL。
func isGlobalObjectID(id string) bool {
	return strings.EqualFold(strings.TrimSpace(id), "GLOBAL")
}

// filterCitationsByObject 用途 在回包校验前按来源对象过滤引文，任意越对象引用即判违约。
// 参数 subject 为发现对象标识，citations 为模型原始引文，index 为请求来源。
// 返回值 保留的引文及是否发生越对象引用；对象无法识别时原样返回。
func filterCitationsByObject(subject string, citations []aiCitation, index map[string]preparedSource) ([]aiCitation, bool) {
	keys := make(map[string]string, len(index))
	for _, source := range index {
		if source.Prompt.ObjectID != "" {
			keys[source.Prompt.ID] = source.Prompt.ObjectID
		}
	}
	if len(keys) == 0 {
		return citations, false
	}
	subjectKey := objectKeyForSubject(subject, keys)
	if subjectKey == "" {
		return citations, false
	}
	kept := make([]aiCitation, 0, len(citations))
	crossObject := false
	for _, citation := range citations {
		key := keys[citation.SourceID]
		if key == "" || key == subjectKey || isGlobalObjectID(key) {
			kept = append(kept, citation)
			continue
		}
		crossObject = true
	}
	return kept, crossObject
}
