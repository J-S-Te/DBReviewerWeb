package filingaudit

import (
	"fmt"
	"strings"
	"testing"
)

// comprehensiveDataForm 用途 生成具有独立名称、级别及主存储值格的多张表六。
// 参数 t 为测试上下文，tables 依次提供各张表的三项实填内容。
// 返回值 已经 Word 解析的合成备案表。
func comprehensiveDataForm(t *testing.T, tables ...[3]string) Document {
	t.Helper()
	var buf strings.Builder
	buf.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	buf.WriteString(`<w:p><w:r><w:t>表二（1/1）定级对象情况</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&buf, [][]string{{"01定级对象名称", "档案系统"}})
	buf.WriteString(`</w:tbl>`)
	for index, fields := range tables {
		fmt.Fprintf(&buf, `<w:p><w:r><w:t>表六（%d/%d）数据摸底调查表</w:t></w:r></w:p><w:tbl>`, index+1, len(tables))
		writeObjectFieldRows(&buf, [][]string{
			{"01数据名称", fields[0], "02拟定数据级别", fields[1]},
			{"12数据存储位置（名称）", fields[2]},
		})
		buf.WriteString(`</w:tbl>`)
	}
	buf.WriteString(`</w:body></w:document>`)
	xml := strings.ReplaceAll(buf.String(), "\n", `</w:t></w:r></w:p><w:p><w:r><w:t>`)
	return parseSyntheticFilingDocx(t, xml)
}

// TestComprehensiveDataComparison 用途 验证按类别而非表序核对，缺项双向报告，级别冲突带双侧值格。
// 参数 t 为合成的多表与 R04 测试上下文。
// 返回值 无。
func TestComprehensiveDataComparison(t *testing.T) {
	filing := comprehensiveDataForm(t,
		[3]string{"订单数据", "√1一般数据 □2重要及以上数据", "甲区机房"},
		[3]string{"支付数据", "√1一般数据 □2重要及以上数据", "乙区机房"},
		[3]string{"接入日志", "一般数据", "丙区机房"})
	doc := carriedGradeReportFixture("本系统承载的数据包括支付数据、订单数据、访问记录。"+
		"支付数据属于重要数据。订单数据属于一般数据。"+
		"支付数据存储于乙区机房。订单数据存储于甲区机房。", "第三级")
	rows := comprehensiveData(filing, doc)
	want := map[string]string{"订单数据": "checked", "支付数据": "defect", "接入日志": "pending", "访问记录": "pending"}
	for _, row := range rows {
		if row.Domain != "data" || row.Key != filingReportDataPair || row.Status != want[row.Subject] ||
			len(row.Evidence) == 0 || len(row.Evidence) > 4 {
			t.Errorf("类别或证据错位 %+v", row)
		}
		if row.Subject == "支付数据" && (len(row.Evidence) < 2 || row.Evidence[0].WordAnchor.Column != 4 ||
			row.Evidence[0].WordAnchor.Table != 3 || !strings.Contains(row.Evidence[1].Quote, "支付数据属于重要数据")) {
			t.Errorf("必须引用当前表六的等级值及报告冲突原文 %+v", row)
		}
		delete(want, row.Subject)
	}
	if len(want) != 0 {
		t.Errorf("漏核类别 %v", want)
	}
}

// TestComprehensiveDataIsolation 用途 禁止借用邻类存储地、备份库、旧等级或同名附表的证据。
// 参数 t 为同对象内不同口径的声明测试上下文。
// 返回值 无。
func TestComprehensiveDataIsolation(t *testing.T) {
	first := [3]string{"影像数据", "重要及以上数据", "甲区机房"}
	second := [3]string{"索引数据", "一般数据", "乙区机房"}
	filing := comprehensiveDataForm(t, first, second)
	text := "数据类别：影像数据、索引数据。影像数据属于核心数据。索引数据属于一般数据。"
	for _, tc := range []struct{ body, a, b string }{
		{"影像数据存储在甲区机房。索引数据备份于乙区机房。", "checked", "pending"},
		{"影像数据存储在乙区机房。索引数据存储于甲区机房。", "pending", "pending"},
		{"影像数据属于一般数据。影像数据存储在甲区机房。索引数据存储于乙区机房。", "pending", "checked"},
		{"影像数据存储在甲区机房。索引数据存放于乙区机房。", "checked", "checked"},
	} {
		got := comprehensiveData(filing, carriedGradeReportFixture(text+tc.body, "第四级"))
		if len(got) != 2 || got[0].Status != tc.a || got[1].Status != tc.b {
			t.Errorf("%s 实际 %+v", tc.body, got)
		}
	}
	doc := carriedGradeReportFixture("影像数据属于一般数据。影像数据存储在甲区机房。", "第三级")
	got := comprehensiveData(comprehensiveDataForm(t, first, first), doc)
	if len(got) != 2 || got[0].Subject == got[1].Subject || got[0].Status != "pending" || got[1].Status != "pending" {
		t.Errorf("同名表六不能共用一处报告断言 %+v", got)
	}
}

// TestComprehensiveDataGroupScope 用途 核对全量声明、局部主库、冲突地点及跨对象隔离。
// 参数 t 为多类别数据的实际范围校验上下文。
// 返回值 无。
func TestComprehensiveDataGroupScope(t *testing.T) {
	filing := comprehensiveDataForm(t,
		[3]string{"工单记录", "一般数据", "甲区机房"},
		[3]string{"车辆信息", "一般数据", "甲区机房"})
	body := "本系统的数据分类最小单元共两类，分别为工单记录、车辆信息。"
	for _, tc := range []struct{ statement, a, b string }{
		{"所有数据均属于一般数据。两类数据均存储于甲区机房。", "checked", "checked"},
		{"工单记录、车辆信息均为一般数据。工单记录存储在甲区机房。", "checked", "pending"},
		{"工单记录为一般数据。车辆信息为一般数据。工单记录主库：甲区机房。车辆信息备份库：甲区机房。", "checked", "pending"},
		{"工单记录为一般数据。车辆信息为一般数据。所有数据均存储于甲区机房。工单记录存储在乙区机房。", "pending", "checked"},
	} {
		doc := carriedGradeReportFixture(body+tc.statement, "第三级")
		got := comprehensiveData(filing, doc)
		if len(got) != 2 || got[0].Status != tc.a || got[1].Status != tc.b {
			for _, row := range got {
				t.Errorf("%s 核对 %s 实际 %s %s", tc.statement, row.Subject, row.Status, row.Message)
			}
			if len(got) == 0 {
				t.Error("漏核数据类别")
			}
		}
	}
	other := carriedGradeReportFixture(body, "第三级")
	other.Lines[0].Text = "定级对象名称：无关对象"
	if got := comprehensiveData(filing, other); len(got) > 0 {
		t.Fatal("跨对象数据混用")
	}
}

// TestComprehensiveDataPublication 用途 核实逐类明细与原有分级缺陷在终审中只形成一张问题卡。
// 参数 t 为同对象双边互斥等级的发布测试上下文。
// 返回值 无。
func TestComprehensiveDataPublication(t *testing.T) {
	docs := []Document{
		carriedGradeFormFixture(t, "档案系统", "档案数据", "√1 一般数据 □2 重要及以上数据", "第三级"),
		carriedGradeReportFixture("档案数据属于重要数据。", "第三级"),
	}
	detailed, extra := PlanComprehensive(docs, BatchResult{})
	checks := []Result{{RuleID: carriedDataRuleID, Status: "pass"}}
	coverage := &Coverage{Subchecks: extra, Comprehensive: detailed}
	ReconcileTerminalAuditSummary(checks, coverage, docs)
	issues := PublishTerminalAuditIssues(checks, coverage, docs)
	cards := BuildAuditConclusionsWithResults(coverage, issues, checks, docs...)
	var defects int
	for _, card := range cards {
		if card.Conclusion == "defect" {
			defects++
			t.Log(card.CheckKey, card.Reason)
		}
	}
	if defects != 1 || len(detailed.Items) == 0 {
		t.Fatalf("分级错误应当只出现一次，实际 %d 项，明细 %d 项，新增 %d 条", defects, len(detailed.Items), len(extra))
	}
}

// TestComprehensiveDataMultipart 用途 核验多段值格与同句中的流转否定不污染主存储声明。
// 参数 t 为多张表六及具名报告数据的测试上下文。
// 返回值 无。
func TestComprehensiveDataMultipart(t *testing.T) {
	grade := "√1 一般数据\n2 重要及以上数据"
	site := "1私有云\n2公有云\n3混合云\n4政务云\n√5非云计算平台：甲区本单位机房"
	filing := comprehensiveDataForm(t,
		[3]string{"工单记录", grade, site},
		[3]string{"巡查信息", grade, site})
	body := "数据分类最小单元共2类，分别为工单记录、巡查信息。工单记录属于一般数据。巡查信息属于一般数据。"
	for _, tc := range []struct{ text, want string }{
		{"两类数据均存储于甲区本单位机房的数据库，涉及采集、存储和使用，不向外部传输。", "checked"},
		{"未来，两类数据均存储于甲区本单位机房。", "pending"},
		{"三类数据均存储于甲区本单位机房。", "pending"},
		{"所有数据中部分记录存储于甲区本单位机房。", "pending"},
		{"备份时，两类数据均存储于甲区本单位机房。", "pending"},
	} {
		doc := carriedGradeReportFixture(body+tc.text, "第三级")
		got := comprehensiveData(filing, doc)
		if len(got) != 2 || got[0].Status != tc.want || got[1].Status != tc.want {
			t.Errorf("声明 %s 应为 %s，实际 %+v", tc.text, tc.want, got)
			continue
		}
		if tc.want == "pending" && !strings.Contains(got[0].Message, "R04") {
			t.Errorf("未解释缺证侧 %s", got[0].Message)
		}
	}
}

// TestComprehensiveGroupedNames 用途 验证表六名称清单与 R04 具名共同分级逐一对齐，拒绝将量词当成数据名称。
// 参数 t 为含多个不同类别的表六和报告组合。
// 返回值 无。
func TestComprehensiveGroupedNames(t *testing.T) {
	formDoc := comprehensiveDataForm(t, [3]string{"缴费数据、订单数据", "一般数据", "中心机房"})
	for _, tc := range []struct{ body, status string }{
		{"平台承载的数据主要包括订单数据、缴费数据。根据《数据分类标准》缴费数据、订单数据，均为一般数据。所有数据均存储于中心机房。", "checked"},
		{"平台承载的数据主要包括订单数据、缴费数据。其他系统缴费数据、订单数据，均为一般数据。", "pending"},
	} {
		reportDoc := carriedGradeReportFixture(tc.body, "第三级")
		got := comprehensiveData(formDoc, reportDoc)
		if len(got) != 2 || got[0].Subject == got[1].Subject {
			t.Fatalf("清单应当仅含两类数据，实际 %d 项", len(got))
		}
		for _, item := range got {
			if (item.Subject != "缴费数据" && item.Subject != "订单数据") || item.Status != tc.status {
				t.Errorf("名单核实有误 %q %s %s", item.Subject, item.Status, item.Message)
			}
		}
	}
}

// TestComprehensiveCategoryEvidence 用途 核实报告引用上级数据类别时只查该类别，不推断每个细项。
// 参数 t 为带有实际场所与类别值格的表六测试上下文。
// 返回值 无。
func TestComprehensiveCategoryEvidence(t *testing.T) {
	reportDoc := carriedGradeReportFixture("票务数据属于一般数据。", "第二级")
	// 真实的分类行与 01 单元格位置独立。
	raw := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>表二（1/1）定级对象情况</w:t></w:r></w:p><w:tbl>`
	var xml strings.Builder
	xml.WriteString(raw)
	writeObjectFieldRows(&xml, [][]string{{"01定级对象名称", "档案系统"}})
	xml.WriteString(`</w:tbl><w:p><w:r><w:t>表六（1/1）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
	writeObjectFieldRows(&xml, [][]string{{"01数据名称", "票号、订单编号", "02拟定数据级别", "一般数据"}, {"03数据类别", "票务数据"}, {"12数据存储位置（名称）", "√5非云计算平台开发区实验楼201房间"}})
	xml.WriteString(`</w:tbl></w:body></w:document>`)
	doc := parseSyntheticFilingDocx(t, xml.String())
	rows := comprehensiveData(doc, reportDoc)
	if len(rows) != 1 || rows[0].Subject != "票务数据" || rows[0].Status != "pending" || !strings.Contains(rows[0].Message, "报告 R04未能") || !strings.Contains(rows[0].Message, "级别相符") {
		t.Fatalf("应按已声明类别核对，并指出报告缺少地点，实际 %d 条", len(rows))
	}
}
