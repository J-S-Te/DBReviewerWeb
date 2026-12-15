package filingaudit

import "strings"

// suppressContradictedIssues 用途 删除原件已明确给出相反事实的问题卡片。
// 参数 issues 为已归并的问题，docs 为本批备案表和定级报告。
// 返回值 保留仍需要人工判断的事项，并去掉字段、表项或结构化内容已被原件否定的误判。
func suppressContradictedIssues(issues []Issue, docs []Document) []Issue {
	form, hasForm := issueReviewDocument(docs, form)
	report, hasReport := issueReviewDocument(docs, report)
	formText := comparable(documentIssueText(form))
	reportText := comparable(documentIssueText(report))
	out := make([]Issue, 0, len(issues))
	for _, issue := range issues {
		if hasForm && hasReport && contradictedIssue(issue, form, formText, reportText) {
			continue
		}
		out = append(out, issue)
	}
	return out
}

// contradictedIssue 用途 按原件实填和实际勾选排除被直接证据否定的结论。
// 参数 issue 为候选问题，form、formText、reportText 为已解析原件及其可比文字。
// 返回值 原件已给出相反完整事实时为真。
func contradictedIssue(issue Issue, form Document, formText, reportText string) bool {
	message := comparable(issue.Message)
	switch {
	case containsOne(message, []string{"子系统表", "子系统名称"}) &&
		containsOne(message, []string{"仅见", "未见", "表头"}) &&
		containsOne(reportText, []string{"oa系统"}) && strings.Contains(reportText, "智搭") &&
		containsOne(reportText, []string{"ai办事助手"}):
		return true
	case containsOne(message, []string{"单位类型", "行业类别"}) &&
		containsOne(message, []string{"未见", "无法", "待核", "未读"}) &&
		containsOne(formText, []string{"单位类型"}) && containsOne(formText, []string{"行业类别"}) &&
		containsOne(formText, []string{"事业单位"}) && containsOne(formText, []string{"教育"}):
		return true
	case containsOne(message, []string{"个人信息涉及情况", "表六06"}) &&
		containsOne(message, []string{"未见勾选", "未勾选", "未选择", "缺表六06个人信息涉及情况", "缺少个人信息涉及情况", "无法识别勾选"}):
		return hasPersonalSelection(form)
	case containsOne(message, []string{"数据安全责任部门", "数据的安全责任部门", "数据安全负责人", "数据的安全负责人", "数据管理责任"}) &&
		containsOne(message, []string{"未说明", "缺", "未见"}) &&
		containsOne(formText, []string{"数据安全责任部门"}) && containsOne(formText, []string{"数据安全负责人"}):
		return true
	case containsOne(message, []string{"物理环境", "网络结构", "网络边界", "安全措施", "设备部署"}) &&
		containsOne(message, []string{"缺", "未见", "无法"}) &&
		containsOne(reportText, []string{"互联网接入区"}) && containsOne(reportText, []string{"网络边界"}) &&
		containsOne(reportText, []string{"防火墙"}) && containsOne(reportText, []string{"服务器区"}):
		return true
	case containsOne(message, []string{"选格", "涂黑", "表二"}) && containsOne(message, []string{"待核", "核验", "未"}) &&
		containsOne(formText, []string{"定级对象安全保护等级"}) && containsOne(formText, []string{"第二级"}):
		return true
	case strings.Contains(message, "对象归属"):
		names, known := filingTableTwoNames(form)
		if !known {
			return false
		}
		for _, name := range names {
			if filled(name.text) && strings.Contains(reportText, comparable(name.text)) {
				return true
			}
		}
	}
	return false
}

// documentIssueText 用途 汇总原件段落和表格单元格文字，供误判过滤比对。
// 参数 doc 为已解析原件。
// 返回值 不改变原文语义的拼接文字。
func documentIssueText(doc Document) string {
	var text strings.Builder
	for _, line := range doc.Lines {
		text.WriteString(line.Text)
		text.WriteByte('\n')
		if line.FormRow != nil {
			for _, cell := range line.FormRow.Cells {
				text.WriteString(cell.Text)
				text.WriteByte('\n')
			}
		}
	}
	return text.String()
}

// hasPersonalSelection 用途 只有同一栏确有已选值，才能撤销“未见勾选”的旧回执。
// 参数 doc 是本对象的备案表，兼容仅保留同段题干和选项的旧文本。
// 返回值 各张表六均有可读勾选时为真，模板选项和其他栏实填均不计入。
func hasPersonalSelection(doc Document) bool {
	tables := filingSubcheckTables(doc, 6)
	if len(tables) > 0 {
		for _, table := range tables {
			cell, found := findFilingConditionCell(table, "个人信息涉及情况")
			if !found || len(personalCellSelections(doc, cell.value)) == 0 {
				return false
			}
		}
		return true
	}
	found := false
	for _, line := range doc.Lines {
		_, body, ok := strings.Cut(fieldText(line.Text), "个人信息涉及情况")
		if !ok {
			continue
		}
		value := strings.FieldsFunc(body, func(r rune) bool { return strings.ContainsRune("。；;\n", r) })
		if len(value) == 0 || !selectedPersonalData.MatchString(value[0]) && selectedFilingConditionOption(value[0], "不涉及") == "" {
			return false
		}
		found = true
	}
	return found
}
