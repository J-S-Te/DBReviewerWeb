package audittrail

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"grade-business/internal/httpx"
)

const auditExportMaxRows = 10000

var errAuditExportLimit = errors.New("audit export row limit exceeded")

var auditOutcomeLabels = map[string]string{"success": "成功", "failure": "失败", "denied": "拒绝"}
var auditDeviceLabels = map[string]string{"pc": "PC", "mobile": "手机", "tablet": "平板", "bot": "机器人", "unknown": "未知"}

// handleExport 用途 校验统一审计导出条件并返回结果。
// 参数 w 为响应，r 为携带访问范围与筛选条件的请求。
// 返回值 无，参数或读取异常通过 HTTP 状态和提示返回。
func (s *Service) handleExport(w http.ResponseWriter, r *http.Request) {
	filters, err := parseActivityFilter(r.URL.RawQuery, false)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid_input", "请核对审计筛选条件，编号和关键词各不超过 120 个字符。")
		return
	}
	filters.limit = auditExportMaxRows
	err = httpx.DownloadCSV(w, r, "审计日志.csv", func(ctx context.Context, dst io.Writer) error {
		return s.writeActivityExport(ctx, dst, filters)
	})
	if errors.Is(err, errAuditExportLimit) {
		httpx.Error(w, http.StatusUnprocessableEntity, "export_limit_exceeded",
			fmt.Sprintf("导出结果超过 %d 条，请缩小筛选范围后重试。", auditExportMaxRows))
		return
	}
	if err != nil {
		slog.Error("系统审计导出失败", "error_type", fmt.Sprintf("%T", err))
		httpx.Error(w, http.StatusInternalServerError, "internal_error", "暂时无法导出审计日志，请稍后重试。")
	}
}

// writeActivityExport 用途 使用列表筛选与排序生成完整审计文件。
// 参数 ctx 为访问上下文，dst 为输出流，filters 为已应用的筛选。
// 返回值 超出上限、查询或写入失败时返回错误。
func (s *Service) writeActivityExport(ctx context.Context, dst io.Writer, filters activityFilter) error {
	result, err := s.listActivity(ctx, filters)
	if err != nil {
		return err
	}
	if result.NextCursor != "" {
		return errAuditExportLimit
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return err
	}
	if _, err := io.WriteString(dst, "\ufeff"); err != nil {
		return err
	}
	writer := csv.NewWriter(dst)
	if err := writer.Write([]string{"操作人", "操作事件", "成功与否", "发生时间", "登录时间", "登出时间",
		"登录真实IP", "浏览器型号", "操作系统", "登录终端", "HTTP方法", "路由", "状态码",
		"业务类型", "办件编号", "关联备案编号", "业务对象", "单位名称"}); err != nil {
		return err
	}
	for _, item := range result.Items {
		if err := writer.Write(activityCSVRow(item, location)); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

// activityCSVRow 用途 将审计及关联业务信息安全转换为 CSV 行。
// 参数 item 为一条活动，location 为时间展示时区。
// 返回值 与表头同序且已防护公式注入的单元格。
func activityCSVRow(item activityItem, location *time.Location) []string {
	logout := ""
	if item.LogoutAt != nil {
		logout = item.LogoutAt.In(location).Format("2006-01-02 15:04:05")
	}
	status := ""
	if item.StatusCode != 0 {
		status = fmt.Sprintf("%d", item.StatusCode)
	}
	return []string{
		httpx.CSVText(item.Operator), httpx.CSVText(item.ActionLabel),
		httpx.CSVText(auditOutcomeLabels[item.Outcome]),
		item.OccurredAt.In(location).Format("2006-01-02 15:04:05"),
		item.LoginAt.In(location).Format("2006-01-02 15:04:05"), logout,
		httpx.CSVText(item.SourceIP), httpx.CSVText(item.Browser), httpx.CSVText(item.OS),
		httpx.CSVText(auditDeviceLabels[item.DeviceType]), httpx.CSVText(item.Method),
		httpx.CSVText(item.RoutePattern), status,
		httpx.CSVText(businessLabels[item.BusinessType]), httpx.CSVText(item.CaseNumber),
		httpx.CSVText(item.FilingNumber), httpx.CSVText(item.ObjectName), httpx.CSVText(item.OrganizationName),
	}
}
