package aireview

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestValidatePaddleRoute(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "paddle.token")
	if err := os.WriteFile(tokenFile, []byte("synthetic-paddle-token-1234567890"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, url, token string
		valid            bool
	}{
		{"本机回环隧道", "http://127.0.0.1:18596", "paddle.token", true},
		{"HTTPS远端网关", "https://gpu.example.invalid", "paddle.token", true},
		{"拒绝明文远端", "http://gpu.example.invalid", "paddle.token", false},
		{"拒绝缺失令牌", "http://127.0.0.1:18596", "missing.token", false},
		{"拒绝空地址", "", "paddle.token", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath := filepath.Join(dir, tc.name+".json")
			raw, _ := json.Marshal(map[string]any{"url": tc.url, "token_file": tc.token})
			if err := os.WriteFile(cfgPath, raw, 0600); err != nil {
				t.Fatal(err)
			}
			_, _, err := validatePaddleRoute(cfgPath)
			if (err == nil) != tc.valid {
				t.Fatalf("got err=%v want valid=%v", err, tc.valid)
			}
		})
	}
}

// TestV2EngineExecuteWithWatermarkAndSymlinkHotSwap 用途：验证去水印审核、结果分组和原件绑定。
// 参数：t 为测试上下文。
// 返回值：无，执行或投影不符合约定时报告失败。
func TestV2EngineExecuteWithWatermarkAndSymlinkHotSwap(t *testing.T) {
	base := t.TempDir()
	const wantToken = "synthetic-test-bearer-token-0123456789"
	originalBytes := []byte("%PDF-1.4\noriginal-with-watermark\n%%EOF\n")
	cleanBytes := []byte("%PDF-1.4\nclean-without-watermark\n%%EOF\n")
	origSHA := hashBytes(originalBytes)
	cleanSHA := hashBytes(cleanBytes)

	var predictStatus atomic.Int32
	var seenAuth string
	var seenBody []byte
	paddleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/predict" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if status := predictStatus.Load(); status != 0 {
			http.Error(w, "private gateway details", int(status))
			return
		}
		seenAuth = r.Header.Get("Authorization")
		seenBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/zip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("PK\x05\x06" + strings.Repeat("\x00", 18)))
	}))
	defer paddleSrv.Close()

	relA := filepath.Join(base, "releases", "rel-a", "bin")
	relB := filepath.Join(base, "releases", "rel-b", "bin")
	if err := os.MkdirAll(relA, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(relB, 0755); err != nil {
		t.Fatal(err)
	}
	currentLink := filepath.Join(base, "current")
	if err := os.Symlink(filepath.Join(base, "releases", "rel-a"), currentLink); err != nil {
		t.Fatal(err)
	}

	writeBin := func(dir, name, code string) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/usr/bin/env python3\n"+code), 0755); err != nil {
			t.Fatal(err)
		}
	}

	wmCode := `import json, pathlib, sys
src, dst = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2])
dst.write_bytes(b"%PDF-1.4\nclean-without-watermark\n%%EOF\n")
print(json.dumps({"status": "modified", "effective_path": str(dst)}))
`
	parserCode := `import hashlib, json, pathlib, sys
args = sys.argv[1:]
pdf_path = pathlib.Path(args[args.index("-pdf") + 1])
out_path = pathlib.Path(args[args.index("-out") + 1])
sha = hashlib.sha256(pdf_path.read_bytes()).hexdigest()
doc = {"contract": "dbdp-report-v2", "meta": {"contract_version": "2.1", "source_sha256": sha, "total_pages": 2}}
out_path.write_text(json.dumps(doc), encoding="utf-8")
`
	reviewerCode := `import hashlib, json, pathlib, sys
cmd = sys.argv[1]
args = sys.argv[2:]
if cmd == "doctor":
    print(json.dumps({"verified": True, "contract": "dbdp-report-v2"}))
elif cmd == "run":
    inp = pathlib.Path(args[args.index("--input") + 1])
    pdf = pathlib.Path(args[args.index("--pdf") + 1])
    out = pathlib.Path(args[args.index("--out") + 1])
    tenant = args[args.index("--tenant") + 1]
    scope = args[args.index("--scope") + 1]
    semantic = "--semantic" in args
    out.mkdir(parents=True, exist_ok=True)
    pub_sha = hashlib.sha256(inp.read_bytes()).hexdigest()
    pdf_sha = hashlib.sha256(pdf.read_bytes()).hexdigest()
    review = {
        "contract": "dbdr-review-v2",
        "run": {
            "run_id": "v2-run-001",
            "status": "COMPLETED_WITH_GAPS",
            "execution_mode": "DETERMINISTIC_WITH_SEMANTIC" if semantic else "OFFLINE_DETERMINISTIC",
            "tenant_id": tenant,
            "access_scope": scope,
            "code_revision": "test-rev",
            "input_contract": "dbdp-report-v2",
            "input_sha256": pub_sha,
            "source_sha256": pdf_sha,
            "semantic_review_enabled": semantic,
        },
        "profile": {"total_pages": 2, "target_pages": 2},
        "summary": {"substantive_errors": 1, "review_queue_items": 1, "parser_not_run": 1, "ledger_units": 3},
        "coverage": [],
        "issues": [{
            "issue_id": "ISS-001",
            "severity": "SUBSTANTIVE_ERROR",
            "source": "DETERMINISTIC",
            "domain": "CH6",
            "code": "CH6_TOTAL_MISMATCH",
            "title": "第6章合计项数与各安全类分项之和不一致",
            "summary": "表6-1合计值与分项之和存在偏差。",
            "observed": "合计行记为 100 项",
            "expected": "各安全类分项共 98 项",
            "verification_note": "已核对原件合计行。",
            "calculation": {"formula": "sum(categories)", "reported": "100", "recomputed_exact": "98"},
            "evidences": [{"path": "overall_evaluation.reported_totals", "pages": [2], "quote": "总计 100 项"}],
            "suggested_action": "请核对表6-1合计行。"
        }],
        "review_queue": [{"item_id": "RQ-001", "title": "待人工核实条目", "evidences": [{"pages": [1], "quote": "待核原文摘录"}]}],
        "gaps": [{"gap_id": "GAP-001", "kind": "PARSER_NOT_RUN", "domain": "FRONT", "code": "FRONT_OFFLINE", "pages": [1], "reason": "离线模式未执行前置视觉核验"}],
        "ledger": [{"unit_id": "V5", "domain": "CH6", "verifier": "math", "status": "ISSUE", "issue_ids": ["ISS-001"], "pages": [2]},
                   {"unit_id": "V6", "status": "REVIEW_QUEUE"}, {"unit_id": "V7", "status": "GAP"}]
    }
    (out / "review.json").write_text(json.dumps(review, ensure_ascii=False), encoding="utf-8")
    print(json.dumps({"run_id": "v2-run-001", "status": "COMPLETED_WITH_GAPS"}))
elif cmd == "verify":
    print(json.dumps({"verified": True, "contract": "dbdr-review-v2", "run_id": "v2-run-001", "status": "COMPLETED_WITH_GAPS"}))
else:
    sys.exit(2)
`
	for _, dir := range []string{relA, relB} {
		writeBin(dir, "pdf-watermark", wmCode)
		writeBin(dir, "dbparser2", parserCode)
		writeBin(dir, "lpreview2", reviewerCode)
	}

	cfgDir := filepath.Join(base, "config")
	if err := os.MkdirAll(cfgDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "paddle.token"), []byte(wantToken+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	paddleJSON, _ := json.Marshal(map[string]any{"url": paddleSrv.URL, "token_file": "paddle.token", "timeout_seconds": 30})
	if err := os.WriteFile(filepath.Join(cfgDir, "paddle.json"), paddleJSON, 0600); err != nil {
		t.Fatal(err)
	}
	runnerPath := filepath.Join(cfgDir, "runner.json")
	runnerJSON, _ := json.Marshal(CLIConfig{
		ParserBinary:     filepath.Join(currentLink, "bin", "dbparser2"),
		ParserContract:   v2ParserContract,
		WatermarkBinary:  filepath.Join(currentLink, "bin", "pdf-watermark"),
		ReviewerBinary:   filepath.Join(currentLink, "bin", "lpreview2"),
		PaddleConfig:     filepath.Join(cfgDir, "paddle.json"),
		ProcessingNotice: "v2 测试说明",
		TimeoutSeconds:   60,
		MaxPages:         100,
		ParserCalls:      -1,
		ReviewCalls:      128,
		MaxTokens:        0,
	})
	if err := os.WriteFile(runnerPath, runnerJSON, 0600); err != nil {
		t.Fatal(err)
	}

	engine, err := LoadEngine(runnerPath)
	if err != nil {
		t.Fatalf("LoadEngine failed: %v", err)
	}
	initialProfile := engine.Profile()

	// 模拟 CI/CD 在服务不重启的情况下原子切换 current 软链到新版本 rel-b
	nextLink := filepath.Join(base, "current.next")
	if err := os.Symlink(filepath.Join(base, "releases", "rel-b"), nextLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(nextLink, currentLink); err != nil {
		t.Fatal(err)
	}
	if engine.Profile() != initialProfile {
		t.Fatal("软链热更新不应导致运行中 profile 变化")
	}

	workDir := filepath.Join(base, "run-1")
	if err := os.Mkdir(workDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "original.pdf"), originalBytes, 0600); err != nil {
		t.Fatal(err)
	}
	job := Job{
		ID:           "00000000-0000-0000-0000-000000000010",
		ReportID:     "00000000-0000-0000-0000-000000000020",
		SourceSHA256: origSHA,
		Pages:        "1-2",
		Mode:         modeDeterministic,
	}
	if err := freezeFocus(workDir, "1", 2); err != nil {
		t.Fatal(err)
	}
	var stages []string
	out, err := engine.Execute(t.Context(), Input{Job: job, Directory: workDir}, func(s string) error {
		stages = append(stages, s)
		return nil
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !slices.Equal(stages, []string{"PARSING", "REVIEWING", "VALIDATING"}) {
		t.Fatalf("stages = %v", stages)
	}
	if seenAuth != "Bearer "+wantToken {
		t.Fatalf("unexpected auth header: %q", seenAuth)
	}
	if string(seenBody) != string(cleanBytes) {
		t.Fatalf("GPU 应收到去水印视图而非原件")
	}
	if _, err := os.Stat(filepath.Join(workDir, "clean-view.pdf")); !os.IsNotExist(err) {
		t.Fatalf("临时去水印文件应在任务结束后清理")
	}
	status, err := ValidateResult(out.Result, job, out.PublicationSHA256)
	if err != nil || status != "COMPLETED_WITH_GAPS" {
		t.Fatalf("ValidateResult got status=%q err=%v", status, err)
	}

	// 验证页面及下载使用同一份正式问题清单。
	var view pageView
	if err := projectPageItems(out.Result, job, &view, nil); err != nil {
		t.Fatalf("projectPageItems failed: %v", err)
	}
	if !slices.Equal(view.FocusPages, []int{1}) {
		t.Fatalf("未保留筛选页 %v", view.FocusPages)
	}
	if len(view.Items) != 1 {
		t.Fatalf("expected 1 page item, got %d", len(view.Items))
	}
	item := view.Items[0]
	if item.ID != "issue:ISS-001" || item.Priority != "P0" || item.Category != "ISSUE" || item.Source != "DETERMINISTIC" || item.Domain != "CH6" || item.Primary == nil || *item.Primary != 2 {
		t.Fatalf("unexpected projected item: %+v", item)
	}
	if item.NumericSummary == nil || item.NumericSummary.PrintedTotal != "100" || item.NumericSummary.Computed != "98" || item.NumericSummary.Difference != "+2" {
		t.Fatalf("unexpected numeric summary: %+v", item.NumericSummary)
	}
	if view.Summary == nil || view.Summary.SubstantiveErrors != 1 {
		t.Fatalf("unexpected view summary: %+v", view.Summary)
	}
	if item.Reason != "表6-1合计值与分项之和存在偏差。" {
		t.Fatalf("问题说明应只保留摘要：%q", item.Reason)
	}
	if item.Observed != "合计行记为 100 项" || item.Expected != "各安全类分项共 98 项" ||
		item.VerificationNote != "已核对原件合计行。" {
		t.Fatalf("报告记录、预期或核证说明未独立保留：%+v", item)
	}
	viewJSON, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	markdown := renderPageMarkdown(view.Items)
	for _, text := range []string{`"review_queue"`, "RQ-001", "待人工核实条目", "待核原文摘录"} {
		if !strings.Contains(string(out.Result), text) || !strings.Contains(string(viewJSON), text) ||
			strings.Contains(markdown, text) {
			t.Fatalf("待核实内容应进入归档和页面，且不进入正式问题下载：%q", text)
		}
	}
	for _, hidden := range []string{"GAP-001", "离线模式未执行前置视觉核验"} {
		if !strings.Contains(string(out.Result), hidden) || strings.Contains(string(viewJSON), hidden) || strings.Contains(markdown, hidden) {
			t.Fatalf("归档应保留且页面及下载应过滤 %q", hidden)
		}
	}
	for _, key := range []string{`"review_queue_items"`, `"parser_not_run"`, `"gaps"`, `"ledger"`} {
		if !strings.Contains(string(out.Result), key) || strings.Contains(string(viewJSON), key) {
			t.Fatalf("归档数据不应进入页面字段 %s", key)
		}
	}
	for _, text := range []string{"正式问题共 1 条", item.Title, item.Reason, "复算值** 98", "第 2 页原文** 总计 100 项"} {
		if !strings.Contains(markdown, text) {
			t.Errorf("下载缺少 %q", text)
		}
	}

	// 验证防篡改校验：修改原件摘要、权限域或模式必须拒收
	outside := job
	outside.Pages = "1"
	if _, err := ValidateResult(out.Result, outside, out.PublicationSHA256); err == nil {
		t.Fatal("不得移除越界证据检查")
	}
	tampered := job
	tampered.SourceSHA256 = cleanSHA
	if _, err := ValidateResult(out.Result, tampered, out.PublicationSHA256); err == nil {
		t.Fatal("未拒收原件摘要错配的 v2 结果")
	}
	semanticJob := job
	semanticJob.Mode = modeSemantic
	if _, err := ValidateResult(out.Result, semanticJob, out.PublicationSHA256); err == nil {
		t.Fatal("未拒收离线结果冒充语义审核")
	}
	for status, want := range map[int]string{401: "OCR_AUTH_FAILED", 503: "OCR_UNAVAILABLE", 500: "OCR_FAILED"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "original.pdf"), originalBytes, 0600); err != nil {
			t.Fatal(err)
		}
		predictStatus.Store(int32(status))
		_, err := engine.Execute(t.Context(), Input{Job: job, Directory: dir}, func(string) error { return nil })
		if err == nil || engineFailureCode(err) != want || strings.Contains(err.Error(), "private") {
			t.Fatalf("HTTP %d 错误分流 %v", status, err)
		}
	}
	predictStatus.Store(0)
	for _, tc := range []struct{ stage, want string }{
		{"parse", "PARSER_FAILED"}, {"doctor", "PARSER_INTAKE_FAILED"}, {"run", "REVIEWER_FAILED"}, {"verify", "RESULT_VERIFY_FAILED"}, {"invalid", "RESULT_IDENTITY_INVALID"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "original.pdf"), originalBytes, 0600); err != nil {
				t.Fatal(err)
			}
			writeBin(relB, "dbparser2", parserCode)
			script := reviewerCode
			switch tc.stage {
			case "parse":
				writeBin(relB, "dbparser2", "raise SystemExit(3)")
			case "invalid":
				script = strings.Replace(script, `"pages": [2]`, `"pages": [3]`, 1)
			default:
				script = "import sys\nif sys.argv[1]=='" + tc.stage + "': raise SystemExit(4)\n" + script
			}
			writeBin(relB, "lpreview2", script)
			out, err := engine.Execute(t.Context(), Input{Job: job, Directory: dir}, func(string) error { return nil })
			if err == nil || len(out.Result) != 0 || engineFailureCode(err) != tc.want {
				t.Fatalf("错误分流 %v，期望 %s", err, tc.want)
			}
		})
	}

}

// TestV2ReviewQueueProjection 用途：验证待核实项的独立身份、核证信息和页级证据。
// 参数：t 为测试上下文。
// 返回值：无，内容丢失、越界或混入正式问题时报告失败。
func TestV2ReviewQueueProjection(t *testing.T) {
	raw := []byte(`{
		"contract":"dbdr-review-v2",
		"review_queue":[
			{"item_id":"1","domain":"CH6","code":"R1","title":"待核对记录",
			 "summary":"需核对原件","observed":"记录甲","expected":"记录乙",
			 "original_severity":"SUBSTANTIVE_ERROR","verification_status":"UNCLEAR",
			 "verification_note":"印迹不清","evidences":[
				{"pages":[3,2,2],"quote":"记录甲"},{"pages":[1],"quote":"范围外"}]},
			{"item_id":"2","code":"R2","evidences":[]}
		]
	}`)
	view := pageView{Items: []pageItem{}}
	if err := projectPageItems(raw, Job{Pages: "2-3"}, &view, nil); err != nil {
		t.Fatal(err)
	}
	if len(view.Items) != 0 || len(view.ReviewQueue) != 2 {
		t.Fatalf("待核实项分组错误：%+v", view)
	}
	item := view.ReviewQueue[0]
	if item.ID != "review:1" || item.Type != "FINDING" || item.Category != "REVIEW_QUEUE" ||
		item.Priority != "" || item.Decision != nil || item.Title != "待核对记录" ||
		item.Domain != "CH6" || item.Code != "R1" || item.Reason != "需核对原件" ||
		item.Observed != "记录甲" || item.Expected != "记录乙" ||
		item.VerificationStatus != "UNCLEAR" || item.VerificationNote != "印迹不清" {
		t.Fatalf("待核实项内容错误：%+v", item)
	}
	if item.Primary == nil || *item.Primary != 3 || !slices.Equal(item.Pages, []int{2, 3}) ||
		!slices.Equal(item.Quotes, []pageQuote{{3, "记录甲"}, {2, "记录甲"}}) {
		t.Fatalf("待核实项证据错误：%+v", item)
	}
	if other := view.ReviewQueue[1]; other.Title != "R2" || other.Primary != nil || len(other.Pages) != 0 {
		t.Fatalf("未定位项丢失或被错误定位：%+v", other)
	}
}

func TestSupportedAppendixVersionAndExactNumericDifference(t *testing.T) {
	for version, want := range map[string]bool{
		"2.2": false, "2.3": true, "2.7": true, "2.9": true, "2.10": true,
		"1.9": false, "3.0": false, "2.3.1": false, "v2.9": false, "": false,
	} {
		if got := isSupportedAppendixVersion(version); got != want {
			t.Errorf("isSupportedAppendixVersion(%q) = %v, want %v", version, got, want)
		}
	}
	for _, tc := range []struct{ reported, recomputed, want string }{
		{"100", "98", "+2"},
		{"98", "100", "-2"},
		{"85.5%", "82.0%", "+3.5%"},
		{"82.55", "82.5", "+0.05"},
		{"82.5", "247/3", "+1/6"},
		{"90.5", "181/2", ""},
		{"85%", "85/100", ""},
		{"100 项", "98", ""},
	} {
		if got := exactNumericDifference(tc.reported, tc.recomputed); got != tc.want {
			t.Errorf("exactNumericDifference(%q, %q) = %q, want %q", tc.reported, tc.recomputed, got, tc.want)
		}
	}

	raw := []byte(`{
		"contract":"dbdr-review-v2",
		"issues":[{
			"issue_id":"CALC-1","severity":"SUBSTANTIVE_ERROR","source":"DETERMINISTIC",
			"domain":"CH6","code":"SCORE_MISMATCH","title":"综合得分偏差","summary":"报载得分高于精确复算值",
			"calculation":{"formula":"100 - sum(loss)","reported":"88.5","recomputed_exact":"175/2","recomputed_decimal":"87.5","operands":{"扣分合计":"12.5","满分":"100"}},
			"evidences":[{"pages":[5],"quote":"综合得分 88.5"}]
		}]
	}`)
	var view pageView
	if err := projectPageItems(raw, Job{Pages: "1-10"}, &view, nil); err != nil {
		t.Fatal(err)
	}
	ns := view.Items[0].NumericSummary
	if ns == nil || ns.Difference != "+1" || ns.Operands["扣分合计"] != "12.5" || ns.Operands["满分"] != "100" {
		t.Fatalf("数值摘要与操作数投影不正确：%+v", ns)
	}
}
