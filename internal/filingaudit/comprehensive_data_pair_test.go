package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestCarriedParentScope 用途 核实整张表六名单与报告括号内的具名分级一一对应。
// 参数 t 为同对象、异序名单及开放范围的测试上下文。
// 返回值 无。
func TestCarriedParentScope(t *testing.T) {
	filing := comprehensiveDataForm(t, [3]string{"取件记录、送件记录", "一般数据", "甲区机房"})
	for _, tc := range []struct{ scope, status string }{
		{"配送信息（送件记录、取件记录）均为一般数据", "checked"},
		{"业务数据（送件记录、取件记录）均为一般数据", "checked"},
		{"配送信息(取件记录,送件记录)，均为重要数据", "defect"},
		{"配送信息（取件记录、寄存记录）均为一般数据", "pending"},
		{"配送信息（取件记录、送件记录等）均为一般数据", "pending"},
		{"配送信息（取件记录、送件记录、取件记录）均为一般数据", "pending"},
		{"配送信息（取件记录、送件记录）属于一般数据", "pending"},
		{"其他系统配送信息（取件记录、送件记录）均为一般数据", "pending"},
		{"计划将配送信息（取件记录、送件记录）均划分为重要数据", "pending"},
	} {
		reportDoc := carriedGradeReportFixture("根据《分类标准》其中"+tc.scope+"。所有数据均存储在甲区机房。", "第三级")
		rows := comprehensiveData(filing, reportDoc)
		if len(rows) < 2 || tc.status != "pending" && len(rows) != 2 {
			t.Errorf("%s 类别数量异常 %d", tc.scope, len(rows))
		}
		for _, row := range rows {
			if row.Status != tc.status || tc.status != "pending" && !slices.Contains([]string{"取件记录", "送件记录"}, row.Subject) {
				t.Errorf("%s 核对异常 %s %s", tc.scope, row.Subject, row.Status)
			}
		}
		if conflicts := carriedGradeCrossFindings(filing, reportDoc); (len(conflicts) > 0) != (tc.status == "defect") {
			t.Errorf("%s 双边分级冲突数量 %d", tc.scope, len(conflicts))
		}
	}
}

// TestCarriedStorageAnchors 用途 确认两条核对链都引用存储勾选原段，报告空泛位置只能待核。
// 参数 t 为带邻栏交互选项和多段存储选项的测试上下文。
// 返回值 无。
func TestCarriedStorageAnchors(t *testing.T) {
	const selected = "☑2公有云__ 甲行业云平台"
	const grade = "其中变更数据（入库记录、出库记录）均为一般数据"
	var xml strings.Builder
	xml.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	xml.WriteString(`<w:p><w:r><w:t>表二（1/1）定级对象情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&xml, [][]string{{"01定级对象名称", "档案系统"}})
	xml.WriteString(`</w:tbl><w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&xml, [][]string{
		{"01数据名称", "入库记录、出库记录", "02拟定数据级别", "☑1一般数据 □2重要及以上数据"},
		{"11与其他数据处理者的交互情况", "☑4无交互"},
		{"12数据存储位置（名称）", "□1私有云___\n" + selected + "\n□3混合云___\n□4政务云___\n□5非云计算平台___"},
	})
	xml.WriteString(`</w:tbl></w:body></w:document>`)
	filing := parseSyntheticFilingDocx(t, strings.ReplaceAll(xml.String(), "\n", `</w:t></w:r></w:p><w:p><w:r><w:t>`))
	doc := carriedGradeReportFixture("根据《分类标准》"+grade+"。以上所有数据存储在云平台的数据库中。", "第三级")
	refs := carriedPairFormEvidence(filing)
	if len(refs[2]) != 1 || refs[2][0].Quote != selected || refs[2][0].WordAnchor.Row != 3 ||
		len(refs[3]) != 1 || refs[3][0].Quote != "☑4无交互" {
		t.Errorf("应区分交互与存储段落 %+v", refs)
	}
	result := carriedDataPairPending(semanticJob{docs: []Document{filing, doc}}, Result{Status: "manual"})
	if strings.Contains(result.Message, "缺少可定位的数据名称") || strings.Contains(result.Message, "表六缺少") ||
		!strings.Contains(result.Message, "对外流转") || !strings.Contains(result.Message, "存储") {
		t.Errorf("待核缺口不准确 %s", result.Message)
	}
	for _, tc := range []struct {
		extra string
		ok    bool
	}{
		{"以上所有数据存储在甲行业云平台的数据库中。不向外部传输。", true},
		{"以上所有数据存储在云平台的数据库中。不向外部传输。", false},
		{"以上所有数据存储在甲行业云平台的数据库中。", false},
		{"以上所有数据存储在乙行业云平台的数据库中。不向外部传输。", false},
	} {
		peer := carriedGradeReportFixture("根据《分类标准》"+grade+"。"+tc.extra, "第三级")
		if got := matchingCarriedDataDeclaration(filing, peer); (len(got) > 0) != tc.ok {
			t.Errorf("核对 %s，预期通过=%t，实得引文 %d 处", tc.extra, tc.ok, len(got))
		}
	}
	rows := comprehensiveData(filing, doc)
	if len(rows) != 2 {
		t.Errorf("应逐一核对两类，实际 %d 项", len(rows))
	}
	for _, row := range rows {
		if row.Status != "pending" || !strings.Contains(row.Message, "级别相符") ||
			!strings.Contains(row.Message, "报告 R04未能") || !strings.Contains(row.Message, "核实具体平台") ||
			!slices.ContainsFunc(row.Evidence, func(r Evidence) bool {
				return strings.Contains(r.Quote, "云平台的数据库")
			}) || !slices.ContainsFunc(row.Evidence, func(r Evidence) bool {
			return r.Quote == selected && r.WordAnchor.Row == 3
		}) || !slices.ContainsFunc(row.Evidence, func(r Evidence) bool {
			return strings.Contains(r.Quote, grade) && r.WordAnchor.Paragraph == 3
		}) {
			t.Errorf("应只待核报告具体存储平台 %s %s", row.Subject, row.Message)
		}
	}
}

// TestCarriedStorageChoices 用途 确认选项占位线前后的实填名称可读，空格和多选仍待核。
// 参数 t 为合成云平台与同名报告的测试上下文。
// 返回值 无。
func TestCarriedStorageChoices(t *testing.T) {
	doc := carriedGradeReportFixture("入库记录属于一般数据。所有数据均存储在甲公有云平台。", "第三级")
	for _, tc := range []struct{ cell, want string }{
		{"□1私有云___\n☑2公有云＿＿ 甲公有云平台__\n□3混合云___", "checked"},
		{"□1私有云___ ☑2公有云__ 甲公有云平台 □3混合云___", "checked"},
		{"☑2公有云___\n□3混合云___甲公有云平台", "pending"},
		{"☑2公有云___待核", "pending"},
		{"□1私有云___\n☑2公有云__   甲公有云平台  ___", "checked"},
		{"☑2公有云___甲公有云平台\n☑4政务云___", "pending"},
	} {
		filing := comprehensiveDataForm(t, [3]string{"入库记录", "一般数据", tc.cell})
		rows := comprehensiveData(filing, doc)
		if len(rows) != 1 || rows[0].Status != tc.want || (len(carriedPairFormEvidence(filing)[2]) > 0) != (tc.want == "checked") {
			t.Errorf("存储值 %s 预期 %s，实际 %+v", tc.cell, tc.want, rows)
		}
	}
}

// TestCarriedParentSheetIsolation 用途 拒绝将多张表的独立名称拼成一份括号名单。
// 参数 t 为两张表六与一份同对象报告的测试上下文。
// 返回值 无。
func TestCarriedParentSheetIsolation(t *testing.T) {
	filing := comprehensiveDataForm(t,
		[3]string{"取件记录", "一般数据", "甲区机房"},
		[3]string{"送件记录", "一般数据", "甲区机房"})
	doc := carriedGradeReportFixture("配送信息（取件记录、送件记录）均为重要数据。所有数据均存储在甲区机房。", "第三级")
	rows := comprehensiveData(filing, doc)
	if len(rows) < 2 || slices.ContainsFunc(rows, func(row ComprehensiveItem) bool {
		return row.Status != "pending"
	}) || len(carriedGradeCrossFindings(filing, doc)) != 0 {
		t.Fatal("不同表六的值被拼接成共同分级")
	}
}
