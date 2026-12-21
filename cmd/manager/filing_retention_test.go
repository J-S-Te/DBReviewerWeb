package main

import (
	"context"
	"testing"
)

func TestFilingRetentionCommandArgumentsDefaultDryRun(t *testing.T) {
	if apply, err := parseFilingRetentionArgs(nil); err != nil || apply {
		t.Fatalf("默认必须dry-run: apply=%v err=%v", apply, err)
	}
	if apply, err := parseFilingRetentionArgs([]string{"--apply"}); err != nil || !apply {
		t.Fatalf("--apply应显式启用归档: apply=%v err=%v", apply, err)
	}
	for _, args := range [][]string{{"--apply", "--apply"}, {"--apply=true"}, {"--delete"}, {"--now", "2026-01-01"}, {"extra"}, {"--apply", "--prune"}} {
		if _, err := parseFilingRetentionArgs(args); err == nil {
			t.Fatalf("不支持的参数应拒绝: %v", args)
		}
	}
	// 参数校验先于数据库连接，未知/重复参数不会触发任何数据库或删除动作。
	for _, args := range [][]string{{"filing-retention", "--delete"}, {"filing-retention", "--apply", "--apply"}, {"filing-retention", "--now"}} {
		if err := runManager(context.Background(), args); err == nil {
			t.Fatalf("非法filing-retention参数应失败: %v", args)
		}
	}
}
