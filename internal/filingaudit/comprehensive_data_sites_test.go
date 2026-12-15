package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestSelectedStorageSites 用途 确认同格跨段、多勾选位置均可核对，移除任一实填值不得宣称集合一致。
// 参数 t 为合成 Word 备案表及报告的测试上下文。
// 返回值 无。
func TestSelectedStorageSites(t *testing.T) {
	const east = "√2公有云：东部云平台"
	const west = "☑4政务云：西部云平台"
	const grade = "库存记录属于一般数据。"
	for _, sep := range []string{"\n□3混合云___\n", "  ", "；", "，  "} {
		f := comprehensiveDataForm(t, [3]string{"库存记录", "一般数据", east + sep + west})
		refs := carriedPairFormEvidence(f)[2]
		if len(refs) != 2 || refs[0].Quote != east || refs[1].Quote != west ||
			refs[0].WordAnchor.Column != 2 || refs[1].WordAnchor.Column != 2 ||
			(refs[0].Location != refs[1].Location) != strings.Contains(sep, "\n") {
			t.Errorf("每个选项应锚定原段，得到 %+v", refs)
		}
		for _, tc := range []struct{ places, want string }{
			{"西部云平台、东部云平台", "checked"},
			{"西部云平台", "pending"},
			{"西部云平台、北部云平台", "pending"},
			{"东部云平台。数据备份于西部云平台", "pending"},
			{"东部云平台或西部云平台", "pending"},
		} {
			d := carriedGradeReportFixture(grade+"所有数据均存储在"+tc.places+"。", "第三级")
			rows := comprehensiveData(f, d)
			if len(rows) != 1 || rows[0].Status != tc.want {
				t.Errorf("存储声明 %s 未按同口径集合核对，期望 %s，得到 %+v", tc.places, tc.want, rows)
			}
		}
	}
}

// TestSelectedStorageMissingReport 用途 多个具名位置与仅有处理活动的报告并存时，仅提示报告位置缺口。
// 参数 t 为两类数据共同存储的合成文档上下文。
// 返回值 无。
func TestSelectedStorageMissingReport(t *testing.T) {
	const east = "√2公有云：东部数据中心（公用平台）"
	const west = "√4政务云：东部数据中心（共享平台）"
	const processing = "数据处理活动涉及传输、存储、使用等环节"
	f := comprehensiveDataForm(t, [3]string{"订单记录、退款记录", "一般数据", east + "\n" + west})
	d := carriedGradeReportFixture("订单记录、退款记录均为一般数据。"+processing+"。", "第三级")
	pair := carriedDataPairPending(semanticJob{docs: []Document{f, d}}, Result{Status: "manual"})
	if strings.Contains(pair.Message, "表六缺少可定位的数据存储位置") || !strings.Contains(pair.Message, "表六已填写") {
		t.Errorf("双边缺口错误 %s", pair.Message)
	}
	rows := comprehensiveData(f, d)
	if len(rows) != 2 || len(groupedDataPublications(rows)) != 1 {
		t.Fatalf("共同存储缺口应逐类核对、统一发布，得到 %d 条", len(rows))
	}
	for _, row := range rows {
		if row.Status != "pending" || !strings.Contains(row.Message, "表六已填写") ||
			strings.Contains(row.Message, "表六与报告 R04未能") || len(row.Evidence) > 4 {
			t.Errorf("不应抹去表六已有地点 %s", row.Message)
		}
		for _, q := range []string{east, west, processing} {
			if !slices.ContainsFunc(row.Evidence, func(e Evidence) bool { return e.Quote == q && hasPhysicalReviewLocation(e) }) {
				t.Errorf("缺少实填原文 %s", q)
			}
		}
	}
}

// TestSelectedStorageGapScope 用途 只把同一份材料单侧缺存储证据的完整数据行交给同源归并。
// 参数 t 为位置不全、两侧冲突、分级缺失与同名多表情形的测试环境。
// 返回值 无。
func TestSelectedStorageGapScope(t *testing.T) {
	const name = "运单数据"
	const formSites = "√1私有云：北区机房\n√2公有云：南区机房"
	const processing = "数据处理活动包括传输、存储、使用。"
	const grade = "运单数据属于一般数据。"
	for _, tc := range []struct {
		form, body string
		gap        bool
	}{
		{formSites, grade + processing, true},
		{formSites, grade, true},
		{formSites, "运单数据属于重要数据。" + processing, false},
		{formSites, grade + "所有数据均存储于西区机房。", false},
		{formSites, grade + "所有数据均存储于云平台。运单数据存储于南区机房。", false},
		{"√1私有云：___", grade + processing, false},
	} {
		f := comprehensiveDataForm(t, [3]string{name, "一般数据", tc.form})
		d := carriedGradeReportFixture(tc.body, "第三级")
		rows := comprehensiveData(f, d)
		if len(rows) != 1 || rows[0].storageGapOnly != tc.gap {
			t.Errorf("归并范围不符合预期，报告 %s，预期仅缺存储 %t", tc.body, tc.gap)
			continue
		}
		if tc.gap && (len(rows[0].Evidence) < 2 || !separateMaterialSources(rows[0].Evidence[0], rows[0].Evidence[1])) {
			t.Error("存储证据不足也须保留报告数据及表六对应坐标")
		}
	}
	tab := [3]string{name, "一般数据", formSites}
	for _, row := range comprehensiveData(comprehensiveDataForm(t, tab, tab), carriedGradeReportFixture(grade+processing, "第三级")) {
		if row.storageGapOnly {
			t.Error("跨表数据同名歧义不能当作单侧存储缺口")
		}
	}
}
