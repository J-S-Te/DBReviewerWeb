package filingaudit

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"
)

// VerifyFilingModelChannels 用途 手动验收生产配置的官方文本和视觉通道，不读取业务材料。
// 参数 ctx 为操作员明确批准的一次合成验收上下文。
// 返回值 两个通道各一次推理且答案正确时为空，否则返回不含凭据的错误。
func (d *ModelClient) VerifyFilingModelChannels(ctx context.Context) error {
	if d == nil || !d.TargetVisionEnabled() || !d.productionSemantic ||
		d.config.Model != deepSeekFlashName || d.config.VisionModel != deepSeekFlashName ||
		!officialDeepSeekEndpoint(d.endpoint) {
		return errors.New("请确认官方文本与视觉模型全名、图像开关及语义包配置")
	}
	if d.route != nil && (d.route.endpoint.Provider != "deepseek" || d.visionRoute == nil ||
		d.visionRoute.endpoint.Provider != "deepseek" || !officialDeepSeekEndpoint(d.visionRoute.endpoint.BaseURL)) {
		return errors.New("仅允许向官方 DeepSeek 双通道执行合成验收")
	}
	ctx, cancel := context.WithTimeout(WithTargetImageAuthorization(ctx), 80*time.Second)
	defer cancel()
	textErr := d.probeFilingModel(ctx, ReviewingMaterials, "仅输出 13 + 28 的十进制计算结果。", "41")
	visual := []visualContent{
		{Type: "text", Text: "请只输出图中边界防火墙的设备编号，保留连字符。"},
		{Type: "image_url", ImageURL: d.visualURL(Image{MIME: "image/png", Data: syntheticTopologyVision})},
	}
	visionErr := d.probeFilingModel(ctx, ObservingImages, visual, "FW-8264")
	return errors.Join(textErr, visionErr)
}

// probeFilingModel 用途 通过正常的路由、目录和回执解析验证单个通道，严格模式不重试。
// 参数 ctx 为本次时限，stage 为阶段，content 为固定合成题目，expected 仅供本地比对。
// 返回值 回执正常且答案匹配时为空，否则为固定的验收错误。
func (d *ModelClient) probeFilingModel(ctx context.Context, stage string, content any, expected string) error {
	wire, err := json.Marshal(map[string]any{
		"model": d.config.Model, "messages": []aiMessage{{Role: "user", Content: content}},
		"max_tokens": 64, "thinking": map[string]string{"type": "disabled"},
	})
	if err != nil {
		return err
	}
	var usage Usage
	ctx = WithUsageObserver(withUsageStage(ctx, stage), func(_ context.Context, u Usage) { usage = u })
	start := time.Now()
	answer, err := d.complete(ctx, wire, nil)
	matched := err == nil && usage.HTTPStatus == 200 && usage.FinishReason == "stop" &&
		strings.EqualFold(strings.TrimSpace(string(answer)), expected)
	slog.Info("备案合成验收", "stage", stage, "model", usage.Model, "http", usage.HTTPStatus,
		"finish", usage.FinishReason, "correct", matched, "elapsed_ms", time.Since(start).Milliseconds(),
		"reported", usage.Reported, "input", usage.PromptTokens, "output", usage.CompletionTokens)
	if err != nil {
		return errors.New(stage + " 合成推理失败 " + ModelFailureMessage(err))
	}
	if !matched {
		return errors.New(stage + " 合成答案未通过校验")
	}
	return nil
}
