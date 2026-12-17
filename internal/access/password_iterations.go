//go:build !fasttest

package access

// passwordIterations 用途：默认构建和访问控制测试始终使用正式口令派生强度。
// 参数：无。
// 返回值：正式口令派生轮数。
func passwordIterations() int {
	return standardPasswordIterations
}
