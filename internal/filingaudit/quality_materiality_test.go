package filingaudit

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestQualityPublicationRequiresMaterialEvidence 用途 验证终审拦截文风噪音并保留四类有据问题。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestQualityPublicationRequiresMaterialEvidence(t *testing.T) {
	doc := Document{AttachmentID: "form", FileName: "备案表.docx", Kind: form}
	first := doc.evidenceAt("第 1 段", "对外服务应配备3台服务器")
	second := doc.evidenceAt("第 2 段", "对外服务配备5台服务器")
	pair := []Evidence{first, second}
	testCases := []struct {
		name, category, kind, message, wrong, correct, alternative string
		refs                                                       []Evidence
		wantKeep                                                   bool
	}{
		{name: "主观细化", category: "business_description", kind: "unclear",
			message: "业务描述略显笼统，建议进一步细化操作流程", refs: pair[:1]},
		{name: "重复模板噪音", category: "text", kind: "duplicate",
			message: "同一句在两处重复出现", refs: pair[:1]},
		{name: "事实冲突缺一侧", category: "system_description", kind: "fact_conflict",
			message: "服务器数量前后相差2台", refs: pair[:1]},
		{name: "事实冲突同一句反复引用", category: "system_description", kind: "fact_conflict",
			message: "服务器数量前后相差2台", refs: []Evidence{first, first}},
		{name: "事实冲突有双边证据", category: "system_description", kind: "fact_conflict",
			message: "服务器数量前后相差2台", refs: pair, wantKeep: true},
		{name: "错字和修订均可核对", category: "text", kind: "spelling_error",
			message: "数据库服物器的物应改为务", wrong: "服物器", correct: "服务器",
			refs: []Evidence{doc.evidenceAt("第 3 段", "数据库服物器")}, wantKeep: true},
		{name: "英文技术名称错字", category: "text", kind: "spelling_error", message: "服务模式缩写写错",
			wrong: "laaS", correct: "IaaS", refs: []Evidence{doc.evidenceAt("第 4 段", "laaS 服务")}, wantKeep: true},
		{name: "资本化与连字符", category: "text", kind: "spelling_error", message: "统一无线协议拼写",
			wrong: "WIFI", correct: "Wi-Fi", refs: []Evidence{doc.evidenceAt("第 5 段", "采用WIFI连接")}},
		{name: "未引用错词", category: "text", kind: "spelling_error", message: "纸面数字有错",
			wrong: "服物器", correct: "服务器", refs: pair[:1]},
		{name: "标准编号误引", category: "text", kind: "citation_error", message: "正文引用错一位编号",
			wrong: "GB/T 28021-2019", correct: "GB/T 28022-2019",
			refs: []Evidence{doc.evidenceAt("第 6 段", "参照 GB/T 28021-2019")}, wantKeep: true},
		{name: "只有文风评价", category: "text", kind: "material_ambiguity", message: "语序可再调整",
			wrong: "应配备", refs: pair[:1]},
		{name: "严重歧义有两种意思", category: "text", kind: "material_ambiguity",
			message: "六台是合计还是各机房数量",
			wrong:   "两个机房配备六台", correct: "两个机房共配备六台", alternative: "每个机房配备六台",
			refs: []Evidence{doc.evidenceAt("第 7 段", "两个机房配备六台服务器")}, wantKeep: true},
		{name: "仅有词汇不同但没有互斥事实", category: "system_description", kind: "inconsistent",
			message: "术语前后不一致", refs: pair[:1]},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{"category": tc.category, "type": tc.kind, "severity": "advisory",
				"message": tc.message, "wrong": tc.wrong, "correct": tc.correct, "alternative": tc.alternative,
				"evidence": tc.refs}
			quality := decodeMaterialQualityFixture(t, payload)
			coverage := &Coverage{Quality: &QualityReview{Status: "complete", Findings: []QualityFinding{quality}}}
			result := BuildAuditConclusions(coverage, nil, doc)
			if (len(result) != 0) != tc.wantKeep || (len(coverage.Quality.Findings) != 0) != tc.wantKeep {
				t.Fatalf("期望保留=%t，实际发布=%+v", tc.wantKeep, result)
			}
		})
	}
}

// decodeMaterialQualityFixture 用途 构造与持久化质量回执相同的测试数据。
// 参数 t、payload 为测试上下文及模拟质量意见的 JSON 字段。
// 返回值 解码后的质量意见。失败时终止本测试。
func decodeMaterialQualityFixture(t *testing.T, payload map[string]any) QualityFinding {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var finding QualityFinding
	if err := json.Unmarshal(raw, &finding); err != nil {
		t.Fatal(err)
	}
	return finding
}

// TestQualityPublicationPreservesIndependentSpellingFinding 用途 验证跨审核域归并不吞掉错字结论。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestQualityPublicationPreservesIndependentSpellingFinding(t *testing.T) {
	doc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report}
	ref := doc.evidenceAt("第 10 段", "服务器区部署应用服务器和数据库服物器")
	coverage := &Coverage{
		Subchecks: []AuditSubcheck{
			{RuleID: "unit_information", Key: "filing_unit_type_selection", Title: "单位类型勾选",
				Message: "单位类型缺少可定位的实际勾选依据", Status: "insufficient_evidence"},
		},
		Quality: &QualityReview{Findings: []QualityFinding{
			{Category: "text", Type: "spelling_error", Severity: "advisory", Message: "服物器应为服务器",
				Wrong: "服物器", Correct: "服务器", Evidence: []Evidence{ref}},
		}},
	}
	result := BuildAuditConclusions(coverage, nil, doc)
	if !slices.ContainsFunc(result, func(item AuditConclusion) bool {
		return item.Conclusion == "attention" && item.Title == "文字质量" && item.Quality &&
			len(item.Evidence) == 1 && item.Evidence[0].Quote == ref.Quote
	}) || !slices.ContainsFunc(result, func(item AuditConclusion) bool {
		return item.Conclusion == "pending" && item.CheckKey == "filing_unit_type_selection"
	}) {
		t.Fatalf("错字与单位类型待核应独立发布：%+v", result)
	}
}

// TestQualityPublishesLocatedWireFindings 用途 校验模型回包中的事实冲突与错字经原件回查后发布关注。
// 参数 t 为含合成备案表、定级报告及回包的测试上下文。
// 返回值 无。
func TestQualityPublishesLocatedWireFindings(t *testing.T) {
	formDoc := Document{AttachmentID: "form", FileName: "备案表.docx", Kind: form,
		Lines: []Line{
			{Location: "第 17 段", Text: "☑3与本单位其他系统连接（业务管理系统）"},
			{Location: "第 18 段", Text: "地理服务范围：省内"},
			{Location: "第 19 段", Text: "地理服务范围：省内"},
		}}
	reportDoc := Document{AttachmentID: "report", FileName: "定级报告.docx", Kind: report,
		Lines: []Line{
			{Location: "第 5 段", Text: "本系统与其他信息系统无网络互联。"},
			{Location: "第 6 段", Text: "本系统于2024年5月正式投运，2025年7月才开始建设。"},
			{Location: "第 7 段", Text: "本系统提供用户限管理和信息查询功能。"},
			{Location: "第 8 段", Text: "本系统部署数据库服物器，通过 HTPPS 接入，提供 IaaS 服务。"},
			{Location: "第 9 段", Text: "系统使用有线网络（不使用 WIFI）。"},
			{Location: "第 10 段", Text: "云平台备案编号：3123456199001021234"},
		}}
	docs := []Document{formDoc, reportDoc}
	raw := []byte(`{"findings":[
		{"category":"system_description","type":"fact_conflict","severity":"advisory","message":"备案表勾选与本单位其他系统连接，报告称无网络互联",
		 "evidence":[{"fileName":"备案表.docx","location":"表二 07","quote":"☑3与本单位其他系统连接（业务管理系统）"},{"fileName":"定级报告.docx","location":"第 5 段","quote":"本系统与其他信息系统无网络互联"}]},
		{"category":"system_description","type":"fact_conflict","severity":"advisory","message":"报告所载投运时间早于开始建设时间",
		 "evidence":[{"fileName":"定级报告.docx","location":"第 6 段","quote":"2024年5月正式投运"},{"fileName":"定级报告.docx","location":"第 6 段","quote":"2025年7月才开始建设"}]},
		{"category":"business_description","type":"spelling_error","severity":"advisory","message":"用户限管理漏了权字","wrong":"用户限管理","correct":"用户权限管理",
		 "evidence":[{"fileName":"定级报告.docx","location":"第 7 段","quote":"限管理和信息查询"}]},
		{"category":"system_description","type":"spelling_error","severity":"advisory","message":"服物器应为服务器","wrong":"服物器","correct":"服务器",
		 "evidence":[{"fileName":"定级报告.docx","location":"第 8 段","quote":"部署数据库服物器"}]},
		{"category":"text","type":"spelling_error","severity":"advisory","message":"接入协议 HTPPS 应为 HTTPS","wrong":"HTPPS","correct":"HTTPS",
		 "evidence":[{"fileName":"定级报告.docx","location":"第 8 段","quote":"通过 HTPPS 接入提供 IaaS"}]},
		{"category":"business_description","type":"unclear","severity":"advisory","message":"业务描述略显笼统，建议进一步细化",
		 "evidence":[{"fileName":"定级报告.docx","location":"第 7 段","quote":"本系统提供用户限管理和信息查询功能"}]},
		{"category":"system_description","type":"fact_conflict","severity":"advisory","message":"说法缺另一侧",
		 "evidence":[{"fileName":"定级报告.docx","location":"第 5 段","quote":"本系统与其他信息系统无网络互联"},{"fileName":"备案表.docx","location":"第 17 段","quote":"☑9与其他机构互联"}]},
		{"category":"system_description","type":"fact_conflict","severity":"advisory","message":"不得猜测重复引文的位置",
		 "evidence":[{"fileName":"备案表.docx","location":"地理服务范围栏","quote":"地理服务范围：省内"},{"fileName":"定级报告.docx","location":"第 5 段","quote":"本系统与其他信息系统无网络互联"}]},
		{"category":"system_description","type":"fact_conflict","severity":"advisory","message":"不得借用其他材料的原文",
		 "evidence":[{"fileName":"备案表.docx","location":"第 5 段","quote":"本系统与其他信息系统无网络互联"},{"fileName":"定级报告.docx","location":"第 6 段","quote":"2024年5月正式投运"}]},
		{"category":"text","type":"spelling_error","severity":"advisory","message":"资本化和连字符无需修改","wrong":"WIFI","correct":"Wi-Fi",
		 "evidence":[{"fileName":"定级报告.docx","location":"第 9 段","quote":"不使用 WIFI"}]},
		{"category":"text","type":"spelling_error","severity":"advisory","message":"模型写法与实际原文不同","wrong":"iaaS","correct":"PaaS",
		 "evidence":[{"fileName":"定级报告.docx","location":"第 8 段","quote":"提供 iaaS 服务"}]},
		{"category":"text","type":"spelling_error","severity":"advisory","message":"脱敏标记误认为错词","wrong":"【平台备案编号已脱敏】","correct":"已提供",
		 "evidence":[{"fileName":"定级报告.docx","location":"第 10 段","quote":"云平台备案编号：【平台备案编号已脱敏】"}]}
	]}`)
	review, _, err := validateQualityResponse(raw, docs,
		map[string]bool{"text": true, "business_description": true, "system_description": true})
	if err != nil {
		t.Fatal(err)
	}
	coverage := &Coverage{Quality: &review}
	got := BuildAuditConclusions(coverage, nil, docs...)
	want := map[string][]string{
		"备案表勾选与本单位其他系统连接，报告称无网络互联": {"☑3与本单位其他系统连接（业务管理系统）",
			"本系统与其他信息系统无网络互联"},
		"报告所载投运时间早于开始建设时间":    {"2024年5月正式投运", "2025年7月才开始建设"},
		"用户限管理漏了权字":           {"用户限管理"},
		"接入协议 HTPPS 应为 HTTPS": {"HTPPS"},
		"服物器应为服务器":            {"部署数据库服物器"},
	}
	for _, item := range got {
		quotes, exists := want[item.Reason]
		if !exists {
			t.Errorf("无实质依据的质量意见被发布：%+v", item)
			continue
		}
		delete(want, item.Reason)
		if item.Conclusion != "attention" || !item.Quality || len(item.Evidence) != len(quotes) {
			t.Errorf("质量关注及其证据数不符：%+v", item)
		}
		for _, quote := range quotes {
			if !slices.ContainsFunc(item.Evidence, func(ref Evidence) bool { return ref.Quote == quote }) {
				t.Errorf("缺少原文 %q：%+v", quote, item.Evidence)
			}
		}
		if item.Reason == "备案表勾选与本单位其他系统连接，报告称无网络互联" && len(item.Evidence) == 2 &&
			(item.Evidence[0].Location != "第 17 段" || item.Evidence[0].AnchorRole != "source" ||
				item.Evidence[1].Location != "第 5 段" || item.Evidence[1].AnchorRole != "target") {
			t.Errorf("双边出处未绑定到原件：%+v", item.Evidence)
		}
	}
	if len(want) != 0 {
		t.Errorf("实质质量意见未发布：%+v", want)
	}
}

// TestQualityPublishesEllipticalFactConflict 用途 验证同一原件段落内的省略引文可回查和发布。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestQualityPublishesEllipticalFactConflict(t *testing.T) {
	formDoc := Document{AttachmentID: "form", FileName: "备案表.docx", Kind: form,
		Lines: []Line{
			{Location: "第 2 段", Text: "本对象为第二级"},
			{Location: "第 9 段", Text: "材料摘要载明本对象为第二级"},
		}}
	reportDoc := Document{AttachmentID: "report", FileName: "定级报告.docx", Kind: report,
		Lines: []Line{{Location: "第 3 段", Text: "经评审，本对象在各业务场景下均适用，确定为第三级。"}}}
	raw := []byte(`{"findings":[
		{"category":"classification","type":"fact_conflict","severity":"defect","message":"定级结果分别为第二级和第三级",
		 "evidence":[{"fileName":"备案表.docx","location":"第2段","quote":"本对象为第二级"},
		             {"fileName":"定级报告.docx","location":"报告结论","quote":"本对象……确定为第三级"}]},
		{"category":"classification","type":"fact_conflict","severity":"defect","message":"错误地把同一声明当作两边",
		 "evidence":[{"fileName":"定级报告.docx","location":"第 3 段","quote":"本对象...确定为第三级"},
		             {"fileName":"定级报告.docx","location":"第 3 段","quote":"本对象在各业务场景下均适用，确定为第三级"}]}
	]}`)
	docs := []Document{formDoc, reportDoc}
	review, _, err := validateQualityResponse(raw, docs, map[string]bool{"classification": true})
	if err != nil {
		t.Fatal(err)
	}
	conclusions := BuildAuditConclusions(&Coverage{Quality: &review}, nil, docs...)
	if len(conclusions) != 1 || !conclusions[0].Quality || conclusions[0].Conclusion != "defect" ||
		len(conclusions[0].Evidence) != 2 {
		t.Fatalf("仅真实定级冲突应带双边证据发布：%+v", conclusions)
	}
	target := conclusions[0].Evidence[1]
	if target.AttachmentID != "report" || target.Location != "第 3 段" || target.AnchorRole != "target" ||
		target.Quote != "本对象在各业务场景下均适用，确定为第三级" {
		t.Fatalf("目标证据应绑定到实际原件和完整原文：%+v", target)
	}
}

// TestQualityBindsEllipticalQuoteInOneParagraph 用途 验证省略片段必须唯一、有序地落到同一原件段落。
// 参数 t 为 Go 测试上下文。
// 返回值 无。
func TestQualityBindsEllipticalQuoteInOneParagraph(t *testing.T) {
	reportDoc := Document{AttachmentID: "report", FileName: "报告.docx", Kind: report, Lines: []Line{
		{Location: "第 1 段", Text: "对象固定；经现场评审，已经明确确定为第三级。"},
		{Location: "第 2 段", Text: "对象固定，根据现场评审确定为第三级。"},
		{Location: "第 3 段", Text: "建设日期为2024年4月。"},
		{Location: "第 4 段", Text: "投运日期为2025年5月。"},
		{Location: "第 5 段", Text: "云平台部署服物器，同时提供技术支撑，设备服物范围涵盖业务网络。"},
		{Location: "第 6 段", Text: "对象暂定，计划升级至第三级，核实后再升级至第三级。"},
	}}
	otherDoc := Document{AttachmentID: "other", FileName: "其他报告.docx", Kind: report, Lines: []Line{
		{Location: "第 1 段", Text: "材料经评审确认仅用于培训。"},
	}}
	tests := []struct{ name, kind, wrong, location, quote, want string }{
		{"同段多个省略", "fact_conflict", "", "第 1 段",
			"对象固定...现场评审……确定为第三级", "对象固定；经现场评审，已经明确确定为第三级"},
		{"缺片段", "fact_conflict", "", "第 1 段", "对象固定……确定为第二级", ""},
		{"倒序", "fact_conflict", "", "第 1 段", "确定为第三级……对象固定", ""},
		{"跨段", "fact_conflict", "", "第 3 段", "建设日期为2024年4月……投运日期为2025年5月", ""},
		{"跨原件", "fact_conflict", "", "第 1 段", "对象固定……仅用于培训", ""},
		{"相同引文的错报位置不可猜测", "fact_conflict", "", "报告结论", "对象固定……确定为第三级", ""},
		{"同一段落有两个可能的省略范围", "fact_conflict", "", "第 6 段", "对象暂定……升级至第三级", ""},
		{"正文错字仍可定位", "spelling_error", "服物器", "第 5 段",
			"部署服物器……涵盖业务网络", "部署服物器，同时提供技术支撑，设备服物范围涵盖业务网络"},
		{"省略不容许误拼", "spelling_error", "服物器", "第 5 段", "部署服物器……覆盖业务网络", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ref := Evidence{FileName: reportDoc.FileName, Location: tc.location, Quote: tc.quote}
			got, ok := bindQualityEvidence(ref, []Document{reportDoc, otherDoc}, tc.kind, tc.wrong)
			if ok != (tc.want != "") || (ok && (got.Quote != tc.want ||
				got.AttachmentID != reportDoc.AttachmentID || got.Location != tc.location)) {
				t.Fatalf("引文期望 %q，实际 %t %+v", tc.want, ok, got)
			}
		})
	}
}
