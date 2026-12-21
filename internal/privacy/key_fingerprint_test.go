package privacy

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"regexp"
	"testing"
)

func TestKeyFingerprintStablePublicAndBindsBothKeys(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	first, err := NewProtector(private, bytes.Repeat([]byte{0x31}, 32))
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewProtector(private, bytes.Repeat([]byte{0x32}, 32))
	if err != nil {
		t.Fatal(err)
	}
	otherPrivate, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	third, err := NewProtector(otherPrivate, bytes.Repeat([]byte{0x31}, 32))
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`^[0-9a-f]{64}$`)
	fp := first.KeyFingerprint()
	if !pattern.MatchString(fp) || fp != first.KeyFingerprint() {
		t.Fatalf("同一密钥配置指纹必须稳定且为小写SHA-256 hex: %q", fp)
	}
	if fp == second.KeyFingerprint() {
		t.Fatal("相同RSA但不同索引密钥必须产生不同指纹")
	}
	if fp == third.KeyFingerprint() {
		t.Fatal("不同RSA密钥必须产生不同指纹")
	}
	var nilProtector *Protector
	if nilProtector.KeyFingerprint() != "" {
		t.Fatal("nil Protector不应产生指纹")
	}
}
