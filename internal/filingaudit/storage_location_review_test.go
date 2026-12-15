package filingaudit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestStorageReceiptRejectsDeployment 用途 验证模型提取的部署位置不能取代实际存储地点。
// 参数 t 为合成报告及语义回执的测试上下文。
// 返回值 无。
func TestStorageReceiptRejectsDeployment(t *testing.T) {
	const key = "report_data_storage_location"
	const processing = "数据处理活动包括采集、存储和使用"
	const site = "北区云平台"
	const stored = "本系统数据主要存储于南区机房"
	spec := checkpointRegistration{carriedDataRuleID, key, aiExtract, bundleE, onReport, "R04-03"}
	for _, tc := range []struct{ deployment, body, proof string }{
		{"系统部署在北区云平台", processing, ""},
		{"系统部署在北区云平台和东区云平台，部署了数据库服务器", processing, ""},
		{"系统部署在北区云平台，部署了备份数据库服务器", processing, ""},
		{"系统部署在北区云平台", stored, stored},
		{"系统部署在北区云平台，部署了数据库服务器", stored, stored},
	} {
		doc := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx", Lines: wordLines([]string{
			"R02 定级对象构成", tc.deployment, "R04 承载数据", tc.body,
		})}
		job := semanticJob{owner: "a", compact: true, bundle: bundleE, docs: []Document{doc},
			checks: []checkpointRegistration{spec}}
		job.sources = compactSemanticSources((&DeepSeek{}).semanticSources(doc, job.owner), job)
		i := slices.IndexFunc(job.sources, func(src preparedSource) bool { return src.Prompt.Text == tc.deployment })
		if i < 0 {
			t.Fatal("缺少用于核验模型引文的 R02 原文")
		}
		verified := true
		fact, err := json.Marshal(semanticFact{Value: site, Quote: tc.deployment, RoleVerified: &verified,
			SourceID: job.sources[i].Prompt.ID})
		if err != nil {
			t.Fatal(err)
		}
		for _, reply := range []semanticReply{{Facts: map[string][]json.RawMessage{key: {fact}}}, {}} {
			got := semanticJobReceipts(job, reply)[0].result
			if tc.proof != "" {
				if got.Status != "pass" || len(got.Evidence) != 1 || got.Evidence[0].Quote != tc.proof {
					t.Errorf("应以 R04 明示存储原句为准，实际 %s %+v", got.Status, got.Evidence)
				}
				continue
			}
			if got.Status != "manual" || !strings.Contains(got.Message, "主存储") ||
				len(got.Evidence) == 0 || got.Evidence[0].Quote != processing {
				t.Errorf("部署与处理活动不足以定位主存储，实际 %s %s %+v", got.Status, got.Message, got.Evidence)
			}
		}
	}
}

// TestStorageProcessingPair 用途 核验表六已填云平台时只提示报告中未说明的主存储地点。
// 参数 t 为包含唯一存储选项、处理活动原文和分级原文的测试上下文。
// 返回值 无。
func TestStorageProcessingPair(t *testing.T) {
	const selected = "√2公有云：甲区服务中心（甲公有云平台）"
	const processing = "本系统的数据处理活动涉及收集、存储、使用等环节"
	filing := comprehensiveDataForm(t, [3]string{"查询记录、登记信息", "一般数据", selected})
	doc := carriedGradeReportFixture("查询记录、登记信息均为一般数据。"+processing+"。", "第三级")
	rows := comprehensiveData(filing, doc)
	if len(rows) != 2 {
		t.Fatalf("预期保留两类数据，实际 %d", len(rows))
	}
	for i := range rows {
		rows[i].ObjectID = "one"
	}
	review := ComprehensiveReview{Items: rows}
	var site, activity Evidence
	for _, ref := range rows[0].Evidence {
		if ref.Quote == selected {
			site = ref
		}
		if ref.Quote == processing {
			activity = ref
		}
	}
	cards := review.publishComprehensive([]AuditConclusion{
		{CheckKey: filingReportDataPair, Conclusion: "pending", Reason: carriedStorageMissing + carriedStorageGuidance + "。", Evidence: []Evidence{site, activity}},
		{CheckKey: "report_data_storage_location", Conclusion: "pending", Reason: processingLocationGap, Evidence: []Evidence{activity}},
	}, newConclusionSourceIndex([]Document{filing, doc}))
	if len(cards) != 1 || !strings.Contains(cards[0].Title, "2 类数据") || len(review.Items) != 2 {
		t.Errorf("逐类缺口与同位置单项核验应共用一张卡，实际 %d", len(cards))
	}
	for _, row := range rows {
		if row.Status != "pending" || !strings.Contains(row.Message, "报告 R04未能") ||
			!strings.Contains(row.Message, "表六已") || !strings.Contains(row.Message, "处理活动") {
			t.Errorf("应说明已有表六实填和处理活动，实际 %s %s", row.Status, row.Message)
		}
		for _, quote := range []string{selected, processing} {
			if !slices.ContainsFunc(row.Evidence, func(ref Evidence) bool {
				return ref.Quote == quote && hasPhysicalReviewLocation(ref)
			}) {
				t.Errorf("缺少原件可回查的引文 %q", quote)
			}
		}
	}
}

// TestStoragePairEvidencePriority 用途 验证双边待核优先展示真实勾选与报告处理原文。
// 参数 t 为含表六、部署声明及数据流转描述的合成材料上下文。
// 返回值 无。
func TestStoragePairEvidencePriority(t *testing.T) {
	const processing = "数据处理活动包括采集、存储和使用"
	var xml strings.Builder
	xml.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	xml.WriteString(`<w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&xml, [][]string{
		{"01数据名称", "调查问卷、录音文件", "02拟定数据级别", "√1一般数据"},
		{"11与其他数据处理者的交互情况", "√4无交互"},
		{"12数据存储位置（名称）", "√4政务云：合成政务云"},
	})
	xml.WriteString(`</w:tbl></w:body></w:document>`)
	filing := parseSyntheticFilingDocx(t, xml.String())
	doc := Document{Kind: report, AttachmentID: "report", FileName: "报告.docx", Lines: wordLines([]string{
		"（二）定级对象构成", "本系统云计算部署模式为其他（公有云+政务云）。",
		"（四）承载数据", "本系统承载的数据主要包括调查问卷、录音文件。上述数据均属于一般数据。",
		processing + "。与其他系统无数据交换。",
	})}
	job := semanticJob{docs: []Document{filing, doc}}
	result := carriedDataPairPending(job, Result{Status: "manual"})
	if len(result.Evidence) < 2 || !strings.Contains(result.Evidence[0].Quote, "合成政务云") ||
		result.Evidence[1].Quote != processing || !strings.Contains(result.Message, "表六已") {
		t.Errorf("应引用两侧存储相关原文并提示核对表六，实际 %s %+v", result.Message, result.Evidence)
	}
	if !carriedPairOnlyStorageGap(result.Message) {
		t.Errorf("位置缺口和部署背景应能归入同一待核 %s", result.Message)
	}
	doc.Lines = doc.Lines[:4]
	more := carriedDataPairPending(semanticJob{docs: []Document{filing, doc}}, Result{Status: "manual"})
	if carriedPairOnlyStorageGap(more.Message) {
		t.Errorf("不得合并其他字段的独立缺口 %s", more.Message)
	}
}

// TestStorageCloudTypeAlone 用途 验证云类型未指明具体地点时保留实际的存储语句待核。
// 参数 t 为仅有云类型的报告和模拟模型回执测试上下文。
// 返回值 无。
func TestStorageCloudTypeAlone(t *testing.T) {
	const key = "report_data_storage_location"
	const body = "所有数据均存储在云平台的数据库中"
	spec := checkpointRegistration{carriedDataRuleID, key, aiExtract, bundleE, onReport, "R04-03"}
	doc := Document{Kind: report, AttachmentID: "r", FileName: "报告.docx",
		Lines: wordLines([]string{"R04 承载数据", body})}
	job := semanticJob{owner: "a", compact: true, bundle: bundleE,
		docs: []Document{doc}, checks: []checkpointRegistration{spec}}
	job.sources = (&DeepSeek{}).semanticSources(doc, job.owner)
	i := slices.IndexFunc(job.sources, func(src preparedSource) bool { return src.Prompt.Text == body })
	if i < 0 {
		t.Fatal("未找到合成的 R04 原文")
	}
	verified := true
	fact, err := json.Marshal(semanticFact{Value: "云平台", Quote: body, RoleVerified: &verified,
		SourceID: job.sources[i].Prompt.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, reply := range []semanticReply{{Facts: map[string][]json.RawMessage{key: {fact}}}, {}} {
		got := semanticJobReceipts(job, reply)[0].result
		if got.Status != "manual" || !strings.Contains(got.Message, "具体存储平台") ||
			len(got.Evidence) != 1 || got.Evidence[0].Quote != body {
			t.Errorf("仅写云类型不能确认主存储，实际 %s %s", got.Status, got.Message)
		}
	}
}
