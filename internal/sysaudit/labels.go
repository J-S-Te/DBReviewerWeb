package sysaudit

import (
	"strings"

	"grade-business/internal/access"
)

var authActionLabels = map[string]string{
	"login": "登录", "login_failed": "登录失败", "login_throttled": "登录尝试限流",
	"logout": "退出登录", "password_changed": "修改密码", "password_change_failed": "修改密码失败",
	"password_change_throttled": "修改密码限流", "denied": "访问拒绝",
	"account_provisioned": "开通账号", "account_disabled": "停用账号", "account_enabled": "启用账号",
	"account_validity_updated":        "更新账号有效期",
	"operator_registration_submitted": "提交运营单位注册",
	"operator_registration_approved":  "通过运营单位注册",
	"operator_registration_rejected":  "驳回运营单位注册",
}

func authActionLabel(event string) string {
	if label := authActionLabels[event]; label != "" {
		return label
	}
	return event
}

type operationResource struct{ prefix, label string }

// 最长前缀优先，避免备案与备案申请等前缀互相吞掉。
var operationResources = []operationResource{
	{"/api/v1/filing-applications", "备案申请"},
	{"/api/v1/implementations", "实施报备"},
	{"/api/v1/remediations", "整改规划"},
	{"/api/v1/supervisions", "监督检查"},
	{"/api/v1/material-expiries", "材料到期"},
	{"/api/v1/assessment-dues", "测评到期"},
	{"/api/v1/institution-accounts", "机构用户"},
	{"/api/v1/operator-registrations", "注册审核"},
	{"/api/v1/workday-calendar", "工作日历"},
	{"/api/v1/screen-watermark", "屏幕水印"},
	{"/api/v1/tag-catalog", "标签目录"},
	{"/api/v1/publications", "信息发布"},
	{"/api/v1/filings", "备案"},
	{"/api/v1/reports", "测评报告"},
	{"/api/v1/directory", "机构与单位"},
	{"/api/v1/hazards", "隐患台账"},
	{"/api/v1/alerts", "站内预警"},
	{"/api/v1/knowledge", "知识库"},
	{"/api/v1/dashboard", "驾驶舱"},
	{"/api/v1/audit", "审计日志"},
	{"/api/v1/archives", "档案"},
	{"/api/v1/admin/users", "用户管理"},
	{"/api/v1/admin/dataset", "AI 数据中心"},
	{"/api/v1/admin/benchmark-samples", "纠偏样本"},
	{"/api/v1/institution", "机构业务"},
	{"/api/v1/operator", "运营者业务"},
}

// OperationLabel 用途 将已验证的路由模式转换成审计列表的操作名称。
// 参数 method 为请求方法，pattern 为已匹配路由。
// 返回值 操作名称。
func OperationLabel(method, pattern string) string {
	switch pattern {
	case access.AssistantKnowledgeAnswers:
		return "查询备案填报知识"
	case access.AssistantKnowledgeFeedback:
		return "提交备案知识反馈"
	case access.AssistantAssist:
		return "备案填报单空 AI 辅助"
	case access.AssistantValidate:
		return "校验备案填报字段"
	case access.AssistantPreflight:
		return "导出前预检备案材料"
	case access.AssistantImport:
		return "识别备案材料"
	case access.AssistantOCR:
		return "识别平台证明"
	case access.AssistantPreview:
		return "预览备案材料"
	case access.AssistantExport:
		return "导出备案填报材料"
	}
	path := strings.TrimSpace(pattern)
	if rest, ok := strings.CutPrefix(path, method+" "); ok {
		path = rest
	}
	if method == "POST" && strings.HasSuffix(path, "/reviews/batch-confirm") {
		return "批量确认常规线下查验"
	}
	for _, item := range operationResources {
		if path == item.prefix || strings.HasPrefix(path, item.prefix+"/") {
			return operationVerb(method, path) + item.label
		}
	}
	return operationVerb(method, path) + "系统操作"
}

// operationVerb 区分写入、导出与普通敏感读取，避免读取审计显示成“操作”。
func operationVerb(method, path string) string {
	if method != "GET" {
		return methodVerb(method)
	}
	if strings.HasSuffix(path, "/export") {
		return "导出"
	}
	return "查看"
}

func methodVerb(method string) string {
	switch method {
	case "POST":
		return "提交"
	case "PUT":
		return "保存"
	case "PATCH":
		return "修改"
	case "DELETE":
		return "删除"
	default:
		return "操作"
	}
}
