package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestComprehensiveNestedData 用途 验证名单内的字段保留在双侧原文，公共分级与缺失地点分别核对。
// 参数 t 为合成表六和 R04 的测试上下文。
// 返回值 无。
func TestComprehensiveNestedData(t *testing.T) {
	const fields = "预约信息（联系人手机号、预约日期、时段）"
	names := []string{"服务网点基本信息", "预约订单", "服务记录", "档案目录基本信息",
		"办件统计数据", fields, "审核记录", "流程管理数据", "档案查询统计数据", "字段配置数据"}
	list := strings.Join(names, "、")
	filing := comprehensiveDataForm(t, [3]string{list, "√1 一般数据\n2 重要及以上数据", "√2 公有云：示范平台（甲公有云平台）"})
	body := "档案系统承载的数据主要包括：" + list + "。根据《归档数据分级规范》其中" +
		list + "均为一般数据，无重要数据和核心数据。"
	doc := carriedGradeReportFixture(body, "第三级")
	rows := comprehensiveData(filing, doc)
	if len(rows) != len(names) {
		t.Fatalf("应逐类核对十项，实际 %d 项", len(rows))
	}
	for _, row := range rows {
		if !slices.Contains(names, row.Subject) || row.Status != "pending" ||
			!strings.Contains(row.Message, "级别相符") || !strings.Contains(row.Message, "，报告 R04未能") {
			t.Fatalf("应仅缺报告主存储地点，实际 %s %s %s", row.Subject, row.Status, row.Message)
		}
		for _, source := range []Document{filing, doc} {
			if !slices.ContainsFunc(row.Evidence, func(ref Evidence) bool {
				return ref.AttachmentID == source.AttachmentID && ref.WordAnchor.Paragraph > 0 &&
					strings.Contains(ref.Quote, fields)
			}) {
				t.Fatalf("缺少 %s 具名字段的定位证据", source.Kind)
			}
		}
	}
	review := &ComprehensiveReview{Status: "complete", Items: rows}
	coverage := &Coverage{Status: "complete"}
	review.Publish([]Document{filing, doc}, coverage, nil, nil, 3)
	cards := coverage.Conclusions
	pending := 0
	for _, item := range review.Items {
		if item.Domain == "data" && item.Status == "pending" {
			pending++
		}
	}
	if len(cards) != 1 || pending != len(names) ||
		!strings.Contains(cards[0].Title, "10") || !strings.Contains(cards[0].Reason, "主存储位置") {
		t.Fatalf("共同缺口应合并发布并保留逐类结果，实际 %d 张卡、%d 项", len(cards), pending)
	}
}

// TestComprehensiveNestedScope 用途 检验括号内逗号、顶层分隔、子集差异和开放范围。
// 参数 t 为测试上下文。
// 返回值 无。
func TestComprehensiveNestedScope(t *testing.T) {
	const list = "预约信息（手机、时间）、流程日志"
	filing := comprehensiveDataForm(t, [3]string{list, "一般数据", "中心机房"})
	for _, tc := range []struct {
		names   string
		matched bool
	}{
		{"预约信息(手机,时间)、流程日志", true},
		{"预约信息（手机、日期）、流程日志", false},
		{"预约信息（手机、时间、流程日志", false},
		{"预约信息（手机、时间）、流程日志等", false},
		{"预约信息（手机、时间）、流程日志、流程日志", false},
	} {
		body := "本系统承载的数据包括" + tc.names + "。" + tc.names +
			"，均属于一般数据。所有数据均存储于中心机房。"
		rows := comprehensiveData(filing, carriedGradeReportFixture(body, "第三级"))
		if len(rows) == 0 {
			t.Fatal("未保留表六清单")
		}
		checked := 0
		for _, row := range rows {
			if row.Status == "checked" {
				checked++
			}
			if row.Subject == "手机" || row.Subject == "时间" {
				t.Fatalf("字段误作独立数据类 %q", row.Subject)
			}
		}
		if (checked == 2 && len(rows) == 2) != tc.matched {
			t.Errorf("%s 预期完整核对=%t，实际 %d/%d", tc.names, tc.matched, checked, len(rows))
		}
	}
}

// TestFilingNestedInventory 用途 核实最小单元总数只统计括号外的名称。
// 参数 t 为合成的报告清单测试上下文。
// 返回值 无。
func TestFilingNestedInventory(t *testing.T) {
	doc := filingInventoryReportFixture(t, []string{"R04 承载数据",
		"本系统的数据分类最小单元共两类，分别为预约信息（手机、顺序、时间）、流程日志。"}, nil)
	inventory := reportFilingDataInventory(doc)
	if !inventory.complete || len(inventory.entries) != 2 ||
		inventory.entries[0].text != "预约信息（手机、顺序、时间）" {
		t.Fatalf("字段不能改变最小单元总数，实际 %+v", inventory.entries)
	}
}

// TestComprehensiveCloudStorage 用途 只采信单选且写明平台的云存储地点。
// 参数 t 为含云选项与同名数据的测试上下文。
// 返回值 无。
func TestComprehensiveCloudStorage(t *testing.T) {
	for _, tc := range []struct{ cell, statement, status, message string }{
		{"√2 公有云：甲公有云平台", "", "pending", "，报告 R04未能"},
		{"√2 公有云：甲公有云平台", "所有数据均存储在甲公有云平台。", "checked", "主存储位置相符"},
		{"√2 公有云：甲公有云平台", "所有数据均存储在乙公有云平台。", "pending", "主存储位置不同"},
		{"√2 公有云：", "所有数据均存储在甲公有云平台。", "pending", "表六未能"},
		{"√2 公有云：甲公有云平台\n√4 政务云：乙政务云平台", "", "pending", "表六与报告"},
	} {
		filing := comprehensiveDataForm(t, [3]string{"预约信息", "一般数据", tc.cell})
		doc := carriedGradeReportFixture("预约信息属于一般数据。"+tc.statement, "第三级")
		rows := comprehensiveData(filing, doc)
		if len(rows) != 1 || rows[0].Status != tc.status || !strings.Contains(rows[0].Message, tc.message) {
			t.Errorf("预期 %s %s，实际 %+v", tc.status, tc.message, rows)
		}
	}
}

// TestComprehensiveNestedPublicationIsolation 用途 确认不同表的相同地点缺口不会互相合并。
// 参数 t 为合成多张表六和共同分级报告的测试上下文。
// 返回值 无。
func TestComprehensiveNestedPublicationIsolation(t *testing.T) {
	filing := comprehensiveDataForm(t,
		[3]string{"预约记录、办件信息", "一般数据", "中心机房"},
		[3]string{"查询记录、服务日志", "一般数据", "中心机房"})
	doc := carriedGradeReportFixture("预约记录、办件信息、查询记录、服务日志均为一般数据。", "第三级")
	review := &ComprehensiveReview{Items: comprehensiveData(filing, doc)}
	cards := review.publishComprehensive(nil, newConclusionSourceIndex([]Document{filing, doc}))
	if len(cards) != 2 || cards[0].ID == cards[1].ID ||
		!strings.Contains(cards[0].Reason, "办件信息") || !strings.Contains(cards[1].Reason, "查询记录") {
		t.Errorf("两张表六应各一张可复核卡，实际 %d 张", len(cards))
	}
}

// TestComprehensiveNestedQualifiedFields 用途 验证描述性前缀不能掩盖一组具体字段差异。
// 参数 t 为不同字段集合的合成材料测试上下文。
// 返回值 无。
func TestComprehensiveNestedQualifiedFields(t *testing.T) {
	filing := comprehensiveDataForm(t, [3]string{"预约信息（含手机号、时间）", "一般数据", "中心机房"})
	doc := carriedGradeReportFixture("预约信息（含姓名、日期）均为一般数据。所有数据均存储于中心机房。", "第三级")
	rows := comprehensiveData(filing, doc)
	if len(rows) == 0 || slices.ContainsFunc(rows, func(row ComprehensiveItem) bool { return row.Status != "pending" }) {
		t.Fatal("不同字段范围应保持待核")
	}
}
