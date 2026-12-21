package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"grade-business/internal/filingassistant"
	"grade-business/migrations"
)

// encryptFilingData 在维护窗口按批转换旧明文；仅使用填报域独立密钥，与个人号码密钥互不复用。
func encryptFilingData(ctx context.Context) error {
	protector, err := filingassistant.LoadEncryptionProtectorFromEnv()
	if err != nil {
		return err
	}
	if protector == nil {
		return errors.New("维护命令需要同时配置填报任务加密 RSA 私钥文件和索引密钥文件")
	}
	dsn := strings.TrimSpace(os.Getenv("GRADE_BUSINESS_DSN"))
	if dsn == "" {
		return errors.New("请配置目标数据库 GRADE_BUSINESS_DSN")
	}
	pool, err := connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	bounded, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if err := migrations.Verify(bounded, pool); err != nil {
		return errors.New("目标数据库结构未就绪，请先执行 migrate")
	}
	state, err := filingassistant.EnsureFilingEncryptionKey(bounded, pool, protector, true)
	if err != nil {
		return err
	}
	slog.Info("填报加密key-check已通过", "state", state)
	report, err := filingassistant.EncryptStoredFilingData(bounded, pool, protector)
	if err != nil {
		slog.Error("填报任务加密回填失败", "error_type", fmt.Sprintf("%T", err))
		return errors.New("填报任务加密回填未全部完成，已提交批次保持加密、失败批次保留旧明文；核对密钥与数据后可重试")
	}
	slog.Info("填报任务加密回填完成", "tasks", report.Tasks, "revisions", report.Revisions, "imports", report.Imports, "applications", report.Applications, "deepChecks", report.DeepChecks, "handoffs", report.Handoffs, "exportArchives", report.ExportArchives)
	return nil
}

// initFilingEncryptionKeyCheck 显式初始化/验证DB key-check，不执行回填；已有密文但无check时fail-closed拒绝盲登记。
func initFilingEncryptionKeyCheck(ctx context.Context) error {
	protector, err := filingassistant.LoadEncryptionProtectorFromEnv()
	if err != nil {
		return err
	}
	if protector == nil {
		return errors.New("初始化填报加密key-check需要同时配置填报任务加密RSA私钥文件和索引密钥文件")
	}
	dsn := strings.TrimSpace(os.Getenv("GRADE_BUSINESS_DSN"))
	if dsn == "" {
		return errors.New("请配置目标数据库 GRADE_BUSINESS_DSN")
	}
	pool, err := connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	bounded, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := migrations.Verify(bounded, pool); err != nil {
		return errors.New("目标数据库结构未就绪，请先执行 migrate")
	}
	state, err := filingassistant.EnsureFilingEncryptionKey(bounded, pool, protector, true)
	if err != nil {
		return err
	}
	slog.Info("填报加密key-check已就绪", "state", state)
	return nil
}
