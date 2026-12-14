package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestManagerFilingModelChannels 用途 验证平台实际启动入口接入通用模型且保留图像授权边界。
// 参数 t 为测试上下文，只读取配置，不连接业务库或外部模型。
// 返回值 无，平台拒绝通用配置、丢失通道或错误借用凭据时测试失败。
func TestManagerFilingModelChannels(t *testing.T) {
	t.Setenv("GRADE_BUSINESS_DSN", "postgres://fixture")
	example, err := filepath.Abs("../../config/filing-audit.example.json")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GRADE_BUSINESS_FILING_AI_CONFIG", example)
	t.Setenv("DEEPSEEK_API_KEY", "legacy-only")
	t.Setenv("REVIEW_TEXT_API_KEY", "text-only")
	t.Setenv("REVIEW_VISION_API_KEY", "vision-only")
	cfg, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.filingAI.SemanticBundlesEnabled() || !cfg.filingAI.FilingVisionEnabled() {
		t.Fatal("平台未启用示例配置的语义与视觉通道")
	}
	t.Setenv("REVIEW_VISION_API_KEY", "")
	if _, err := loadSettings(); err == nil {
		t.Fatal("视觉通道缺少凭据时不应借用其他密钥")
	}

	name := filepath.Join(t.TempDir(), "text.json")
	body := []byte(`{"text":{"provider":"openai-compatible","model":"custom","base_url":"https://text.example.invalid/v1"}}`)
	if err := os.WriteFile(name, body, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GRADE_BUSINESS_FILING_AI_CONFIG", name)
	cfg, err = loadSettings()
	if err != nil || !cfg.filingAI.SemanticBundlesEnabled() || cfg.filingAI.FilingVisionEnabled() {
		t.Fatalf("纯文本通道初始化异常 %v", err)
	}
}
