package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"grade-business/internal/access"
)

//go:embed testdata/filing_qingsui.json
var sampleFiling []byte

type fieldAdvice struct {
	FieldID    string   `json:"fieldId"`
	Pass       *bool    `json:"pass"`
	Missing    []string `json:"missingElements"`
	Suggestion string   `json:"suggestionText"`
	Basis      string   `json:"basisNote"`
}

// 用途 固定浏览器抓取的虚构样例，仅经指定隔离会话运行，前后复核同一材料。
// 参数 t 为测试上下文，handler 为真实平台路由，hit 为普通请求入口，op 为运营者会话。
// 返回值 无，契约或资料回填不符时报告错误，不自动重试推理。
func exerciseFilingSample(t *testing.T, handler http.Handler, hit requestAccess, op *http.Cookie) {
	t.Helper()
	var sample struct {
		Values   map[string]string
		Requests []json.RawMessage
	}
	if json.Unmarshal(sampleFiling, &sample) != nil || len(sample.Values) != 127 || len(sample.Requests) != 4 {
		t.Fatal("测试材料与已确认范围不符")
	}
	v := sample.Values
	checkSampleDraft(t, hit, op, v, 0)
	checkSampleMatrices(t, hit, op, v)
	bad := maps.Clone(v)
	bad["form_t1_04_postcode"] = "123"
	bad["report_conclusion_level"] = "第三级"
	checkSampleDraft(t, hit, op, bad, 2)
	verifySampleExport(t, hit, op, bad, "第三级")
	var wrong struct{ CurrentText string }
	if json.Unmarshal(sample.Requests[3], &wrong) != nil || !strings.Contains(wrong.CurrentText, "960笔") {
		t.Fatal("缺少正文矛盾对照")
	}
	prose := maps.Clone(v)
	prose["report_r03_business"] = wrong.CurrentText
	checkSampleDraft(t, hit, op, prose, 0)
	verifySampleExport(t, hit, op, prose, "第二级")
	verifySampleExport(t, hit, op, v, "第二级")

	// 一次性占位在非计费检查通过后创建，由主机保留，阻止流水线重跑重复计费。
	if err := os.Mkdir("/var/tmp/grade-qa-qingsui-retest-e4781605-ea7e8b82-once", 0700); err != nil {
		t.Fatal("未取得一次性调用标记，禁止计费")
	}
	for i, body := range sample.Requests {
		reply := checkSampleAdvice(t, handler, op, i, body)
		if i < 2 && reply.Pass != nil && *reply.Pass && reply.Suggestion != "" {
			updated := maps.Clone(v)
			if i == 1 {
				updated["form_t2_04_business_description"] = strings.Replace(v["form_t2_04_business_description"], "86笔", "143笔", 1)
			}
			updated["report_r03_business"] = reply.Suggestion
			checkSampleDraft(t, hit, op, updated, 0)
			verifySampleExport(t, hit, op, updated, "第二级")
		}
	}
}

// 用途 逐条发送四个预定场景，记录助手返回的业务字段与耗时，禁用请求重放。
// 参数 t 为测试上下文，handler 为平台路由，op 为临时运营者会话，index 为组序，body 为固定虚构请求。
// 返回值 已解析的单空结果，协议或服务异常时测试失败。
func checkSampleAdvice(t *testing.T, handler http.Handler, op *http.Cookie, index int, body []byte) fieldAdvice {
	t.Helper()
	r := httptest.NewRequest("POST", "http://127.0.0.1:18549"+assistantPath+"assist", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(access.ExternalProcessingHeader, "true")
	r.AddCookie(op)
	w := httptest.NewRecorder()
	start := time.Now()
	handler.ServeHTTP(w, r)
	var out fieldAdvice
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.FieldID != "report_r03_business" ||
		out.Pass == nil || out.Missing == nil || out.Basis == "" {
		t.Fatalf("第 %d 组响应异常 HTTP %d，不重试", index+1, w.Code)
	}
	result, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("QINGSUI %d %dms %s", index+1, time.Since(start).Milliseconds(), result)
	if index < 2 && *out.Pass {
		amount := []string{"86笔", "143笔"}[index]
		if !strings.Contains(out.Suggestion, amount) || !strings.Contains(out.Suggestion, "72个") ||
			strings.Contains(out.Suggestion, "不与其他系统") || strings.Contains(out.Suggestion, "960笔") {
			t.Errorf("第 %d 组建议的工位、预约量或互联事实不符", index+1)
		}
	}
	if index == 3 {
		notes := strings.Join(out.Missing, " ")
		if !strings.Contains(notes, "960") || !strings.Contains(notes, "校外") || !strings.Contains(notes, "公众") {
			t.Error("错误正文中的数量、服务范围或服务对象未明确定位，请逐项复核")
		}
		if *out.Pass || len(out.Missing) == 0 || out.Suggestion != "" {
			t.Error("错误正文没有被明确拦下或被提供了替代文本")
		}
	} else if !*out.Pass || len(out.Missing) != 0 {
		t.Errorf("第 %d 组未通过，请核实具体理由", index+1)
	}
	return out
}

// 用途 对比基准、结构错误、仅正文冲突、采纳建议四种快照。
// 参数 t 为测试上下文，hit 为平台请求器，op 为运营者会话，v 为样例，want 为预期规则问题数。
// 返回值 无，核对检查总数、问题及关联定位。
func checkSampleDraft(t *testing.T, hit requestAccess, op *http.Cookie, v map[string]string, want int) {
	t.Helper()
	got := hit(op, "POST", assistantPath+"preflight", map[string]any{"fieldValues": v}, 200)
	var result struct {
		CheckedCount int
		Issues       []struct {
			FieldID, Code   string
			RelatedFieldIDs []string
		}
	}
	if json.Unmarshal(got.Body.Bytes(), &result) != nil || result.CheckedCount != 212 || len(result.Issues) != want {
		t.Fatal("全量预检结果不符")
	}
	if want == 2 {
		a, b := result.Issues[0], result.Issues[1]
		if a.Code != "format" || a.FieldID != "form_t1_04_postcode" || b.Code != "level" ||
			b.FieldID != "form_t3_03_level" || !strings.Contains(strings.Join(b.RelatedFieldIDs, ","), "report_conclusion_level") {
			t.Fatal("错项定位不符")
		}
	}
	t.Logf("QINGSUI preflight %d %d", result.CheckedCount, len(result.Issues))
}

// 用途 解压两个 Word，核对真实选项、结论、完整正文和材料包摘要。
// 参数 t 为测试上下文，hit 为平台请求器，op 为运营者会话，v 为样例，level 为待核实的结论。
// 返回值 无，缺少指定内容或文件损坏时失败。
func verifySampleExport(t *testing.T, hit requestAccess, op *http.Cookie, v map[string]string, level string) {
	t.Helper()
	resp := hit(op, "POST", assistantPath+"export", map[string]any{"fieldValues": v}, 200)
	raw := resp.Body.Bytes()
	bundle, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(bundle.File) != 2 {
		t.Fatal("材料包损坏")
	}
	for name, expected := range map[string][]string{
		"1_网络安全等级保护备案表.docx":    {"☑43教育", "□37国土资源", "□60自然资源", v["form_t2_04_business_description"]},
		"2_信息系统安全等级保护定级报告.docx": {v["report_r03_business"], "最终确定" + v["report_title_name"] + "的网络安全保护等级为" + level},
	} {
		data, err := bundle.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := io.ReadAll(data)
		data.Close()
		if err != nil {
			t.Fatal(err)
		}
		text := sampleWordText(t, doc)
		for _, value := range expected {
			if value == "" || !strings.Contains(text, strings.Join(strings.Fields(value), "")) {
				t.Fatalf("%s 回填不符", name)
			}
		}
	}
	t.Logf("QINGSUI export %s %x", level, sha256.Sum256(raw))
}

// 用途 合并 Word 分散在不同文本节点中的文字，忽略分页空白。
// 参数 t 为测试上下文，doc 为内层 Word 文件字节。
// 返回值 无空白的正文，损坏时测试失败。
func sampleWordText(t *testing.T, doc []byte) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(doc), int64(len(doc)))
	if err != nil {
		t.Fatal(err)
	}
	file, err := z.Open("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoder := xml.NewDecoder(file)
	var text strings.Builder
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if run, ok := token.(xml.CharData); ok {
			text.Write(run)
		}
	}
	return strings.Join(strings.Fields(text.String()), "")
}

// 用途 逐一核对两张报告矩阵，按模板行列对照表三、报告正文和汇总表。
// 参数 t 为本次测试，hit 为平台入口，op 为隔离运营者，values 为基准稿。
// 返回值 无，交叉点与分项的任一定位错误或误报多选时中止。
func checkSampleMatrices(t *testing.T, hit requestAccess, op *http.Cookie, values map[string]string) {
	t.Helper()
	rows := []string{"合法权益", "社会秩序和公共利益", "国家安全或地区安全、国计民生"}
	columns := []string{"一般损害", "严重损害", "特别严重损害"}
	// 独立对照原版 Word 的印刷等级，避免直接复用服务端的判定结果。
	printed := [3][3]int{{1, 2, 2}, {2, 3, 4}, {4, 5, 5}}
	for i, side := range []string{"information", "service"} {
		id := "report_" + side + "_matrix"
		prefix := []string{"form_t3_01_", "form_t3_02_"}[i]
		impact := prefix + "impact"
		data := maps.Clone(values)
		for r, row := range rows {
			for c, col := range columns {
				data[id] = row + "·" + col
				want := map[string][]string{}
				if data[id] != values[impact] {
					want["conflict"] = []string{impact}
				}
				if printed[r][c] != 2 {
					want["level"] = []string{prefix + "level", "report_" + side + "_level", "report_summary_" + side}
				}
				checkMatrixLinks(t, hit, op, data, id, want)
			}
		}
		data[id] = "合法权益·一般损害"
		verifySampleExport(t, hit, op, data, "第二级")
		data[id] = values[id]
		data[impact] = "合法权益·一般损害；" + values[impact]
		checkSampleDraft(t, hit, op, data, 0)
		t.Logf("QINGSUI matrix %s 9/9 同级错项、异级冲突、多选和草稿均通过", side)
	}
}

// 用途 核实命中的规则、定位字段及相关栏位集合。
// 参数 t 为测试，hit 为路由，op 为隔离会话，data 为材料，id 为目标矩阵，want 为预期关联。
// 返回值 无，缺项、多报或指向错误时失败。
func checkMatrixLinks(t *testing.T, hit requestAccess, op *http.Cookie, data map[string]string, id string, want map[string][]string) {
	t.Helper()
	got := hit(op, "POST", assistantPath+"preflight", map[string]any{"fieldValues": data}, 200)
	var result struct {
		CheckedCount int
		Issues       []struct {
			FieldID, Code   string
			RelatedFieldIDs []string
		}
	}
	if json.Unmarshal(got.Body.Bytes(), &result) != nil || result.CheckedCount != 212 || len(result.Issues) != len(want) {
		t.Fatal("矩阵检查范围不符", id, data[id])
	}
	for _, issue := range result.Issues {
		peers, ok := want[issue.Code]
		slices.Sort(peers)
		slices.Sort(issue.RelatedFieldIDs)
		if !ok || issue.FieldID != id || !slices.Equal(peers, issue.RelatedFieldIDs) {
			t.Fatal("矩阵定位不符", id, data[id], issue.Code)
		}
		delete(want, issue.Code)
	}
}
