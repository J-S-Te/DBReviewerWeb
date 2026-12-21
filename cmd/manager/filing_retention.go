package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"grade-business/internal/filingassistant"
	"grade-business/migrations"
)

// filingRetention 默认dry-run打印到期统计；只有显式--apply才归档180天无活动的active任务，没有删除开关。
func filingRetention(ctx context.Context, args []string) error {
	apply, err := parseFilingRetentionArgs(args)
	if err != nil {
		return err
	}
	dsn := strings.TrimSpace(os.Getenv("GRADE_BUSINESS_DSN"))
	if dsn == "" {
		return errors.New("请配置目标业务库 GRADE_BUSINESS_DSN")
	}
	pool, err := connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	bounded, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := migrations.Verify(bounded, pool); err != nil {
		return errors.New("目标数据库结构未就绪，请先执行 migrate")
	}
	report, err := filingassistant.RunFilingRetention(bounded, pool, apply)
	if err != nil {
		return errors.New("保留归档/统计执行失败，事务未确认提交；请核对数据库迁移与日志后重试，未执行任何删除")
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(report)
}

func parseFilingRetentionArgs(args []string) (bool, error) {
	apply := false
	for _, arg := range args {
		switch arg {
		case "--apply":
			if apply {
				return false, errors.New("filing-retention --apply 只能指定一次")
			}
			apply = true
		default:
			return false, errors.New("用法: manager filing-retention [--apply]；默认dry-run，不支持删除或自定义时间参数")
		}
	}
	return apply, nil
}
