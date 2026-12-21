package filingassistant

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"grade-business/internal/privacy"
)

func newFilingTestProtector(t *testing.T) *privacy.Protector {
	t.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	index := bytes.Repeat([]byte{0x5a}, 32)
	protector, err := privacy.NewProtector(private, index)
	if err != nil {
		t.Fatal(err)
	}
	return protector
}

func enableFilingEncryption(h *testHarness, protector *privacy.Protector) {
	h.service.protector = protector
	if store, ok := h.service.store.(*postgresStore); ok {
		store.protector = protector
	}
}

func TestFilingEncryptionConfigFilesAndFailureBoundaries(t *testing.T) {
	t.Setenv(encryptionEnvKeyFile, "")
	t.Setenv(encryptionEnvIndexFile, "")
	protector, err := LoadEncryptionProtectorFromEnv()
	if err != nil || protector != nil {
		t.Fatalf("双未配置应默认关闭明文: %v %v", protector, err)
	}
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "filing-rsa.pem")
	indexFile := filepath.Join(dir, "filing-index.hex")
	t.Setenv(encryptionEnvKeyFile, keyFile)
	if p, err := LoadEncryptionProtectorFromEnv(); err == nil || p != nil {
		t.Fatal("仅配置私钥不得启用或回退明文")
	}
	t.Setenv(encryptionEnvKeyFile, "")
	t.Setenv(encryptionEnvIndexFile, indexFile)
	if p, err := LoadEncryptionProtectorFromEnv(); err == nil || p != nil {
		t.Fatal("仅配置索引不得启用或回退明文")
	}
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	pemData := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	indexData := []byte(hex.EncodeToString(bytes.Repeat([]byte{0x3c}, 32)) + "\n")
	if err := os.WriteFile(keyFile, pemData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexFile, indexData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(keyFile, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(indexFile, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(encryptionEnvKeyFile, keyFile)
	t.Setenv(encryptionEnvIndexFile, indexFile)
	protector, err = LoadEncryptionProtectorFromEnv()
	if err != nil || protector == nil {
		t.Fatalf("完整受限密钥文件应成功: %v", err)
	}
	if err := os.Chmod(keyFile, 0644); err != nil {
		t.Fatal(err)
	}
	if p, err := LoadEncryptionProtectorFromEnv(); err == nil || p != nil {
		t.Fatal("私钥权限过宽必须启动失败，不能退回明文")
	}
	if err := os.Chmod(keyFile, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(indexFile, 0640); err != nil {
		t.Fatal(err)
	}
	if p, err := LoadEncryptionProtectorFromEnv(); err == nil || p != nil {
		t.Fatal("索引权限过宽必须启动失败")
	}
	if err := os.Chmod(indexFile, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexFile, []byte("not-hex"), 0600); err != nil {
		t.Fatal(err)
	}
	if p, err := LoadEncryptionProtectorFromEnv(); err == nil || p != nil {
		t.Fatal("非法索引内容必须启动失败")
	}
	if err := os.WriteFile(keyFile, []byte("not-a-private-key"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexFile, indexData, 0600); err != nil {
		t.Fatal(err)
	}
	if p, err := LoadEncryptionProtectorFromEnv(); err == nil || p != nil {
		t.Fatal("非法RSA私钥必须启动失败")
	}
}

func TestFilingEncryptedChunkContainerLargeOriginalAndTamper(t *testing.T) {
	protector := newFilingTestProtector(t)
	// 17 MiB 超过 privacy.Protector 单信封16 MiB上限，必须分块完整封装，不截断。
	plain := make([]byte, 17<<20)
	for index := range plain {
		plain[index] = byte((index*31 + index/251) % 251)
	}
	scope := importFieldScope("task-large", 7, "import-large", "original_bytes")
	cipher, err := encryptProtectedBytes(protector, scope, plain)
	if err != nil {
		t.Fatal(err)
	}
	if len(cipher) <= len(plain) || bytes.Equal(cipher[:512], plain[:512]) || len(cipher) > encryptionMaxCiphertext {
		t.Fatal("大原件必须完整密文封装且有界")
	}
	decrypted, err := decryptProtectedBytes(protector, scope, cipher)
	if err != nil || !bytes.Equal(decrypted, plain) {
		t.Fatalf("大原件分块解密必须逐字节一致: %v len=%d", err, len(decrypted))
	}
	second, err := encryptProtectedBytes(protector, scope, plain)
	if err != nil || bytes.Equal(second, cipher) {
		t.Fatal("每次加密应使用独立随机数据密钥/nonce")
	}
	for _, tc := range []struct {
		name  string
		scope string
		data  []byte
	}{
		{"wrong field scope", importFieldScope("task-large", 7, "import-large", "proposal"), cipher},
		{"wrong import id scope", importFieldScope("task-large", 7, "another-import", "original_bytes"), cipher},
		{"wrong revision scope", importFieldScope("task-large", 8, "import-large", "original_bytes"), cipher},
		{"tampered first chunk", scope, append([]byte(nil), cipher[:len(cipher)-1]...)}, // 截断最后字节
	} {
		data := tc.data
		if tc.name == "tampered first chunk" {
			data = append([]byte(nil), cipher...)
			data[len(data)-1] ^= 1
		}
		if _, err := decryptProtectedBytes(protector, tc.scope, data); !errors.Is(err, errFilingDecryption) {
			t.Fatalf("%s必须统一失败: %v", tc.name, err)
		}
	}
	other := newFilingTestProtector(t)
	if _, err := decryptProtectedBytes(other, scope, cipher); !errors.Is(err, errFilingDecryption) {
		t.Fatal("不同RSA密钥不得解密")
	}
	if _, err := decryptProtectedBytes(nil, scope, cipher); !errors.Is(err, errFilingDecryption) {
		t.Fatal("无钥匙不得读取密文")
	}
	if _, err := encryptProtectedBytes(protector, scope, make([]byte, encryptionMaxPlaintext+1)); !errors.Is(err, errFilingEncryption) {
		t.Fatal("超过明文容器的输入必须拒绝而不截断")
	}
	if _, err := encryptProtectedBytes(protector, "", []byte("x")); !errors.Is(err, errFilingEncryption) {
		t.Fatal("空scope必须拒绝")
	}
	// 空/小字段也使用同一分块容器并可解密。
	smallCipher, err := encryptProtectedBytes(protector, revisionContentScope("task", 1), []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	small, err := decryptProtectedBytes(protector, revisionContentScope("task", 1), smallCipher)
	if err != nil || string(small) != "{}" {
		t.Fatal("小字段加解密失败")
	}
	if strings.Contains(string(smallCipher), "{}") {
		t.Fatal("密文不应包含明文")
	}
}
