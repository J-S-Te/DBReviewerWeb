package filingaudit

import (
	"strings"
	"testing"
)

// TestMathPrefilterConfigDefaultAndOverride 用途 验证 enable_math_prefilter 默认开启且可显式关闭。
// 参数 t 为配置解析测试上下文。
// 返回值 无。
func TestMathPrefilterConfigDefaultAndOverride(t *testing.T) {
	defaults, err := readDeepSeekConfig(strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !defaults.EnableMathPrefilter {
		t.Fatal("enable_math_prefilter 应默认开启")
	}
	off, err := readDeepSeekConfig(strings.NewReader(`{"enable_math_prefilter":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if off.EnableMathPrefilter {
		t.Fatal("enable_math_prefilter=false 应保留显式关闭")
	}
}
