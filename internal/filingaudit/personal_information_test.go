package filingaudit

import (
	"slices"
	"strings"
	"testing"
)

// TestPrivacyClassification 用途 验证具体字段、年龄、组合风险和排除语境与表六勾选的关系。
// 参数 t 为逐表独立的 Word 原件测试上下文。
// 返回值 无。
func TestPrivacyClassification(t *testing.T) {
	const normal = "√3涉及一般个人信息 □4不涉及"
	const none = "□3涉及一般个人信息 √4不涉及"
	const sensitive = "√1涉及敏感个人信息"
	const minor = "√2涉及未成年人的个人信息"
	for _, tc := range []struct{ data, selected, want, keyword string }{

		{"个人支付账号、个人收入明细", normal, "issue_found", "敏感"},
		{"连续精准定位信息", normal, "issue_found", "敏感"},
		{"个人既往病史", normal, "issue_found", "敏感"},
		{"个人犯罪记录信息", normal, "issue_found", "敏感"},
		{"未成年人匿名化统计结果", none, "checked", ""},
		{"未满14周岁未成年人个人信息", normal, "issue_found", "未成年"},
		{"不采集身份证号、银行卡号，但实际保存个人手机号", none, "issue_found", "手机"},
		{"用户手机号码、设备指纹", normal, "checked", ""},
		{"预约登记（手机号，姓名，身份证号）", normal, "insufficient_evidence", "核实"},
		{"用户姓名与在线问诊记录关联", normal, "insufficient_evidence", "核实"},
		{"姓名、工号、医院科室", normal, "checked", ""},
		{"公用账号、企业银行账户、设备指纹信息", none, "checked", ""},
		{"非敏感个人信息（仅姓名）", normal, "checked", ""},
		{"本系统不涉及敏感个人信息，仅处理会员姓名", normal, "checked", ""},
		{"本系统无需采集病历或用药记录", none, "checked", ""},
		{"已采集患者病历后进行匿名化统计", none, "issue_found", "病历"},
		{"手机号、身份证号字段填写示例", none, "checked", ""},
		{"手机号、身份证号均未采集", none, "checked", ""},
		{"未成年人保护制度、设备运行信息", none, "checked", ""},
		{"设备健康状况、指纹识别模块状态", none, "checked", ""},
		{"个人手机号码及电子邮箱", none, "issue_found", "手机"},
		{"同一用户手机号码与信贷申请关联", normal, "insufficient_evidence", "核实"},
		{"采集居民身份证照片用于校验，不留存", normal, "issue_found", "敏感"},
		{"14周岁以上未成年人的个人信息", minor, "checked", ""},
		{"设备型号、生产计划、用户联系电话及姓名", none, "issue_found", "姓名"},
		{"未满十四周岁的未成年人健康档案", sensitive, "issue_found", "未成年"},
		{"用户人脸识别特征", normal, "issue_found", "敏感"},
		{"会员宗教信仰", normal, "issue_found", "敏感"},
		{"残障人士身份信息", normal, "issue_found", "敏感"},
		{"电子病历、用药记录", normal, "issue_found", "敏感"},
		{"个人银行卡号", normal, "issue_found", "敏感"},
		{"用户连续定位轨迹", normal, "issue_found", "敏感"},
		{"6至12周岁学生姓名、学籍号", minor, "issue_found", "敏感"},
		{"不满十四周岁儿童学籍", sensitive, "issue_found", "未成年"},
		{"14至17岁学生姓名", minor, "checked", ""},
		{"未成年人姓名", normal, "issue_found", "未成年"},
		{"未成年人的个人信息", minor, "checked", ""},
		{"不满14周岁儿童学籍", sensitive + " " + minor, "checked", ""},
		{"个人征信报告", none, "issue_found", "征信"},
		{"居民身份证照片", normal, "issue_found", "敏感"},
		{"加密存储的患者诊断记录", normal, "issue_found", "敏感"},
		{"去标识化后的患者病历", none, "issue_found", "病历"},
		{"用户身份证号", normal, "checked", ""},
		{"员工工号与电子邮箱", none, "issue_found", "工号"},
		{"用户人脸识别模板", normal, "issue_found", "敏感"},
		{"仅采集用户姓名，不含人脸模板", normal, "checked", ""},
		{"仅保留无法识别且不可复原的匿名统计", none, "checked", ""},
		{"无个人信息", none, "checked", ""},
		{"不涉及任何未成年人个人信息", none, "checked", ""},
		{"未采集身份证号和人脸信息", none, "checked", ""},
		{"用户手机号（展示时已脱敏）", none, "issue_found", "手机"},
		{"登录账号、员工姓名和工号", none, "issue_found", "姓名"},
		{"用户姓名、手机号", normal, "checked", ""},
		{"申请人姓名和身份证号码", normal, "insufficient_evidence", "核实"},
		{"业务流水号、设备健康状态和机房位置", none, "checked", ""},
		{"仅保留不可复原的匿名化诊疗统计数据", none, "checked", ""},
		{"仅记录设备指纹、IP粗略位置", none, "checked", ""},
		{"计划新增人脸识别功能", none, "checked", ""},
		{"不存储病历、银行卡号", none, "checked", ""},
		{"【身份证号已脱敏】、申请编号", none, "checked", ""},
		{"医院工作人员通讯录（姓名、办公电话）", normal, "checked", ""},
		{"仅保留匿名化统计结果；用户指纹模板", normal, "issue_found", "敏感"},
		{"不采集身份证号，实际保存用户手机号", none, "issue_found", "手机"},
	} {
		f := branchWordFixture(t, "表六（1/1）数据摸底调查表", [][]string{{"01 数据名称", tc.data}, {"06 个人信息涉及情况", tc.selected}})
		checks := planFilingPersonalConditions(f, filingSubcheckTables(f, 6)[0])
		if len(checks) == 0 || checks[0].Status != tc.want || !strings.Contains(checks[0].Message, tc.keyword) {
			if len(checks) == 0 {
				t.Errorf("缺勾选回执 %s", tc.data)
				continue
			}
			t.Errorf("%s 希望 %s %s，得到 %s %s", tc.data, tc.want, tc.keyword, checks[0].Status, checks[0].Message)
		} else if tc.want != "checked" && len(checks[0].Evidence) < 2 {
			t.Errorf("%s 缺双边原件", tc.data)
		}
	}
}

// privacyFixture 用途 构造带唯一身份和独立值格的配对材料。
// 参数 t 为测试上下文，data 为表六数据名，choice 为勾选项，body 为报告原文行。
// 返回值 同一对象的表单和报告。
func privacyFixture(t *testing.T, data, choice string, body ...string) []Document {
	t.Helper()
	f := branchWordFixture(t, "表六（1/1）数据摸底调查表", [][]string{{"01 数据名称", data}, {"06 个人信息涉及情况", choice}, {"07 数据总量", "2GB √2 3万条"}})
	const name = "定级对象名称：综合预约系统"
	f.Lines = append(f.Lines, Line{Location: "第 90 段", Text: name})
	r := Document{Kind: report, AttachmentID: "privacy-report", FileName: "定级报告.docx", Lines: wordLines(append([]string{name, "（四）承载数据"}, body...))}
	return []Document{f, r}
}

// TestPrivacyPair 用途 核对同名实填数据及系统范围否定，拒绝跨表、跨对象借用。
// 参数 t 为同一对象、不同对象和无关语境的测试上下文。
// 返回值 无。
func TestPrivacyPair(t *testing.T) {
	for _, tc := range []struct {
		body, choice string
		conflict     bool
	}{
		{"本系统采集预约记录（患者病历、用药记录）。", "√3涉及一般个人信息", true},
		{"预约记录只涉及一般个人信息。", "√1涉及敏感个人信息", true},
		{"本系统不采集个人信息，接收第三方提供的个人信息。", "√3涉及一般个人信息", false},
		{"预约记录不含有个人信息。", "√2涉及未成年人的个人信息", true},
		{"预约记录不涉及未成年人个人信息。", "√2涉及未成年人的个人信息", true},
		{"已完成预约记录的字段检查。", "√4不涉及", false},
		{"访客预约记录包含患者病历。", "√4不涉及", false},
		{"预约记录包含患者诊疗记录和用药记录。", "√3涉及一般个人信息", true},
		{"本系统的预约记录包含个人银行账号。", "√3涉及一般个人信息", true},
		{"预约记录中未采集身份证照片。", "√3涉及一般个人信息", false},
		{"预约记录不涉及个人信息的说法不准确。", "√4不涉及", false},
		{"预约记录包含匿名化统计信息。", "√4不涉及", false},
		{"预约记录包含用户姓名与人脸模板。", "√1涉及敏感个人信息", false},
		{"预约记录包含用户姓名和指纹模板。", "√3涉及一般个人信息", true},
		{"预约记录含姓名及个人手机号。", "√4不涉及", true},
		{"预约记录涉及敏感个人信息。", "√3涉及一般个人信息", true},
		{"预约记录不涉及敏感个人信息。", "√1涉及敏感个人信息", true},
		{"本系统不涉及个人信息。", "√3涉及一般个人信息", true},
		{"预约记录不涉及敏感个人信息。", "√3涉及一般个人信息", false},
		{"预约记录不采集个人银行卡号，另有病历信息包含患者处方。", "√3涉及一般个人信息", false},
		{"预约记录仅含订单号。其他系统存储患者诊疗记录。", "√4不涉及", false},
		{"预约记录含订单号，病历数据含患者诊疗记录。", "√4不涉及", false},
		{"填写示例：预约记录包含患者病历。", "√4不涉及", false},
	} {
		docs := privacyFixture(t, "预约记录", tc.choice, tc.body)
		for _, same := range []bool{true, false} {
			if !same {
				docs[1].Lines[0].Text = "定级对象名称：企业库存管理系统"
			}
			checks := PlanAuditSubchecks(docs, Unit{})
			i := slices.IndexFunc(checks, func(c AuditSubcheck) bool { return c.Key == "filing_form_branch_personal_selection" })
			if i < 0 {
				t.Fatal("表六06回执丢失")
			}
			check := checks[i]
			if (check.Status == "issue_found") != (same && tc.conflict) {
				t.Errorf("%s 同对象%t 得到 %s %s", tc.body, same, check.Status, check.Message)
				continue
			}
			if same && tc.conflict {
				if len(check.Evidence) < 2 || !slices.ContainsFunc(check.Evidence, func(e Evidence) bool {
					return e.AttachmentID == "privacy-report" && e.Location == "第 3 段" && e.HasDirectQuote()
				}) {
					t.Errorf("缺少报告实际数据行 %s", tc.body)
				}
				if !strings.Contains(check.Message, "报告") {
					t.Errorf("缺双边说明 %s", check.Message)
				}
			}
		}
	}
}

// TestPrivacyImpact 用途 确认具体后果与报告风险论证分开，敏感性和规模本身不推升等级。
// 参数 t 为全面审核和终审回执的测试上下文。
// 返回值 无。
func TestPrivacyImpact(t *testing.T) {
	for _, tc := range []struct{ data, claim, want string }{
		{"预约记录含人脸识别特征。", "泄露后可能导致用户身份被冒用，对公民合法权益造成一般损害。", ""},
		{"预约记录含人脸识别特征。", "对公民合法权益造成一般损害，不会影响社会秩序。", "attention"},
		{"预约记录含人脸识别特征。", "数据泄露将使申请人的身份被盗用，对公民合法权益造成一般损害，不会对社会秩序造成损害。", ""},
		{"预约记录含个人手机号码。", "不会对公民合法权益造成任何损害。", "attention"},
		{"预约记录含不满十四周岁学生的个人信息。", "可能导致未成年人被冒名办理业务，对公民权益造成一般损害。", ""},
		{"预约记录只含个人姓名。", "泄露后可能影响居民生活，对公民权益造成一般损害。", ""},
		{"预约记录含个人金融账户。", "未经加密，因此定为第二级。", ""},
		{"预约记录含个人金融账户。", "经过加密，不可能对公民合法权益造成损害。", "attention"},
		{"预约记录包含个人医疗健康信息。", "对公民权益造成一般损害，该问题可能导致患者挂号受阻。", ""},
		{"预约记录仅含个人手机号码。", "对公民合法权益造成一般损害。", ""},
		{"预约记录不涉及敏感个人信息。", "不会对公民合法权益造成任何损害。", ""},
		{"预约记录不涉及个人信息。", "不会对公民合法权益造成任何损害。", ""},
		{"预约记录仅含患者病历的匿名化统计结果。", "不会对公民合法权益造成任何损害。", ""},
		{"预约记录含患者病历。", "对公民、法人和其他组织的合法权益无损害。", "attention"},
		{"预约记录包括患者病历和用药记录。", "不会对公民合法权益造成任何损害。", "attention"},
		{"预约记录涉及个人银行账户，累计120万条。", "系统已加密，因此无需分析个人权益并定为第二级。", "attention"},
		{"预约记录含人脸识别特征。", "对公民合法权益造成一般损害。", "attention"},
		{"预约记录含人脸识别特征。", "泄露后可能导致用户身份被冒用，对公民合法权益造成严重损害。", ""},
		{"预约记录含人脸识别特征，覆盖120万人。", "可能导致财产损失并影响社会秩序，对公民合法权益造成严重损害。", ""},
		{"预约记录仅含订单编号。", "对公民合法权益造成一般损害。", ""},
	} {
		docs := privacyFixture(t, "预约记录", "√3涉及一般个人信息", tc.data, "R07 受侵害客体", "公民、法人和其他组织的合法权益。", "R08 侵害程度", tc.claim)
		detail, _ := PlanComprehensive(docs, BatchResult{})
		c := &Coverage{Status: "complete"}
		detail.Publish(docs, c, nil, nil, 2)
		var hits int
		for _, card := range c.Conclusions {
			if card.CheckKey != "personal_impact_reason" {
				continue
			}
			hits++
			if card.Conclusion != tc.want || len(card.Evidence) < 2 || !strings.Contains(card.Reason, "核对") {
				t.Errorf("不当发布 %s %+v", tc.claim, card)
			}
		}
		if (hits == 1) != (tc.want != "") {
			t.Errorf("期望 %q 得到%d张 %s", tc.want, hits, tc.claim)
		}
	}
}

// TestPrivacyMultiSheet 用途 检验同名歧义和不同表六的证据归属及正式发布。
// 参数 t 为多张表六的解析、核对和终审上下文。
// 返回值 无。
func TestPrivacyMultiSheet(t *testing.T) {
	for _, tc := range []struct {
		other string
		want  int
	}{{"预约记录", 0}, {"访问日志", 1}, {"预约记录明细", 1}} {
		docs := privacyFixture(t, "预约记录", "√4不涉及", "预约记录包含患者病历。")
		var markup strings.Builder
		markup.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
		for _, pair := range [][2]string{{"1/2", tc.other}, {"2/2", "预约记录"}} {
			markup.WriteString(`<w:p><w:r><w:t>表六（` + pair[0] + `）数据摸底调查表</w:t></w:r></w:p><w:tbl>`)
			writeObjectFieldRows(&markup, [][]string{{"01 数据名称", pair[1]}, {"06 个人信息涉及情况", "√4不涉及"}})
			markup.WriteString(`</w:tbl>`)
		}
		markup.WriteString(`</w:body></w:document>`)
		docs[0] = parseSyntheticFilingDocx(t, markup.String())
		docs[0].Lines = append(docs[0].Lines, Line{Location: "第 100 段", Text: docs[1].Lines[0].Text})
		checks := PlanAuditSubchecks(docs, Unit{})
		count := 0
		for _, check := range checks {
			if check.Key != filingFormBranchPrefix+"personal_selection" {
				continue
			}
			count++
			if check.Status == "issue_found" && (count != 2 || len(check.Evidence) != 3) {
				t.Error("应仅定位第二张表的名称格、选项及报告原文")
			}
		}
		if count != 2 {
			t.Fatal("没有独立核对两张表六")
		}
		var published int
		for _, card := range BuildAuditConclusions(&Coverage{Subchecks: checks}, nil, docs...) {
			if card.CheckKey != filingFormBranchPrefix+"personal_selection" {
				continue
			}
			published++
			if card.Conclusion != "defect" || len(card.Evidence) != 3 {
				t.Errorf("发布结果 %s，引用%d处", card.Conclusion, len(card.Evidence))
			}
		}
		if published != tc.want {
			t.Errorf("另一张表为%s，期望%d项，实际%d项", tc.other, tc.want, published)
		}
	}
}

// TestPrivacyMissingChoice 用途 实填清单确立适用条件后，未选和图像未读应区别处理。
// 参数 t 为未选状态、已确认勾选和不确定状态的测试上下文。
// 返回值 无。
func TestPrivacyMissingChoice(t *testing.T) {
	const empty = "□1涉及敏感个人信息 □2涉及未成年人的个人信息 □3涉及一般个人信息 □4不涉及"
	for _, tc := range []struct{ choice, want string }{{empty, "issue_found"}, {"选项见图片", "insufficient_evidence"}, {"√1涉及敏感个人信息 √4不涉及", "issue_found"}} {
		f := privacyFixture(t, "患者病历", tc.choice)[0]
		checks := planFilingPersonalConditions(f, filingSubcheckTables(f, 6)[0])
		if len(checks) == 0 || checks[0].Status != tc.want {
			t.Errorf("%s 未返回 %s", tc.choice, tc.want)
		}
	}
}

// TestPrivacyPublicationGuard 用途 模板文字和其他栏的勾选不能核销表六真实缺口。
// 参数 t 为终审缺失项过滤的测试上下文。
// 返回值 无。
func TestPrivacyPublicationGuard(t *testing.T) {
	issue := Issue{RuleID: carriedDataRuleID, Kind: "pending", Message: "表六06个人信息涉及情况未见勾选"}
	for _, tc := range []struct {
		text    string
		dismiss bool
	}{
		{"个人信息涉及情况 □1涉及敏感个人信息 □2涉及未成年人的个人信息 □3涉及一般个人信息 □4不涉及", false},
		{"个人信息涉及情况 √1涉及敏感个人信息", true},
		{"个人信息涉及情况 √3涉及一般个人信息", true},
		{"个人信息涉及情况 √4不涉及", true},
		{"个人信息涉及情况 □4不涉及。其他项目√3涉及一般个人信息", false},
	} {
		d := Document{Kind: form, Lines: wordLines([]string{tc.text})}
		if contradictedIssue(issue, d, comparable(tc.text), "") != tc.dismiss {
			t.Errorf("错误过滤 %s", tc.text)
		}
		count := Issue{RuleID: carriedDataRuleID, Message: "表六06勾选个人信息，表六07万条缺少实填数值"}
		if contradictedIssue(count, d, comparable(tc.text), "") {
			t.Error("实填勾选不能代替数量")
		}
	}
}

// TestPrivacyQualityBoundary 用途 阻止局部窗口用个人信息或条数自行推出最低定级，保留有原文的矛盾。
// 参数 t 为语义质量结论测试上下文。
// 返回值 无。
func TestPrivacyQualityBoundary(t *testing.T) {
	for _, tc := range []struct {
		message, first, second string
		keep                   bool
	}{
		{"涉及敏感个人信息应至少定为第三级", "包含敏感个人信息", "定级为第二级", false},
		{"个人信息达到100万条应定为三级", "用户个人信息100万条", "定级为二级", false},
		{"涉及敏感个人信息，属于重要数据", "涉及敏感个人信息", "拟定为一般数据", false},
		{"涉及个人信息，报告规定最低第三级与表三实填不符", "本对象的最低等级为第三级", "表三勾选第二级", true},
		{"个人信息涉及情况存在矛盾", "含患者病历", "不涉及个人信息", true},
		{"重要数据等级至少第三级", "重要数据", "实填第二级", true},
	} {
		finding := QualityFinding{Category: "classification", Type: "fact_conflict", Severity: "defect", Message: tc.message,
			Evidence: []Evidence{{Location: "第 1 段", Quote: tc.first}, {Location: "第 2 段", Quote: tc.second}}}
		if keepQualityAtPublication(finding) != tc.keep {
			t.Errorf("判断错误 %s", tc.message)
		}
	}
}

// TestPrivacySingleReport 用途 验证独立报告仍可分析论证，丢失坐标或未能指向原文时不发推断卡。
// 参数 t 为单报告与证据缺损场景的测试上下文。
// 返回值 无。
func TestPrivacySingleReport(t *testing.T) {
	docs := privacyFixture(t, "预约记录", "√1涉及敏感个人信息", "采集患者就诊记录。", "R08 侵害程度", "不会对公民合法权益造成任何损害。")
	for _, anchored := range []bool{true, false} {
		if !anchored {
			docs[1].Lines[2].Location = ""
		}
		detail, _ := PlanComprehensive(docs[1:], BatchResult{})
		coverage := &Coverage{}
		detail.Publish(docs[1:], coverage, nil, nil, 2)
		if slices.ContainsFunc(coverage.Conclusions, func(c AuditConclusion) bool { return c.CheckKey == personalImpactKey }) != anchored {
			t.Errorf("独立报告证据可定位 %t 时发布错误", anchored)
		}
	}
}
