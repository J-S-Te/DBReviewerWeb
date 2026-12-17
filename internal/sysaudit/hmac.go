package sysaudit

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	axaudit "github.com/axonops/audit"

	"grade-business/internal/privacy"
)

const auditHMACSaltVersion = "v1"
const auditHMACAlgorithm = "HMAC-SHA-256"

// DefaultHMACSalt 为系统审计生成稳定 HMAC 盐。
// 优先使用已配置的个人信息索引密钥派生独立域密钥；未启用隐私加密时从 DSN 派生兜底。
// 参数 protector 为可选的隐私保护器，dsn 为业务库连接串。
// 返回值 32 字节盐，供 AxonOps 审计输出做 HMAC-SHA-256。
func DefaultHMACSalt(protector *privacy.Protector, dsn string) []byte {
	if protector != nil {
		return protector.Lookup("system_audit_hmac_salt_v1", []byte("grade-business/system-audit/hmac/v1"))
	}
	key := sha256.Sum256([]byte("grade-business/system-audit/hmac/v1\n" + dsn))
	return key[:]
}

// VerifyPayloadHMAC 校验已保存原始序列化审计事件的 HMAC。
// 参数 payloadText 为落库时的原始 JSON，salt 为签发时盐值。
// 返回值 验签成功为真；缺少 _hmac 为假；参数或格式错误返回错误。
func VerifyPayloadHMAC(payloadText, salt []byte) (bool, error) {
	var metadata struct {
		HMAC string `json:"_hmac"`
	}
	if err := json.Unmarshal(payloadText, &metadata); err != nil {
		return false, fmt.Errorf("解析审计 HMAC 元数据失败: %w", err)
	}
	if metadata.HMAC == "" {
		return false, nil
	}
	idx := bytes.Index(payloadText, []byte(`,"_hmac":"`))
	if idx < 0 {
		return false, nil
	}
	start := idx + len(`,"_hmac":"`)
	rel := bytes.IndexByte(payloadText[start:], '"')
	if rel < 0 {
		return false, nil
	}
	canonical := append(append([]byte(nil), payloadText[:idx]...), payloadText[start+rel+1:]...)
	return axaudit.VerifyHMAC(canonical, metadata.HMAC, salt, auditHMACAlgorithm)
}
