package app

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"grade-business/internal/access"
	"grade-business/internal/httpx"
)

const defaultScreenWatermarkText = "仅供内部使用"
const latestScreenWatermarkSQL = `SELECT text,version FROM screen_watermark_settings
	ORDER BY version DESC LIMIT 1`

type screenWatermarkSettings struct {
	Text    string `json:"text"`
	Version int64  `json:"version"`
}

// RegisterScreenWatermark 挂载供业务页读取、系统管理员和监管员可修改的屏幕水印设置。
// 参数 mux 为由 access.Protect 保护的路由，pool 为业务库连接池。
// 返回值 无。
func RegisterScreenWatermark(mux *http.ServeMux, pool *pgxpool.Pool) {
	RegisterScreenWatermarkRead(mux, pool)
	mux.HandleFunc("PUT "+access.ScreenWatermarkPath, func(w http.ResponseWriter, r *http.Request) {
		updateScreenWatermark(w, r, pool)
	})
}

// RegisterScreenWatermarkRead 用途：提供当前水印文案，供独立审核和平台共用。
// 参数：mux 为受会话保护的路由，pool 为业务库连接池。
// 返回值：无，仅读取最新配置。
func RegisterScreenWatermarkRead(mux *http.ServeMux, pool *pgxpool.Pool) {
	mux.HandleFunc("GET "+access.ScreenWatermarkPath, func(w http.ResponseWriter, r *http.Request) {
		var settings screenWatermarkSettings
		err := pool.QueryRow(r.Context(), latestScreenWatermarkSQL).Scan(&settings.Text, &settings.Version)
		writeScreenWatermark(w, settings, err)
	})
}

// updateScreenWatermark 校验第一行文案并追加一个配置版本，保留修改人。
// 参数 w、r 为 HTTP 读写环境，pool 为业务库连接池。
// 返回值 无，响应最新配置或权限、输入、冲突及存储错误。
func updateScreenWatermark(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	actor, ok := access.Current(r.Context())
	if !ok || (actor.Role != access.SystemAdmin && actor.Role != access.Regulator) {
		httpx.Error(w, http.StatusForbidden, "permission_denied", "仅系统管理员或监管员可修改水印设置。")
		return
	}
	var input struct {
		Text            *string `json:"text"`
		ExpectedVersion int64   `json:"expectedVersion"`
	}
	if httpx.Decode(w, r, &input) != nil || input.Text == nil || input.ExpectedVersion < 1 {
		httpx.Error(w, http.StatusBadRequest, "invalid_input", "请提交文案和当前配置版本。")
		return
	}
	text := strings.TrimSpace(*input.Text)
	if utf8.RuneCountInString(text) > 40 || strings.ContainsFunc(*input.Text, invalidWatermarkRune) {
		httpx.Error(w, http.StatusBadRequest, "invalid_input", "水印文案须为单行，最多 40 字。")
		return
	}
	var settings screenWatermarkSettings
	err := pool.QueryRow(r.Context(), `INSERT INTO screen_watermark_settings (version,text,changed_by)
		SELECT current.version+1,$1,$2 FROM (`+latestScreenWatermarkSQL+`) current
		WHERE current.version=$3 ON CONFLICT (version) DO NOTHING RETURNING text,version`,
		text, actor.ID, input.ExpectedVersion).Scan(&settings.Text, &settings.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusConflict, "stale_version", "配置已被更新，请重新读取后再保存。")
		return
	}
	writeScreenWatermark(w, settings, err)
}

// invalidWatermarkRune 检查会造成换行或改变文字显示方向的不可见字符。
// 参数 ch 为水印文案中的 Unicode 字符。
// 返回值 字符不应进入单行文案时为真。
func invalidWatermarkRune(ch rune) bool {
	return unicode.IsControl(ch) || unicode.In(ch, unicode.Bidi_Control, unicode.Zl, unicode.Zp)
}

// writeScreenWatermark 返回当前文案及版本，未自定义时使用系统默认文案。
// 参数 w 为响应对象，settings 为当前配置，err 为数据库读取或写入错误。
// 返回值 无。
func writeScreenWatermark(w http.ResponseWriter, settings screenWatermarkSettings, err error) {
	if err != nil {
		slog.Error("水印配置数据库操作失败", "error_type", fmt.Sprintf("%T", err))
		httpx.Error(w, http.StatusServiceUnavailable, "settings_unavailable", "水印设置暂时不可用。")
		return
	}
	if settings.Text == "" {
		settings.Text = defaultScreenWatermarkText
	}
	httpx.JSON(w, http.StatusOK, settings)
}
