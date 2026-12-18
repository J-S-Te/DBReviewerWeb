package filingassistant

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"grade-business/internal/privacy"
)

const (
	encryptionModePlaintext = "plaintext"
	encryptionModeEncrypted = "encrypted_v1"
	encryptionChunkBytes    = 4 << 20
	encryptionMaxPlaintext  = 20 << 20
	encryptionMaxChunks     = 16
	encryptionMaxCiphertext = 32 << 20
	// 导出 ZIP 可由助手生成至 64 MiB；沿用同一4 MiB分块/FHE1容器，但使用独立有界上限，不放宽其它域既有20 MiB明文边界。
	exportArchiveMaxPlaintext  = maxAssistantArchiveBytes
	exportArchiveMaxCiphertext = 72 << 20
	encryptionEnvKeyFile       = "GRADE_FILING_ASSISTANT_ENCRYPTION_KEY_FILE"
	encryptionEnvIndexFile     = "GRADE_FILING_ASSISTANT_ENCRYPTION_INDEX_FILE"
)

var (
	encryptionMagic     = [4]byte{'F', 'H', 'E', 1}
	errFilingEncryption = errors.New("filing assistant encryption failed")
	errFilingDecryption = errors.New("filing assistant decryption failed")
)

// LoadEncryptionProtectorFromEnv 仅从两个显式文件配置加载填报域保护器；两者均缺省表示明文模式，任一缺失/非法返回启动错误。
func LoadEncryptionProtectorFromEnv() (*privacy.Protector, error) {
	keyFile := os.Getenv(encryptionEnvKeyFile)
	indexFile := os.Getenv(encryptionEnvIndexFile)
	if keyFile == "" && indexFile == "" {
		return nil, nil
	}
	if keyFile == "" || indexFile == "" {
		return nil, errors.New("填报任务加密必须同时配置 RSA 私钥文件和独立索引密钥文件")
	}
	protector, err := privacy.LoadProtectorFiles(keyFile, indexFile)
	if err != nil {
		return nil, errors.New("填报任务加密密钥配置无效或文件权限不符合要求")
	}
	return protector, nil
}

func newUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(value[:])
	return encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:32], nil
}

func taskTitleScope(taskID string) string {
	return fmt.Sprintf("filing-assistant/v1/tasks/%s/title", taskID)
}
func revisionContentScope(taskID string, revision int64) string {
	return fmt.Sprintf("filing-assistant/v1/revisions/%s/%d/content", taskID, revision)
}
func revisionSummaryScope(taskID string, revision int64) string {
	return fmt.Sprintf("filing-assistant/v1/revisions/%s/%d/change_summary", taskID, revision)
}
func importApplicationChangesScope(taskID, importID, applicationID string) string {
	return fmt.Sprintf("filing-assistant/v1/import-applications/%s/%s/%s/changes", taskID, importID, applicationID)
}
func importFieldScope(taskID string, revision int64, importID, field string) string {
	return fmt.Sprintf("filing-assistant/v1/imports/%s/%d/%s/%s", taskID, revision, importID, field)
}
func deepCheckFieldScope(taskID string, revision int64, checkID, field string) string {
	return fmt.Sprintf("filing-assistant/v1/deep-checks/%s/%d/%s/%s", taskID, revision, checkID, field)
}
func importJobFieldScope(taskID, jobID, field string) string {
	return fmt.Sprintf("filing-assistant/v1/import-jobs/%s/%s/%s", taskID, jobID, field)
}
func exportArchiveScope(taskID, checkID string) string {
	return fmt.Sprintf("filing-assistant/v1/exports/%s/%s/archive", taskID, checkID)
}
func handoffManifestScope(taskID string, revision int64, handoffID string) string {
	return fmt.Sprintf("filing-assistant/v1/handoffs/%s/%d/%s/manifest", taskID, revision, handoffID)
}

func encryptionChunkScope(base string, index, total uint32) string {
	return fmt.Sprintf("%s|chunk=%d|total=%d", base, index, total)
}

// encryptProtectedBytes 将任意有界明文字节分块，每块调用 privacy.Protector 的 RSA-OAEP+AES-256-GCM 信封；容器只承载帧长度，不实现另一套密码算法。
func encryptProtectedBytes(protector *privacy.Protector, scope string, plaintext []byte) ([]byte, error) {
	return encryptProtectedBytesBounded(protector, scope, plaintext, encryptionMaxPlaintext, encryptionMaxCiphertext)
}

func encryptProtectedBytesBounded(protector *privacy.Protector, scope string, plaintext []byte, maxPlaintext, maxCiphertext int) ([]byte, error) {
	if protector == nil || scope == "" || len(plaintext) > maxPlaintext {
		return nil, errFilingEncryption
	}
	chunks := (len(plaintext) + encryptionChunkBytes - 1) / encryptionChunkBytes
	if chunks == 0 {
		chunks = 1
	}
	if chunks > encryptionMaxChunks {
		return nil, errFilingEncryption
	}
	capacity := 8 + len(plaintext) + chunks*(privacyEnvelopeOverhead()+4)
	if capacity > maxCiphertext {
		capacity = maxCiphertext
	}
	result := make([]byte, 0, capacity)
	result = append(result, encryptionMagic[:]...)
	var count [4]byte
	binary.BigEndian.PutUint32(count[:], uint32(chunks))
	result = append(result, count[:]...)
	for index := 0; index < chunks; index++ {
		start := index * encryptionChunkBytes
		end := start + encryptionChunkBytes
		if end > len(plaintext) {
			end = len(plaintext)
		}
		var part []byte
		if start == 0 && end == 0 {
			part = []byte{}
		} else {
			part = plaintext[start:end]
		}
		sealed, err := protector.Encrypt(encryptionChunkScope(scope, uint32(index), uint32(chunks)), part)
		if err != nil || len(sealed) == 0 || len(sealed) > encryptionChunkBytes+privacyEnvelopeOverhead() {
			return nil, errFilingEncryption
		}
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(sealed)))
		result = append(result, size[:]...)
		result = append(result, sealed...)
		if len(result) > maxCiphertext {
			return nil, errFilingEncryption
		}
	}
	return result, nil
}

// privacyEnvelopeOverhead 是当前 privacy 版本单个信封除明文外的固定头、RSA包裹数据密钥、随机 nonce 与 GCM 标签上界。
func privacyEnvelopeOverhead() int { return 17 + 256 + 12 + 16 }

// decryptProtectedBytes 必须通过每个分块的作用域认证并完整读完容器；错误密钥、篡改、替换、错作用域均统一失败，绝不返回部分明文。
func decryptProtectedBytes(protector *privacy.Protector, scope string, envelope []byte) ([]byte, error) {
	return decryptProtectedBytesBounded(protector, scope, envelope, encryptionMaxPlaintext, encryptionMaxCiphertext)
}

func decryptProtectedBytesBounded(protector *privacy.Protector, scope string, envelope []byte, maxPlaintext, maxCiphertext int) ([]byte, error) {
	if protector == nil || scope == "" || len(envelope) < 12 || len(envelope) > maxCiphertext || !bytes.Equal(envelope[:4], encryptionMagic[:]) {
		return nil, errFilingDecryption
	}
	chunks := binary.BigEndian.Uint32(envelope[4:8])
	if chunks == 0 || chunks > encryptionMaxChunks {
		return nil, errFilingDecryption
	}
	offset := 8
	plain := make([]byte, 0)
	for index := uint32(0); index < chunks; index++ {
		if offset+4 > len(envelope) {
			return nil, errFilingDecryption
		}
		size := int(binary.BigEndian.Uint32(envelope[offset : offset+4]))
		offset += 4
		if size <= 0 || size > encryptionChunkBytes+privacyEnvelopeOverhead() || offset+size > len(envelope) {
			return nil, errFilingDecryption
		}
		part, err := protector.Decrypt(encryptionChunkScope(scope, index, chunks), envelope[offset:offset+size])
		if err != nil || len(part) > encryptionChunkBytes || len(plain)+len(part) > maxPlaintext {
			return nil, errFilingDecryption
		}
		plain = append(plain, part...)
		offset += size
	}
	if offset != len(envelope) {
		return nil, errFilingDecryption
	}
	return plain, nil
}

// compactProtectedJSON 保留字段语义并去掉无意义空白，避免为同一 JSON 生成不同大小的明文封装。
func compactProtectedJSON(raw []byte) ([]byte, error) {
	var buffer bytes.Buffer
	if err := json.Compact(&buffer, raw); err != nil || buffer.Len() == 0 || buffer.Len() > encryptionMaxPlaintext {
		return nil, errFilingEncryption
	}
	return buffer.Bytes(), nil
}

func (s *postgresStore) encryptField(scope string, plaintext []byte) ([]byte, error) {
	return encryptProtectedBytes(s.protector, scope, plaintext)
}
func (s *postgresStore) encryptJSONField(scope string, raw []byte) ([]byte, error) {
	compact, err := compactProtectedJSON(raw)
	if err != nil {
		return nil, err
	}
	return s.encryptField(scope, compact)
}
func (s *postgresStore) decryptField(scope string, ciphertext []byte) ([]byte, error) {
	return decryptProtectedBytes(s.protector, scope, ciphertext)
}

// decryptStoredField 处理兼容双形态：旧明文行无钥匙仍可读；已加密行必须成功解密，不能在有钥匙时悄悄回退到明文。
func (s *postgresStore) decryptStoredField(scope string, plaintext []byte, ciphertext []byte, encryption string) ([]byte, error) {
	switch encryption {
	case encryptionModePlaintext:
		if len(ciphertext) != 0 {
			return nil, errFilingDecryption
		}
		return append([]byte(nil), plaintext...), nil
	case encryptionModeEncrypted:
		if len(plaintext) != 0 {
			return nil, errFilingDecryption
		}
		plain, err := s.decryptField(scope, ciphertext)
		if err != nil {
			return nil, errFilingDecryption
		}
		return plain, nil
	default:
		return nil, errFilingDecryption
	}
}
