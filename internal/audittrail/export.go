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

// handleExport 按当前审计筛选下载 CSV，生成方式和列表查询共用同一份数据条件。
func (s *Service) handleExport(w http.ResponseWriter, r *http.Request) {
	filters, err := parseActivityFilter(r.URL.RawQuery, false)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid_input", "请核对审计类别、结果和关键词。")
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

// writeActivityExport 使用与列表一致的排序输出审计活动；超出上限时拒绝半份文件。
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
		"登录真实IP", "浏览器型号", "操作系统", "登录终端", "HTTP方法", "路由", "状态码"}); err != nil {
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

// activityCSVRow 将一条活动转换为 CSV 单元格，并保护由用户输入产生的文本。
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
	}
}
