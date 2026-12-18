-- 填报应用层加密数据库级key-check：只保存公开指纹、固定scope的随机canary密文及其SHA-256，不保存RSA私钥/索引密钥/canary明文。
-- 单行singleton=1；key_version预留未来轮换协议，本轮验证仅支持1。应用初始化使用INSERT ON CONFLICT DO NOTHING，绝不覆盖已有记录。
CREATE TABLE filing_encryption_key_checks (
    singleton smallint PRIMARY KEY DEFAULT 1 CHECK (singleton = 1),
    key_version integer NOT NULL DEFAULT 1 CHECK (key_version > 0),
    key_fingerprint text NOT NULL CHECK (key_fingerprint ~ '^[0-9a-f]{64}$'),
    canary_scope text NOT NULL CHECK (canary_scope = 'filing-encryption/key-check/v1'),
    canary_plaintext_sha256 bytea NOT NULL CHECK (octet_length(canary_plaintext_sha256) = 32),
    canary_ciphertext bytea NOT NULL CHECK (octet_length(canary_ciphertext) BETWEEN 64 AND 4096),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
