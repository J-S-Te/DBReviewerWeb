package access

import "net/http"

// 此组路由没有业务记录 ID，不向独立服务发送组织参数和会话。
const (
	AssistantGuides                     = "GET /api/operator/filing-assistant/guides"
	AssistantResources                  = "GET /api/operator/filing-assistant/resources"
	AssistantFilingTopics               = "GET /api/operator/filing-assistant/knowledge/filing-topics"
	AssistantKnowledgeAnswers           = "POST /api/operator/filing-assistant/knowledge/answers"
	AssistantKnowledgeCitation          = "GET /api/operator/filing-assistant/knowledge/citations/{id}"
	AssistantKnowledgeFeedback          = "POST /api/operator/filing-assistant/knowledge/feedback"
	AssistantValidate                   = "POST /api/operator/filing-assistant/validate"
	AssistantAssist                     = "POST /api/operator/filing-assistant/assist"
	AssistantPreflight                  = "POST /api/operator/filing-assistant/preflight"
	AssistantPreview                    = "POST /api/operator/filing-assistant/preview"
	AssistantImport                     = "POST /api/operator/filing-assistant/import"
	AssistantOCR                        = "POST /api/operator/filing-assistant/ocr"
	AssistantExport                     = "POST /api/operator/filing-assistant/export"
	AssistantTasks                      = "GET /api/operator/filing-assistant/tasks"
	AssistantSubmissionCheck            = "POST /api/operator/filing-assistant/submission-checks"
	AssistantTaskCreate                 = "POST /api/operator/filing-assistant/tasks"
	AssistantTask                       = "GET /api/operator/filing-assistant/tasks/{id}"
	AssistantTaskSave                   = "POST /api/operator/filing-assistant/tasks/{id}/save"
	AssistantTaskVersions               = "GET /api/operator/filing-assistant/tasks/{id}/versions"
	AssistantTaskVersion                = "GET /api/operator/filing-assistant/tasks/{id}/versions/{revision}"
	AssistantTaskRestore                = "POST /api/operator/filing-assistant/tasks/{id}/restore"
	AssistantTaskPreflight              = "POST /api/operator/filing-assistant/tasks/{id}/preflight"
	AssistantTaskExports                = "POST /api/operator/filing-assistant/tasks/{id}/exports"
	AssistantTaskExportDownload         = "GET /api/operator/filing-assistant/tasks/{id}/exports/{checkId}/download"
	AssistantTaskCheck                  = "GET /api/operator/filing-assistant/tasks/{id}/checks/{checkId}"
	AssistantTaskImportCreate           = "POST /api/operator/filing-assistant/tasks/{id}/imports"
	AssistantTaskImportList             = "GET /api/operator/filing-assistant/tasks/{id}/imports"
	AssistantTaskImport                 = "GET /api/operator/filing-assistant/tasks/{id}/imports/{importId}"
	AssistantTaskImportOriginal         = "GET /api/operator/filing-assistant/tasks/{id}/imports/{importId}/original"
	AssistantTaskImportApply            = "POST /api/operator/filing-assistant/tasks/{id}/imports/{importId}/apply"
	AssistantTaskImportUndo             = "POST /api/operator/filing-assistant/tasks/{id}/imports/{importId}/undo"
	AssistantTaskDeepCheckCreate        = "POST /api/operator/filing-assistant/tasks/{id}/deep-checks"
	AssistantTaskDeepCheckList          = "GET /api/operator/filing-assistant/tasks/{id}/deep-checks"
	AssistantTaskDeepCheck              = "GET /api/operator/filing-assistant/tasks/{id}/deep-checks/{checkId}"
	AssistantTaskDeepCheckJobCreate     = "POST /api/operator/filing-assistant/tasks/{id}/deep-check-jobs"
	AssistantTaskDeepCheckJobList       = "GET /api/operator/filing-assistant/tasks/{id}/deep-check-jobs"
	AssistantTaskDeepCheckJob           = "GET /api/operator/filing-assistant/tasks/{id}/deep-check-jobs/{jobId}"
	AssistantTaskDeepCheckJobCancel     = "POST /api/operator/filing-assistant/tasks/{id}/deep-check-jobs/{jobId}/cancel"
	AssistantTaskFormalLinkCreate       = "POST /api/operator/filing-assistant/tasks/{id}/formal-links"
	AssistantTaskFormalLinkList         = "GET /api/operator/filing-assistant/tasks/{id}/formal-links"
	AssistantTaskImportJobCreate        = "POST /api/operator/filing-assistant/tasks/{id}/import-jobs"
	AssistantTaskImportJobList          = "GET /api/operator/filing-assistant/tasks/{id}/import-jobs"
	AssistantTaskImportJob              = "GET /api/operator/filing-assistant/tasks/{id}/import-jobs/{jobId}"
	AssistantTaskImportJobCancel        = "POST /api/operator/filing-assistant/tasks/{id}/import-jobs/{jobId}/cancel"
	AssistantTaskHandoffCreate          = "POST /api/operator/filing-assistant/tasks/{id}/handoffs"
	AssistantTaskHandoff                = "GET /api/operator/filing-assistant/tasks/{id}/handoffs/{handoffId}"
	AssistantTaskFactConfirm            = "POST /api/operator/filing-assistant/tasks/{id}/facts/confirm"
	AssistantTaskRefreshResourceVersion = "POST /api/operator/filing-assistant/tasks/{id}/refresh-resource-version"
	AssistantTaskGuidanceTurn           = "POST /api/operator/filing-assistant/tasks/{id}/guidance/turn"
	AssistantTaskUnarchive              = "POST /api/operator/filing-assistant/tasks/{id}/unarchive"
	AssistantTaskDeepCheckCompare       = "POST /api/operator/filing-assistant/tasks/{id}/deep-checks/compare"
	ExternalProcessingHeader            = "X-Authorize-External-Processing"
)

// 用途 仅识别已登记的填报操作。
// 参数 pattern 为 ServeMux 匹配的完整方法和路径。
// 返回值 是否属于运营者填报助手。
func assistantPattern(pattern string) bool {
	if assistantTaskPattern(pattern) || assistantKnowledgePattern(pattern) {
		return true
	}
	switch pattern {
	case AssistantGuides, AssistantResources, AssistantValidate, AssistantAssist, AssistantPreflight, AssistantExport,
		AssistantPreview, AssistantImport, AssistantOCR:
		return true
	}
	return false
}

// 用途 区分需要账号和单位双重归属的知识查询、回查及反馈。
// 参数 pattern 为平台路由表匹配到的方法与路径。
// 返回值 仅已登记的知识接口返回真。
func assistantKnowledgePattern(pattern string) bool {
	switch pattern {
	case AssistantFilingTopics, AssistantKnowledgeAnswers, AssistantKnowledgeCitation, AssistantKnowledgeFeedback:
		return true
	}
	return false
}

// assistantTaskPattern 用途 仅匹配由平台处理的填报任务与送审件核验。
// 参数 pattern 为已匹配的方法和固定路由。
// 返回值 是否按账号、单位双重归属保护此入口。
func assistantTaskPattern(pattern string) bool {
	switch pattern {
	case AssistantTasks, AssistantSubmissionCheck, AssistantTaskCreate, AssistantTask, AssistantTaskSave,
		AssistantTaskVersions, AssistantTaskVersion, AssistantTaskRestore,
		AssistantTaskPreflight, AssistantTaskExports, AssistantTaskExportDownload, AssistantTaskCheck,
		AssistantTaskImportCreate, AssistantTaskImportList, AssistantTaskImport, AssistantTaskImportOriginal, AssistantTaskImportApply, AssistantTaskImportUndo,
		AssistantTaskDeepCheckCreate, AssistantTaskDeepCheckList, AssistantTaskDeepCheck, AssistantTaskDeepCheckJobCreate, AssistantTaskDeepCheckJobList, AssistantTaskDeepCheckJob, AssistantTaskDeepCheckJobCancel, AssistantTaskFormalLinkCreate, AssistantTaskFormalLinkList, AssistantTaskImportJobCreate, AssistantTaskImportJobList, AssistantTaskImportJob, AssistantTaskImportJobCancel, AssistantTaskHandoffCreate, AssistantTaskHandoff, AssistantTaskFactConfirm, AssistantTaskRefreshResourceVersion, AssistantTaskGuidanceTurn, AssistantTaskUnarchive, AssistantTaskDeepCheckCompare:
		return true
	}
	return false
}

// ExternalConsent 用途 统一预审和填报的显式外发授权语义。
// 参数 input 为授权布尔字面量，未声明时使用空字符串。
// 返回值 是否已同意、授权格式是否合法。未声明视为合法但未同意。
func ExternalConsent(input string) (bool, bool) {
	return input == "true", input == "" || input == "false" || input == "true"
}

// AssistantConsent 用途 确认本次填报文本具有唯一、明确的外发同意记录。
// 参数 r 为已匹配填报操作的请求。
// 返回值 仅单次显式同意为真，不推及其他业务或材料。
func AssistantConsent(r *http.Request) bool {
	values := r.Header.Values(ExternalProcessingHeader)
	if len(values) != 1 {
		return false
	}
	authorized, _ := ExternalConsent(values[0])
	return authorized
}
