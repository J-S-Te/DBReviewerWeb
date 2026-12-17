//go:build !fasttest

package access

// 默认构建必须匹配独立生成的 PBKDF2-SHA256 六十万轮测试向量。
const expectedPasswordDigest = "e064bca775e917f7dcbfec29e9d4395ca40b124712489dff469a7536b34af506"
