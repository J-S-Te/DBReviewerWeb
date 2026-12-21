package filingassistant

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/privacy"
)

const (
	filingKeyCheckSingleton   = 1
	filingKeyCheckVersion     = 1
	filingKeyCheckScope       = "filing-encryption/key-check/v1"
	filingKeyCheckCanaryBytes = 48
)

type FilingEncryptionKeyState string

const (
	FilingEncryptionPlaintext   FilingEncryptionKeyState = "plaintext_unconfigured"
	FilingEncryptionVerified    FilingEncryptionKeyState = "verified"
	FilingEncryptionInitialized FilingEncryptionKeyState = "initialized"
)

var filingKeyFingerprintRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

type filingKeyCheckRow struct {
	Version     int
	Fingerprint string
	Scope       string
	PlainDigest []byte
	Ciphertext  []byte
}

// readFilingKeyCheck 用途 读取本数据库唯一的密钥校验记录。
// 参数 ctx 控制查询生命周期，pool 是业务库连接池。
// 返回值 校验记录、是否存在与查询错误。
func readFilingKeyCheck(ctx context.Context, pool *pgxpool.Pool) (filingKeyCheckRow, bool, error) {
	var row filingKeyCheckRow
	err := pool.QueryRow(ctx, `SELECT key_version, key_fingerprint, canary_scope, canary_plaintext_sha256, canary_ciphertext FROM filing_encryption_key_checks WHERE singleton=$1`, filingKeyCheckSingleton).Scan(&row.Version, &row.Fingerprint, &row.Scope, &row.PlainDigest, &row.Ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return filingKeyCheckRow{}, false, nil
	}
	if err != nil {
		return filingKeyCheckRow{}, false, errors.New("无法读取填报加密密钥校验记录，请确认已应用数据库迁移 161")
	}
	return row, true, nil
}

// hasEncryptedFilingRows 用途 检查是否已有填报密文，避免错误初始化。
// 参数 ctx 控制查询生命周期，pool 是业务库连接池。
// 返回值 已有密文时为真，查询失败返回错误。
func hasEncryptedFilingRows(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	var exists bool
	query := `SELECT EXISTS(SELECT 1 FROM filing_tasks WHERE encryption='encrypted_v1')
		OR EXISTS(SELECT 1 FROM filing_task_revisions WHERE encryption='encrypted_v1')
		OR EXISTS(SELECT 1 FROM filing_task_imports WHERE encryption='encrypted_v1')
		OR EXISTS(SELECT 1 FROM filing_task_import_applications WHERE encryption='encrypted_v1')
		OR EXISTS(SELECT 1 FROM filing_task_deep_checks WHERE encryption='encrypted_v1')
		OR EXISTS(SELECT 1 FROM filing_task_handoffs WHERE encryption='encrypted_v1')
		OR EXISTS(SELECT 1 FROM filing_task_export_archives WHERE encryption='encrypted_v1')`
	if err := pool.QueryRow(ctx, query).Scan(&exists); err != nil {
		return false, errors.New("无法检查既有填报密文状态，请确认已应用数据库迁移 161")
	}
	return exists, nil
}

func verifyFilingKeyCheck(protector *privacy.Protector, row filingKeyCheckRow) error {
	if protector == nil {
		return errors.New("数据库已启用填报加密但当前未配置密钥，拒绝明文启动、回填或写入")
	}
	fingerprint := protector.KeyFingerprint()
	if row.Version != filingKeyCheckVersion || row.Scope != filingKeyCheckScope || !filingKeyFingerprintRE.MatchString(fingerprint) || row.Fingerprint != fingerprint || len(row.PlainDigest) != sha256.Size || len(row.Ciphertext) < 64 || len(row.Ciphertext) > 4096 {
		return errors.New("填报加密密钥校验失败：当前密钥与数据库登记不匹配，或key-check/canary损坏、版本或作用域异常；拒绝启动、回填和写入")
	}
	plaintext, err := protector.Decrypt(filingKeyCheckScope, row.Ciphertext)
	defer clear(plaintext)
	if err != nil || len(plaintext) != filingKeyCheckCanaryBytes {
		return errors.New("填报加密密钥校验失败：无法解密数据库canary（错误密钥、跨scope或密文损坏）；拒绝启动、回填和写入")
	}
	digest := sha256.Sum256(plaintext)
	if !bytes.Equal(digest[:], row.PlainDigest) {
		return errors.New("填报加密密钥校验失败：canary摘要不匹配或校验记录损坏；拒绝启动、回填和写入")
	}
	return nil
}

// EnsureFilingEncryptionKey 是serve启动、显式初始化和回填前共用的DB key-check门禁。
// 无钥匙纯明文仅当DB无key-check且无任何encrypted_v1行时允许；有钥匙必须验证canary后才允许任何加密写/回填。
// 空库首次配置可为本次有写权限调用者原子登记随机canary；ON CONFLICT不覆盖，输家必须验证赢家记录。
func EnsureFilingEncryptionKey(ctx context.Context, pool *pgxpool.Pool, protector *privacy.Protector, allowInitialize bool) (FilingEncryptionKeyState, error) {
	if pool == nil {
		return "", errors.New("填报加密密钥校验需要数据库连接")
	}
	row, found, err := readFilingKeyCheck(ctx, pool)
	if err != nil {
		return "", err
	}
	if found {
		if err := verifyFilingKeyCheck(protector, row); err != nil {
			return "", err
		}
		return FilingEncryptionVerified, nil
	}
	if protector == nil {
		encrypted, err := hasEncryptedFilingRows(ctx, pool)
		if err != nil {
			return "", err
		}
		if encrypted {
			return "", errors.New("数据库存在填报加密密文但当前未配置密钥，且缺少数据库key-check；拒绝以明文模式启动、回填或写入")
		}
		return FilingEncryptionPlaintext, nil
	}
	encrypted, err := hasEncryptedFilingRows(ctx, pool)
	if err != nil {
		return "", err
	}
	if encrypted {
		return "", errors.New("数据库已有填报encrypted_v1密文但没有key-check记录；拒绝自动登记或使用当前密钥回填，必须先人工确认正确密钥与密文完整性并完成受控恢复，当前零写入")
	}
	if !allowInitialize {
		return "", errors.New("填报加密key-check尚未初始化，请使用有写权限的正确密钥执行初始化")
	}
	fingerprint := protector.KeyFingerprint()
	if !filingKeyFingerprintRE.MatchString(fingerprint) {
		return "", errors.New("当前填报加密保护器无法生成有效公开密钥指纹")
	}
	canary := make([]byte, filingKeyCheckCanaryBytes)
	if _, err := io.ReadFull(rand.Reader, canary); err != nil {
		return "", errors.New("无法生成填报加密key-check随机canary")
	}
	digest := sha256.Sum256(canary)
	ciphertext, err := protector.Encrypt(filingKeyCheckScope, canary)
	if err != nil || len(ciphertext) < 64 || len(ciphertext) > 4096 {
		clear(canary)
		return "", errors.New("无法生成填报加密key-check canary密文，未初始化")
	}
	decoded, decodeErr := protector.Decrypt(filingKeyCheckScope, ciphertext)
	localOK := decodeErr == nil && bytes.Equal(decoded, canary)
	clear(decoded)
	if !localOK {
		clear(canary)
		return "", errors.New("填报加密key-check canary本地回读校验失败，未初始化")
	}
	tag, err := pool.Exec(ctx, `INSERT INTO filing_encryption_key_checks(singleton,key_version,key_fingerprint,canary_scope,canary_plaintext_sha256,canary_ciphertext) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (singleton) DO NOTHING`, filingKeyCheckSingleton, filingKeyCheckVersion, fingerprint, filingKeyCheckScope, digest[:], ciphertext)
	clear(canary)
	if err != nil {
		return "", errors.New("填报加密key-check登记失败，未启用或回填任何数据")
	}
	stored, ok, err := readFilingKeyCheck(ctx, pool)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("填报加密key-check登记后不可读取，拒绝继续")
	}
	if err := verifyFilingKeyCheck(protector, stored); err != nil {
		return "", err
	}
	if tag.RowsAffected() == 1 {
		return FilingEncryptionInitialized, nil
	}
	return FilingEncryptionVerified, nil
}
