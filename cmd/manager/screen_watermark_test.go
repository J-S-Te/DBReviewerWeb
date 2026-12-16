package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"grade-business/internal/access"
)

// TestScreenWatermarkSettings 验证水印设置的认证、默认值、修改人和并发版本。
// 参数 t 为隔离数据库和真实会话的测试上下文。
// 返回值 无，接口行为或保存结果偏差时失败。
func TestScreenWatermarkSettings(t *testing.T) {
	hit, db, _ := implementationAccessEnvironment(t)
	admin := implementationReviewer(t, hit, db, "watermark-admin", "", access.SystemAdmin)
	regulator := implementationReviewer(t, hit, db, "watermark-regulator", "330802", access.Regulator)
	const path = "/api/v1/screen-watermark"
	const defaultText = "仅供内部使用"
	request := map[string]any{"text": "  仅供备案审核  ", "expectedVersion": 1}
	hit(nil, http.MethodGet, path, nil, 401)
	updated := hit(regulator, http.MethodPut, path, request, 200)
	checkScreenWatermarkReply(t, updated.Body.Bytes(), "仅供备案审核", 2)
	checkScreenWatermarkReply(t, hit(regulator, http.MethodGet, path, nil, 200).Body.Bytes(), "仅供备案审核", 2)
	for _, text := range []string{strings.Repeat("甲", 41), "内部\n通知", "甲\u202e乙"} {
		hit(admin, http.MethodPut, path, map[string]any{"text": text, "expectedVersion": 1}, 400)
	}
	hit(admin, http.MethodPut, path, map[string]int{"expectedVersion": 1}, 400)
	updated = hit(admin, http.MethodPut, path, map[string]any{"text": "仅供备案审核", "expectedVersion": 2}, 200)
	checkScreenWatermarkReply(t, updated.Body.Bytes(), "仅供备案审核", 3)
	hit(admin, http.MethodPut, path, request, 409)
	checkScreenWatermarkReply(t, hit(regulator, http.MethodGet, path, nil, 200).Body.Bytes(), "仅供备案审核", 3)
	var changeActor string
	err := db.QueryRow(t.Context(), `SELECT a.username FROM screen_watermark_settings s
		JOIN access_accounts a ON a.id=s.changed_by WHERE s.version=2`).Scan(&changeActor)
	if err != nil || changeActor != "watermark-regulator" {
		t.Fatalf("修改人不符：%q %v", changeActor, err)
	}
	reset := hit(admin, http.MethodPut, path, map[string]any{"text": "", "expectedVersion": 3}, 200)
	checkScreenWatermarkReply(t, reset.Body.Bytes(), defaultText, 4)
}

// checkScreenWatermarkReply 核对角色获取到的当前水印文案和版本。
// 参数 t 为测试上下文，body 为响应体，text 和 version 为期望值。
// 返回值 无，响应无法解析或不符合期望时失败。
func checkScreenWatermarkReply(t *testing.T, body []byte, text string, version int) {
	t.Helper()
	var result struct {
		Text    string
		Version int
	}
	if err := json.Unmarshal(body, &result); err != nil || result.Text != text || result.Version != version {
		t.Fatalf("水印配置不符：%+v %v", result, err)
	}
}
