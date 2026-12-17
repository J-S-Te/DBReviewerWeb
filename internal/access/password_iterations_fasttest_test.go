//go:build fasttest

package access

// 业务测试必须匹配相同口令和盐独立生成的一千轮向量，避免加速配置失效。
const expectedPasswordDigest = "9caa8e9b5907870e844f5ba7a8af0fc4376cee9453cb79ff671a2983a846e926"
