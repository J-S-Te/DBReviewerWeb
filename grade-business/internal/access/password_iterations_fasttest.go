//go:build fasttest

package access

import "testing"

// passwordIterations 用途：仅为带 fasttest 标签的 Go 测试加速口令派生。
// 参数：无。
// 返回值：测试进程使用一千轮，误带标签的普通程序仍使用正式轮数。
func passwordIterations() int {
	if testing.Testing() {
		return 1_000
	}
	return standardPasswordIterations
}
