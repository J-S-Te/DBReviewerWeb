package main

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/cases"
	"grade-business/internal/precheck"
)

// TestManagerFilingReviewerConfiguration 用途 验证平台只接收独立审核服务配置，不再读取模型凭据。
// 参数 t 为无数据库、无模型调用的启动配置测试上下文。
// 返回值 无。
func TestManagerFilingReviewerConfiguration(t *testing.T) {
	t.Setenv("GRADE_BUSINESS_DSN", "postgres://fixture")
	t.Setenv("FILING_REVIEWER_ENABLED", "")
	t.Setenv("FILING_REVIEWER_ROUTE", "")
	t.Setenv("GRADE_BUSINESS_FILING_AI_CONFIG", "/invalid/removed-model.json")
	t.Setenv("DEEPSEEK_API_KEY", "unused")
	t.Setenv("REVIEW_TEXT_API_KEY", "unused")
	t.Setenv("REVIEW_VISION_API_KEY", "")
	const base = "http://127.0.0.1:18446"
	token := strings.Repeat("s", 32)
	for _, tc := range []struct {
		url, token string
		ok         bool
	}{{"", "", true}, {base, "", false}, {"", token, false}, {base, token, true}} {
		t.Setenv("REVIEW_SERVICE_URL", tc.url)
		t.Setenv("REVIEW_SERVICE_TOKEN", tc.token)
		cfg, err := loadSettings()
		if (err == nil) != tc.ok || err != nil && strings.Contains(err.Error(), token) {
			t.Fatal("地址和令牌应同时启用或同时停用，错误不得包含凭据")
		}
		if tc.ok && (cfg.reviewerURL != tc.url || cfg.reviewerToken != tc.token) {
			t.Fatal("未保留独立审核配置")
		}
	}
}

// TestFilingReviewerRouteSelection 用途 验证显式开关、受控路由优先级和本机服务直连兼容。
// 参数 t 为不访问真实路由文件或服务的配置测试。
// 返回值 无，禁用后仍装配服务、启用时缺少凭据或路由越界均失败。
func TestFilingReviewerRouteSelection(t *testing.T) {
	const route = "/run/filing-reviewer/current"
	const direct = "http://127.0.0.1:18446"
	token := strings.Repeat("q", 32)
	for _, tc := range []struct {
		enabled, path, url, key, want string
		invalid                       bool
	}{
		{"false", route, direct, token, "", false},
		{"false", route, "", "", "", false},
		{"true", route, direct, token, route, false},
		{"true", "", direct, token, direct, false},
		{"", route, "", token, route, false},
		{"true", "", "", "", "", true},
		{"true", route, "", "", "", true},
		{"true", "relative-file", direct, token, "", true},
		{"true", direct, "", token, "", true},
		{"bad", route, "", token, "", true},
	} {
		t.Setenv("FILING_REVIEWER_ENABLED", tc.enabled)
		t.Setenv("FILING_REVIEWER_ROUTE", tc.path)
		t.Setenv("REVIEW_SERVICE_URL", tc.url)
		t.Setenv("REVIEW_SERVICE_TOKEN", tc.key)
		endpoint, credential, err := filingReviewerSettings()
		if (err != nil) != tc.invalid || endpoint != tc.want ||
			(tc.want == "" && credential != "") || (tc.want != "" && credential != tc.key) {
			t.Errorf("审核路由选择不正确，开关=%q，路由=%q，地址=%q", tc.enabled, tc.path, tc.url)
		}
	}
}

// testFilingPrecheck 用途 仅向本机独立审核测试实例提交合成材料，防止使用现有业务服务。
// 参数 t 为合成材料测试上下文，db 为隔离库，records 为本次专用的原件服务。
// 返回值 使用与生产相同装配方式的预审服务，未提供隔离入口时明确终止测试。
func testFilingPrecheck(t *testing.T, db *pgxpool.Pool, records *cases.Service) *precheck.Service {
	t.Helper()
	base, token := os.Getenv("REVIEW_SERVICE_URL"), os.Getenv("REVIEW_SERVICE_TOKEN")
	target, err := url.Parse(base)
	if err != nil || (target.Hostname() != "127.0.0.1" && target.Hostname() != "localhost" && target.Hostname() != "::1") {
		t.Fatal("集成测试需要配置本机隔离审核实例 REVIEW_SERVICE_URL 和 REVIEW_SERVICE_TOKEN")
	}
	checks, err := newFilingPrecheck(db, records, settings{reviewerURL: base, reviewerToken: token})
	if err != nil {
		t.Fatal(err)
	}
	return checks
}
