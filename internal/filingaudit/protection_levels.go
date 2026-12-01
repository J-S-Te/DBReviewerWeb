package filingaudit

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var protectionSubjects = [...]string{
	"公民、法人和其他组织的合法权益", "社会秩序、公共利益", "国家安全或地区安全、国计民生",
}
var protectionDegrees = [...]string{"一般损害", "严重损害", "特别严重损害"}
var protectionMatrix = [3][3]int{{1, 2, 2}, {2, 3, 4}, {4, 5, 5}}

var reportGradeSentence = regexp.MustCompile(
	`(业务信息安全保护等级|系统服务安全保护等级|网络安全保护等级|定级对象安全保护等级|安全保护等级)(?:确定为|为|[:：])(第[一二三四五1-5]级)`,
)
var degreePhrase = regexp.MustCompile(`特别严重损害|严重损害|一般损害`)
var degreeDeclaration = regexp.MustCompile(`(?:造成|构成|属于|判定为|确定为|程度为|程度[：:])(?:特别严重损害|严重损害|一般损害)`)

type levelCriterion struct {
	index int
	line  int
}

type protectionNarrative struct {
	subjects []levelCriterion
	degrees  []levelCriterion
	grade    []levelCriterion
}

type reportProtection struct {
	parts [2]protectionNarrative
	final []levelCriterion
}

// readReportProtection 用途 从定级报告的正文小节和独立等级声明提取可交叉核对的证据。
// 参数 doc 为已解析的定级报告。
// 返回值 业务信息、系统服务及最终等级的原文位置和值。
func readReportProtection(doc Document) (facts reportProtection) {
	part, section := 0, ""
	for index, line := range doc.Lines {
		if line.Matrix != nil {
			continue
		}
		text := strings.Join(strings.Fields(line.Text), "")
		for _, match := range reportGradeSentence.FindAllStringSubmatch(text, -1) {
			grade, _ := strconv.Atoi(levelValue(match[2]))
			switch match[1] {
			case "业务信息安全保护等级":
				facts.parts[0].grade = append(facts.parts[0].grade, levelCriterion{grade, index})
			case "系统服务安全保护等级":
				facts.parts[1].grade = append(facts.parts[1].grade, levelCriterion{grade, index})
			default:
				facts.final = append(facts.final, levelCriterion{grade, index})
			}
		}
		if next, field, ok := protectionSection(text); ok {
			part, section = next, field
		}
		facts.parts[part].readCriterion(text, section, index)
	}
	return facts
}

// protectionSection 用途 识别报告中两类定级分析的客体、程度及小节切换。
// 参数 text 为去除版式空白的段落。
// 返回值 分项、可提取的字段及是否识别出小节。
func protectionSection(text string) (int, string, bool) {
	text = headingPrefix.ReplaceAllString(text, "")
	for index, name := range []string{"业务信息", "系统服务"} {
		if !strings.HasPrefix(text, name) {
			continue
		}
		switch {
		case strings.Contains(text, "保护等级的确定"), strings.HasPrefix(text, name+"描述"):
			return index, "", true
		case strings.Contains(text, "侵害程度"), strings.Contains(text, "侵害客体论证") && strings.Contains(text, "损害"):
			return index, "degree", true
		case strings.Contains(text, "破坏时") &&
			(strings.Contains(text, "侵害客体") || strings.Contains(text, "侵害的客体")),
			strings.HasPrefix(text, name+"侵害客体论证"):
			return index, "subject", true
		}
	}
	if strings.HasPrefix(text, "安全保护等级的确定") {
		return 0, "", true
	}
	return 0, "", false
}

// readCriterion 用途 从当前小节收集明确的客体或程度，排除不确定和未选择的文字。
// 参数 text、section、line 为段落、所属小节和原文行索引。
// 返回值 无。
func (n *protectionNarrative) readCriterion(text, section string, line int) {
	if section == "" || strings.Contains(text, "填写说明") || strings.Contains(text, "参考示例") {
		return
	}
	for _, uncertain := range []string{"不涉及", "未选择", "不会", "未造成", "不造成", "不属于", "不构成", "待确定", "可能造成"} {
		if strings.Contains(text, uncertain) {
			return
		}
	}
	if section == "subject" {
		n.subjects = append(n.subjects, matchProtectionSubjects(text, line)...)
		if !degreeDeclaration.MatchString(text) {
			return
		}
	}
	for _, phrase := range degreePhrase.FindAllString(text, -1) {
		n.degrees = append(n.degrees, levelCriterion{slices.Index(protectionDegrees[:], phrase), line})
	}
}

// matchProtectionSubjects 用途 返回文字中明确出现的模板客体类别。
// 参数 text、line 为当前小节中的文字和原文行索引。
// 返回值 对应客体及其原文位置。
func matchProtectionSubjects(text string, line int) []levelCriterion {
	normalized := comparable(text)
	normalized = strings.ReplaceAll(normalized, "公众利益", "公共利益")
	normalized = strings.ReplaceAll(normalized, "社会秩序和公共利益", "社会秩序公共利益")
	normalized = strings.ReplaceAll(normalized, "国家安全或地区安全和国计民生", "国家安全或地区安全国计民生")
	var found []levelCriterion
	for index, name := range protectionSubjects {
		if strings.Contains(normalized, comparable(name)) {
			found = append(found, levelCriterion{index, line})
		}
	}
	return found
}

// unambiguousCriterion 用途 在同一小节只有一个确定取值时提取其位置。
// 参数 values 为同一字段的候选值与原文位置。
// 返回值 可核验的值，证据缺失或冲突时返回 false。
func unambiguousCriterion(values []levelCriterion) (levelCriterion, bool) {
	if len(values) == 0 {
		return levelCriterion{}, false
	}
	for _, value := range values[1:] {
		if value.index != values[0].index {
			return levelCriterion{}, false
		}
	}
	return values[0], true
}

// reportLevelLines 用途 提供需要优先保留的定级论证及等级原文索引。
// 参数 doc 为实际定级报告。
// 返回值 来自报告正文的相关段落索引集合。
func reportLevelLines(doc Document) map[int]bool {
	facts := readReportProtection(doc)
	lines := make(map[int]bool)
	for _, part := range facts.parts {
		for _, field := range [][]levelCriterion{part.subjects, part.degrees, part.grade} {
			for _, item := range field {
				lines[item.line] = true
			}
		}
	}
	for _, item := range facts.final {
		lines[item.line] = true
	}
	return lines
}

// checkReportProtection 用途 独立核对实际客体及程度推导、分项正文、矩阵选中格和最终等级。
// 参数 out 为当前规则结果，doc 为同一份定级报告。
// 返回值 可用于与备案表交叉核对的正文等级。
func checkReportProtection(out *evaluation, doc Document) map[string][]value {
	facts := readReportProtection(doc)
	grades := make(map[string][]value)
	keys := [2]string{"business_level", "system_level"}
	names := [2]string{"业务信息", "系统服务"}
	for index, part := range facts.parts {
		for _, grade := range part.grade {
			grades[keys[index]] = append(grades[keys[index]], reportGradeValue(doc, grade))
		}
		checkProtectionPart(out, doc, part, index+1, names[index])
	}
	for _, grade := range facts.final {
		grades["level"] = append(grades["level"], reportGradeValue(doc, grade))
	}
	business, b := unambiguousCriterion(facts.parts[0].grade)
	system, s := unambiguousCriterion(facts.parts[1].grade)
	final, f := unambiguousCriterion(facts.final)
	if b && s && f && final.index != max(business.index, system.index) {
		out.Failed = append(out.Failed, "【前后不一致】定级报告最终安全保护等级为"+levelLabel(final.index)+
			"，两个分项正文等级的较高者为"+levelLabel(max(business.index, system.index)))
		out.addEvidence(reportGradeValue(doc, business).source, reportGradeValue(doc, system).source, reportGradeValue(doc, final).source)
	}
	return grades
}

// checkProtectionPart 用途 对单个明确的客体和程度查矩阵并核对正文及底纹。
// 参数 out、doc、part、table、name 为结论、原件、正文事实、矩阵表号和分项名称。
// 返回值 无。
func checkProtectionPart(out *evaluation, doc Document, part protectionNarrative, table int, name string) {
	subject, subjectOK := unambiguousCriterion(part.subjects)
	degree, degreeOK := unambiguousCriterion(part.degrees)
	grade, gradeOK := unambiguousCriterion(part.grade)
	if len(part.subjects) == 0 && degreeOK {
		subject, subjectOK = unambiguousCriterion(matchProtectionSubjects(doc.Lines[degree.line].Text, degree.line))
	}
	if !subjectOK || !degreeOK {
		out.Manual = append(out.Manual, "定级报告"+name+"的实际侵害客体或对应侵害程度需核验")
		checkMatrixSelection(out, doc, table, -1, -1, "")
		return
	}
	for _, item := range part.degrees {
		declaredSubjects := matchProtectionSubjects(doc.Lines[item.line].Text, item.line)
		if len(declaredSubjects) > 0 && (len(declaredSubjects) != 1 || declaredSubjects[0].index != subject.index) {
			out.Manual = append(out.Manual, "定级报告"+name+"的侵害程度与前述客体对应关系需核验")
			checkMatrixSelection(out, doc, table, -1, -1, "")
			return
		}
	}
	expected := protectionMatrix[subject.index][degree.index]
	basis := fmt.Sprintf("%s：%s＋%s按模板应为%s", name, protectionSubjects[subject.index],
		protectionDegrees[degree.index], levelLabel(expected))
	out.addEvidence(reportGradeValue(doc, subject).source, reportGradeValue(doc, degree).source)
	if gradeOK {
		out.addEvidence(reportGradeValue(doc, grade).source)
		switch {
		case table == 1 && grade.index > expected && grade.index >= 3:
			out.Manual = append(out.Manual, basis+"，正文写为"+levelLabel(grade.index)+"，请核验数据分级下限或其他提高等级的依据")
		case grade.index != expected:
			out.Failed = append(out.Failed, "【前后不一致】"+basis+"，正文写为"+levelLabel(grade.index))
		}
	} else {
		out.Manual = append(out.Manual, basis+"，报告的分项正文等级需核验")
	}
	checkMatrixSelection(out, doc, table, subject.index, degree.index, basis)
}

// checkMatrixSelection 用途 根据明确的单元格底纹核对选中的行列及实际固定文字。
// 参数 out、doc、table、subject、degree、basis 为结论、原件、表号、预期行列及正文推导依据。
// 返回值 无。
func checkMatrixSelection(out *evaluation, doc Document, table, subject, degree int, basis string) {
	label := []string{"表一", "表二"}[table-1]
	var rows, columns, grades []int
	for index, line := range doc.Lines {
		cell := line.Matrix
		if cell == nil || cell.Table != table || cell.Y < 0 || cell.DirectFill == "" ||
			strings.EqualFold(cell.DirectFill, "FFFFFF") {
			continue
		}
		switch {
		case cell.X == 0 && cell.Y > 0:
			rows = append(rows, index)
		case cell.Y == 0 && cell.X > 0:
			columns = append(columns, index)
		case cell.X > 0 && cell.Y > 0:
			grades = append(grades, index)
		}
	}
	for _, index := range slices.Concat(rows, columns, grades) {
		out.addEvidence(reportGradeValue(doc, levelCriterion{line: index}).source)
	}
	if len(grades) != 1 {
		if len(rows)+len(columns)+len(grades) == 0 {
			out.Manual = append(out.Manual, label+"未读取到明确的单元格底纹标记")
		} else {
			out.Manual = append(out.Manual, fmt.Sprintf("%s已读到底纹，标记客体%d处、侵害程度%d处、交叉等级%d处，请核对所选项",
				label, len(rows), len(columns), len(grades)))
		}
		return
	}
	selected := doc.Lines[grades[0]].Matrix
	x, y := selected.X, selected.Y
	if x > 3 || y > 3 {
		out.Manual = append(out.Manual, label+"已读到底纹，但等级单元格坐标无法核验")
		return
	}
	level := protectionMatrix[y-1][x-1]
	mark := fmt.Sprintf("%s底纹标为%s＋%s（X=%d，Y=%d，%s，底色 #%s）",
		label, protectionSubjects[y-1], protectionDegrees[x-1], x, y, levelLabel(level), selected.DirectFill)
	if subject >= 0 && degree >= 0 && (x != degree+1 || y != subject+1) {
		out.Failed = append(out.Failed, "【前后不一致】定级报告"+mark+"，与正文论证不一致，"+basis)
	} else {
		out.Notes = append(out.Notes, mark)
	}
	if len(rows) != 1 || len(columns) != 1 || doc.Lines[rows[0]].Matrix.Y != y || doc.Lines[columns[0]].Matrix.X != x {
		out.Manual = append(out.Manual, label+"客体或侵害程度的底纹标记缺失、重复或与交叉等级格不对应")
	}
	if levelValue(selected.ActualText) != strconv.Itoa(level) {
		out.Failed = append(out.Failed, fmt.Sprintf("%s固定等级文字与模板不一致（X=%d，Y=%d，应为%s）", label, x, y, levelLabel(level)))
	}
}

// reportGradeValue 用途 将报告内部数字值和实际原文位置转换为审核证据。
// 参数 doc、item 为定级报告与确定的字段、坐标或段落。
// 返回值 可参与等级比较并定位原件的值。
func reportGradeValue(doc Document, item levelCriterion) value {
	line := doc.Lines[item.line]
	return value{levelLabel(item.index), Evidence{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
		Location: line.Location, Quote: evidenceQuote(line.Text)}}
}

// levelLabel 用途 生成模板中的保护等级名称。
// 参数 level 为 1 至 5 的保护等级。
// 返回值 对应名称，索引越界时返回空。
func levelLabel(level int) string {
	if level < 1 || level > 5 {
		return ""
	}
	return "第" + []string{"一", "二", "三", "四", "五"}[level-1] + "级"
}
