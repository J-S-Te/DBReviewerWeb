package filingassistant

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"grade-business/internal/privacy"
)

func encryptedFilingRowCounts(t *testing.T, pool *pgxpool.Pool) map[string]int64 {
	t.Helper()
	tables := []string{"filing_tasks", "filing_task_revisions", "filing_task_imports", "filing_task_import_applications", "filing_task_deep_checks", "filing_task_handoffs", "filing_task_export_archives"}
	result := make(map[string]int64, len(tables))
	for _, table := range tables {
		result[table] = retentionCount(t, pool, fmt.Sprintf(`SELECT count(*) FROM %s WHERE encryption='encrypted_v1'`, table))
	}
	return result
}

func allEncryptedCountsZero(counts map[string]int64) bool {
	for _, n := range counts {
		if n != 0 {
			return false
		}
	}
	return true
}

func TestFilingKeyCheckPostgresPlaintextAndConcurrentInitialization(t *testing.T) {
	h, pool := newPostgresHarness(t)
	_ = h
	state, err := EnsureFilingEncryptionKey(t.Context(), pool, nil, true)
	if err != nil || state != FilingEncryptionPlaintext {
		t.Fatalf("无钥匙无记录应允许纯明文: %s %v", state, err)
	}
	state, err = EnsureFilingEncryptionKey(t.Context(), pool, nil, false)
	if err != nil || state != FilingEncryptionPlaintext {
		t.Fatalf("纯明文只读检查应通过: %s %v", state, err)
	}
	keyA := newFilingTestProtector(t)
	keyB := newFilingTestProtector(t)
	type outcome struct {
		state FilingEncryptionKeyState
		err   error
		id    int
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			state, err := EnsureFilingEncryptionKey(context.Background(), pool, keyA, true)
			results <- outcome{state: state, err: err, id: i}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil || second.err != nil {
		t.Fatalf("同钥并发初始化不应失败: %v / %v", first.err, second.err)
	}
	states := map[FilingEncryptionKeyState]int{first.state: 0, second.state: 0}
	states[first.state]++
	states[second.state]++
	if states[FilingEncryptionInitialized] != 1 || states[FilingEncryptionVerified] != 1 {
		t.Fatalf("并发初始化必须恰好一胜者登记、另一输家验证赢家: %+v %+v", first, second)
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_encryption_key_checks`) != 1 {
		t.Fatal("并发初始化产生了多个key-check")
	}
	var fingerprint, scope string
	var version int
	var digest, cipher []byte
	if err := pool.QueryRow(t.Context(), `SELECT key_version,key_fingerprint,canary_scope,canary_plaintext_sha256,canary_ciphertext FROM filing_encryption_key_checks WHERE singleton=1`).Scan(&version, &fingerprint, &scope, &digest, &cipher); err != nil {
		t.Fatal(err)
	}
	if version != 1 || scope != filingKeyCheckScope || fingerprint != keyA.KeyFingerprint() || len(digest) != 32 || len(cipher) < 64 {
		t.Fatalf("初始化记录字段错误 version=%d scope=%q fp=%q", version, scope, fingerprint)
	}
	if bytes.Contains(cipher, digest) {
		t.Fatal("canary密文不能保存明文摘要字节")
	}
	if state, err := EnsureFilingEncryptionKey(t.Context(), pool, keyA, true); err != nil || state != FilingEncryptionVerified {
		t.Fatalf("既有正确钥匙应验证通过且不重写: %s %v", state, err)
	}
	if state, err := EnsureFilingEncryptionKey(t.Context(), pool, keyA, false); err != nil || state != FilingEncryptionVerified {
		t.Fatalf("只读验证应通过: %s %v", state, err)
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, keyB, true); err == nil {
		t.Fatal("合法但错误的钥匙必须拒绝")
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, nil, true); err == nil {
		t.Fatal("已有key-check但缺钥匙必须拒绝明文降级")
	}
	var fingerprintAfter string
	var cipherAfter []byte
	_ = pool.QueryRow(t.Context(), `SELECT key_fingerprint,canary_ciphertext FROM filing_encryption_key_checks WHERE singleton=1`).Scan(&fingerprintAfter, &cipherAfter)
	if fingerprintAfter != fingerprint || !bytes.Equal(cipherAfter, cipher) {
		t.Fatal("失败验证不得覆盖或修复已有key-check")
	}

	// 两个不同合法钥匙同时初始化：只能一个赢家写入，另一个必须验证失败，不得覆盖胜者canary。
	h2, pool2 := newPostgresHarness(t)
	_ = h2
	keyC := newFilingTestProtector(t)
	keyD := newFilingTestProtector(t)
	start = make(chan struct{})
	results = make(chan outcome, 2)
	for i, key := range []*privacy.Protector{keyC, keyD} {
		key := key
		go func() {
			<-start
			state, err := EnsureFilingEncryptionKey(context.Background(), pool2, key, true)
			results <- outcome{state: state, err: err, id: i}
		}()
	}
	close(start)
	r1, r2 := <-results, <-results
	if (r1.err == nil) == (r2.err == nil) {
		t.Fatalf("不同钥匙并发初始化必须恰好一方成功: %+v %+v", r1, r2)
	}
	winner, loser := keyC, keyD
	winnerResult := r1
	if r2.err == nil {
		winnerResult = r2
	}
	if winnerResult.id == 1 {
		winner, loser = keyD, keyC
	}
	if r1.err == nil && r1.state != FilingEncryptionInitialized || r2.err == nil && r2.state != FilingEncryptionInitialized {
		t.Fatal("唯一赢家必须报告initialized")
	}
	if retentionCount(t, pool2, `SELECT count(*) FROM filing_encryption_key_checks`) != 1 {
		t.Fatal("不同钥匙并发产生了多个记录")
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool2, winner, true); err != nil {
		t.Fatalf("胜者应可验证: %v", err)
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool2, loser, false); err == nil {
		t.Fatal("败者错钥必须被拒绝")
	}
}

func TestFilingKeyCheckPostgresRejectsMissingWrongKeyAndTamperWithZeroWrites(t *testing.T) {
	h, pool := newPostgresHarness(t)
	originalTitle := "key-check-secret-title"
	created := h.create(t, "op-keycheck-wrong-create", originalTitle, generationContent, generationRV)
	keyA := newFilingTestProtector(t)
	keyB := newFilingTestProtector(t)
	if state, err := EnsureFilingEncryptionKey(t.Context(), pool, keyA, true); err != nil || state != FilingEncryptionInitialized {
		t.Fatalf("正确钥匙应初始化: %s %v", state, err)
	}
	var fingerprint, scope string
	var version int
	var digest, cipher []byte
	var createdAt string
	readCheck := func() {
		t.Helper()
		if err := pool.QueryRow(t.Context(), `SELECT key_version,key_fingerprint,canary_scope,canary_plaintext_sha256,canary_ciphertext,created_at::text FROM filing_encryption_key_checks WHERE singleton=1`).Scan(&version, &fingerprint, &scope, &digest, &cipher, &createdAt); err != nil {
			t.Fatal(err)
		}
	}
	readCheck()
	origCipher := append([]byte(nil), cipher...)
	origDigest := append([]byte(nil), digest...)
	origFP := fingerprint
	origCreated := createdAt
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, nil, true); err == nil {
		t.Fatal("有key-check缺钥匙必须拒绝")
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, keyB, true); err == nil {
		t.Fatal("有key-check错合法钥匙必须拒绝")
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, keyB, false); err == nil {
		t.Fatal("回填/只读验证错钥必须拒绝")
	}
	var titleBefore string
	var encryptionBefore string
	if err := pool.QueryRow(t.Context(), `SELECT title,encryption FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&titleBefore, &encryptionBefore); err != nil || titleBefore != originalTitle || encryptionBefore != encryptionModePlaintext {
		t.Fatalf("明文夹具错误: %q %q %v", titleBefore, encryptionBefore, err)
	}
	wrongReport, err := EncryptStoredFilingData(t.Context(), pool, keyB)
	if err == nil {
		t.Fatal("错钥回填必须拒绝")
	}
	if wrongReport != (EncryptionBackfillReport{}) {
		t.Fatalf("错钥回填必须零写并返回零报告: %+v", wrongReport)
	}
	if counts := encryptedFilingRowCounts(t, pool); !allEncryptedCountsZero(counts) {
		t.Fatalf("错钥回填后出现密文，明文可能已被吞: %v", counts)
	}
	var titleAfter, encryptionAfter string
	if err := pool.QueryRow(t.Context(), `SELECT title,encryption FROM filing_tasks WHERE id=$1`, created.TaskID).Scan(&titleAfter, &encryptionAfter); err != nil || titleAfter != originalTitle || encryptionAfter != encryptionBefore {
		t.Fatal("错钥拒绝不得改旧明文或摘要")
	}
	readCheck()
	if fingerprint != origFP || !bytes.Equal(digest, origDigest) || !bytes.Equal(cipher, origCipher) || createdAt != origCreated {
		t.Fatal("错钥尝试不得改key-check")
	}
	if _, err := EncryptStoredFilingData(t.Context(), pool, nil); err == nil {
		t.Fatal("缺保护器回填必须拒绝")
	}
	if counts := encryptedFilingRowCounts(t, pool); !allEncryptedCountsZero(counts) {
		t.Fatal("缺钥匙回填后不得出现密文")
	}
	// 正确钥匙：先验证既有canary，再回填，旧明文转为可读密文；幂等第二次全零。
	report, err := EncryptStoredFilingData(t.Context(), pool, keyA)
	if err != nil {
		t.Fatalf("正确钥匙回填失败: %v", err)
	}
	if report.Tasks != 1 || report.Revisions != 1 {
		t.Fatalf("正确钥匙回填计数异常: %+v", report)
	}
	if counts := encryptedFilingRowCounts(t, pool); counts["filing_tasks"] != 1 || counts["filing_task_revisions"] != 1 {
		t.Fatalf("正确回填未加密预期行: %v", counts)
	}
	readCheck()
	if fingerprint != origFP || !bytes.Equal(digest, origDigest) || !bytes.Equal(cipher, origCipher) || createdAt != origCreated {
		t.Fatal("回填不得重写或覆盖key-check")
	}
	enableFilingEncryption(h, keyA)
	detail := h.getTask(t, created.TaskID)
	if detail.Title != originalTitle || string(detail.Content) != generationContent {
		t.Fatalf("正确钥匙回填后API不可读: title=%q", detail.Title)
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, nil, true); err == nil {
		t.Fatal("已有密文和key-check时缺钥匙必须拒绝启动")
	}
	second, err := EncryptStoredFilingData(t.Context(), pool, keyA)
	if err != nil || second != (EncryptionBackfillReport{}) {
		t.Fatalf("回填必须幂等清零: %+v %v", second, err)
	}

	// canary密文、摘要、版本、scope或指纹异常必须fail-closed且绝不覆盖/修复记录。
	corrupt := append([]byte(nil), origCipher...)
	corrupt[len(corrupt)-1] ^= 0x7f
	if _, err := pool.Exec(t.Context(), `UPDATE filing_encryption_key_checks SET canary_ciphertext=$1 WHERE singleton=1`, corrupt); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, keyA, true); err == nil {
		t.Fatal("损坏canary必须拒绝")
	}
	if report, err := EncryptStoredFilingData(t.Context(), pool, keyA); err == nil || report != (EncryptionBackfillReport{}) {
		t.Fatal("canary损坏时回填必须在首事务前拒绝零写")
	}
	readCheck()
	if !bytes.Equal(cipher, corrupt) || !bytes.Equal(digest, origDigest) {
		t.Fatal("损坏canary验证失败不得覆盖/修复记录")
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_encryption_key_checks SET canary_ciphertext=$1 WHERE singleton=1`, origCipher); err != nil {
		t.Fatal(err)
	}
	// 合法Protector但错误scope加密的canary（带匹配明文摘要）：GCM scope认证必须拒绝。
	wrongPlain := bytes.Repeat([]byte{0x42}, filingKeyCheckCanaryBytes)
	wrongDigest := sha256.Sum256(wrongPlain)
	wrongCipher, err := keyA.Encrypt("filing-encryption/key-check/other-scope", wrongPlain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_encryption_key_checks SET canary_ciphertext=$1,canary_plaintext_sha256=$2 WHERE singleton=1`, wrongCipher, wrongDigest[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, keyA, true); err == nil {
		t.Fatal("错误scope密文即使摘要匹配也必须拒绝")
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_encryption_key_checks SET canary_ciphertext=$1,canary_plaintext_sha256=$2 WHERE singleton=1`, origCipher, origDigest); err != nil {
		t.Fatal(err)
	}
	badDigest := append([]byte(nil), origDigest...)
	badDigest[0] ^= 1
	if _, err := pool.Exec(t.Context(), `UPDATE filing_encryption_key_checks SET canary_plaintext_sha256=$1 WHERE singleton=1`, badDigest); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, keyA, true); err == nil {
		t.Fatal("canary摘要篡改必须拒绝")
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_encryption_key_checks SET canary_plaintext_sha256=$1 WHERE singleton=1`, origDigest); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_encryption_key_checks SET key_version=2 WHERE singleton=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, keyA, true); err == nil {
		t.Fatal("未知key-check版本必须拒绝")
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_encryption_key_checks SET key_version=$1 WHERE singleton=1`, version); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_encryption_key_checks SET key_fingerprint=$1 WHERE singleton=1`, strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, keyA, true); err == nil {
		t.Fatal("指纹不匹配必须拒绝")
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_encryption_key_checks SET key_fingerprint=$1 WHERE singleton=1`, origFP); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE filing_encryption_key_checks SET canary_scope='other-scope' WHERE singleton=1`); err == nil {
		t.Fatal("数据库CHECK必须拒绝持久化非固定scope")
	}
	if state, err := EnsureFilingEncryptionKey(t.Context(), pool, keyA, true); err != nil || state != FilingEncryptionVerified {
		t.Fatalf("恢复原canary后应通过: %s %v", state, err)
	}
}

func TestFilingKeyCheckPostgresLegacyEncryptedWithoutCheckFailsClosed(t *testing.T) {
	h, pool := newPostgresHarness(t)
	realKey := newFilingTestProtector(t)
	wrongKey := newFilingTestProtector(t)
	enableFilingEncryption(h, realKey)
	// 模拟PR508早期已有encrypted_v1行但迁移158前没有key-check：只有直接加密写入路径，无Ensure调用。
	created := h.create(t, "op-keycheck-legacy-create", "历史已有密文无key-check", generationContent, generationRV)
	if retentionCount(t, pool, `SELECT count(*) FROM filing_encryption_key_checks`) != 0 {
		t.Fatal("夹具不应已有key-check")
	}
	countsBefore := encryptedFilingRowCounts(t, pool)
	if countsBefore["filing_tasks"] != 1 || countsBefore["filing_task_revisions"] != 1 {
		t.Fatalf("历史密文夹具错误: %v", countsBefore)
	}
	for _, key := range []*privacy.Protector{nil, realKey, wrongKey} {
		if _, err := EnsureFilingEncryptionKey(t.Context(), pool, key, true); err == nil {
			t.Fatal("已有密文但无key-check必须自动/显式均fail-closed，不能盲登记")
		}
	}
	if _, err := EnsureFilingEncryptionKey(t.Context(), pool, nil, false); err == nil {
		t.Fatal("缺失钥匙只读验证也必须拒绝")
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_encryption_key_checks`) != 0 {
		t.Fatal("拒绝场景不得自动写入key-check")
	}
	report, err := EncryptStoredFilingData(t.Context(), pool, realKey)
	if err == nil || report != (EncryptionBackfillReport{}) {
		t.Fatalf("已有密文无check时任何回填必须在首事务前拒绝零写: %+v %v", report, err)
	}
	if report, err := EncryptStoredFilingData(t.Context(), pool, wrongKey); err == nil || report != (EncryptionBackfillReport{}) {
		t.Fatal("错误钥匙更不能盲回填")
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_encryption_key_checks`) != 0 {
		t.Fatal("拒绝回填不得登记key-check")
	}
	countsAfter := encryptedFilingRowCounts(t, pool)
	for table, count := range countsBefore {
		if countsAfter[table] != count {
			t.Fatalf("拒绝回填改了既有行 %s", table)
		}
	}
	if created.TaskID == "" {
		t.Fatal("历史密文夹具未创建任务")
	}
}

func TestFilingKeyCheckPostgresBackfillAutoInitializesThenIdempotent(t *testing.T) {
	h, pool := newPostgresHarness(t)
	key := newFilingTestProtector(t)
	title := "自动初始化后回填可读"
	created := h.create(t, "op-keycheck-auto-create", title, generationContent, generationRV)
	if retentionCount(t, pool, `SELECT count(*) FROM filing_encryption_key_checks`) != 0 {
		t.Fatal("夹具初始不应有key-check")
	}
	report, err := EncryptStoredFilingData(t.Context(), pool, key)
	if err != nil || report.Tasks != 1 || report.Revisions != 1 {
		t.Fatalf("空库首次回填应自动登记key-check后转换: %+v %v", report, err)
	}
	var fingerprint string
	if err := pool.QueryRow(t.Context(), `SELECT key_fingerprint FROM filing_encryption_key_checks WHERE singleton=1`).Scan(&fingerprint); err != nil || fingerprint != key.KeyFingerprint() {
		t.Fatalf("自动初始化记录错误: %q %v", fingerprint, err)
	}
	if retentionCount(t, pool, `SELECT count(*) FROM filing_encryption_key_checks`) != 1 {
		t.Fatal("自动初始化必须单行")
	}
	enableFilingEncryption(h, key)
	if got := h.getTask(t, created.TaskID); got.Title != title {
		t.Fatalf("自动key-check后回填内容不可读: %q", got.Title)
	}
	second, err := EncryptStoredFilingData(t.Context(), pool, key)
	if err != nil || second != (EncryptionBackfillReport{}) {
		t.Fatalf("自动初始化回填幂等第二次全零: %+v %v", second, err)
	}
	if state, err := EnsureFilingEncryptionKey(t.Context(), pool, key, false); err != nil || state != FilingEncryptionVerified {
		t.Fatalf("最终key-check应已验证: %s %v", state, err)
	}
}
