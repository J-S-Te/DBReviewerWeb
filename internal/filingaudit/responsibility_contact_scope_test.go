package filingaudit

import (
	"strings"
	"testing"
)

// TestR05PersonnelSingleOwner 用途 确认生产计划只由本地按三栏姓名比对，模型不另行判断单位负责人分工。
// 参数 t 为生产注册表与提示词检查上下文。
// 返回值 无，缺少配对规则、重复判断或限定单一栏时失败。
func TestR05PersonnelSingleOwner(t *testing.T) {
	var owners int
	for _, spec := range checkpointRegistry {
		switch spec.CheckpointID {
		case "filing_unit_lead_responsibility":
			t.Error("不应再登记单独的表一06分管职责检查")
		case personnelContactField:
			owners++
			if spec.RuleID != "responsible_person" || spec.Mode != codeOnly || spec.Trigger != onPairedObject {
				t.Errorf("比对必须由同对象双边原件完成 %+v", spec)
			}
		}
	}
	if owners != 1 {
		t.Errorf("姓名比对应只登记一次，实际 %d", owners)
	}
	if strings.Contains(filingFormReviewPrompt, "查明是否为分管") || strings.Contains(followupPrompt, "表一 08 联系人和报告 R05") {
		t.Error("模型仍被要求判断单位负责人分工或仅比较08")
	}
}

// TestR05PersonnelRoleLabels 用途 验证不同写法下同一角色与表一三栏任一同名即可，其他章节和角色不能代替。
// 参数 t 为同一对象的合成备案表及报告。
// 返回值 无，姓名、原件定位或结论错误时失败。
func TestR05PersonnelRoleLabels(t *testing.T) {
	for _, tc := range []struct {
		label  string
		match  int
		status string
	}{
		{"负责人：陈甲", 0, "checked"},
		{"负责人：陈甲为直接负责的主管人员。", 0, "checked"},
		{"负责人：陈甲，职务为工程师。", 0, "checked"},
		{"技术科负责人李乙为直接负责的主管人员。", 1, "checked"},
		{"负责人：陈甲不是直接负责的主管人员。", -1, "insufficient_evidence"},
		{"主管人：李乙", 1, "checked"},
		{"网络安全负责人：王丙", 2, "checked"},
		{"主管人员姓名：钱丁", -1, "issue_found"},
		{"负责人陈甲不担任直接负责的主管人员。", -1, "insufficient_evidence"},
		{"项目负责人：陈甲", -1, "insufficient_evidence"},
		{"负责人：待定", -1, "insufficient_evidence"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f, r, locations := personnelDocs(personnelCase{head: "陈甲", contact: "李乙", data: "王丙",
				reportLine: tc.label, reportSystem: "同一系统"}, "同案")
			f.AttachmentID, r.AttachmentID = "form", "report"
			r.Lines = append(r.Lines, Line{Location: "其他章节", Text: "负责人：王丙"})
			got, ok := plannedPersonnelContact(f, r)
			if !ok || got.Status != tc.status {
				t.Fatalf("预期 %s 实际 %+v", tc.status, got)
			}
			if tc.match >= 0 && (len(got.Evidence) != 2 || got.Evidence[0].Location != locations[tc.match] ||
				got.Evidence[1].Location != r.Lines[2].Location) {
				t.Fatalf("应引用命中栏和R05 %+v", got.Evidence)
			}
		})
	}
}

// TestPersonnelScopeBoundaries 用途 限制同名证据仅来自表一和报告安全责任栏，防止误采其他联系人。
// 参数 t 为含其他章节和同名非目标人员的合成材料。
// 返回值 无，越界或未能识别本章有效角色时失败。
func TestPersonnelScopeBoundaries(t *testing.T) {
	f := auditFixture(form, "表.docx", "系统名称：样例", "表一（1/1）单位基本情况", "06 单位负责人 姓名：陈甲",
		"表六（1/1）数据摸底调查表", "10 数据安全管理部门联系人 姓名：李乙")
	r := auditFixture(report, "报告.docx", "系统名称：样例", "R01 责任主体", "负责人：陈甲",
		"R05 安全责任", "主管人：李乙", "R06 业务信息", "直接负责的主管人员：陈甲")
	names := reportSupervisorNames(r)
	if len(names) != 1 || names[0].text != "李乙" {
		t.Fatalf("报告姓名越界 %+v", names)
	}
	contacts := personnelValues(filingPersonnelReadings(f))
	if len(contacts) != 1 || contacts[0].text != "陈甲" {
		t.Fatalf("表一姓名越界 %+v", contacts)
	}
	if found := reportSupervisorNames(auditFixture(report, "单件.docx", "负责人：陈甲")); len(found) > 0 {
		t.Fatal("没有章节依据不能把普通负责人当成 R05 主管人")
	}
}
