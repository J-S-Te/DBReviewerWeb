package filingaudit

import (
	"slices"
	"strings"
)

type cloudCertificateExpected struct {
	fields   [3]string
	evidence []Evidence
}

// cloudCertificateObservation 仅用于当前一批图像的归并，保存原件平台序号而非实填值。
type cloudCertificateObservation struct {
	platform int
	total    int
}

var cloudCertificateListDelimiters = strings.NewReplacer(
	"，", "、", ",", "、", "；", "、", ";", "、", "\r\n", "、", "\n", "、",
)

// cloudCertificateSourceRows 用途 只取当前证明栏之前且属于同一云计算技术区的字段行。
// 参数 rows、proofLine 为本张物理表的行及证明栏标题原段落下标。
// 返回值 当前证明可用的原件行，位于其他技术区的证明不能借用其字段。
func cloudCertificateSourceRows(rows []*filingFormRow, proofLine int) []*filingFormRow {
	start, end, tech := 0, len(rows), -1
	for i, row := range rows {
		if slices.ContainsFunc(row.Cells, func(cell filingFormCell) bool {
			return cell.Line <= proofLine && proofLine < cell.End
		}) {
			end = i
			break
		}
		for index, spec := range filingBranchTechnology {
			if slices.ContainsFunc(row.Cells, func(cell filingFormCell) bool {
				matched, _, _ := branchLabel(cell.Text, spec.labels)
				return matched
			}) {
				if tech >= 0 || index != 0 {
					start = i
				}
				tech = index
				break
			}
		}
	}
	if tech > 0 {
		return nil
	}
	return rows[start:end]
}

// compareCloudFormCells 用途 在同一原件的云服务客户实填区读取可定位的平台集合。
// 参数 doc、rows 为原件和证明对应的物理表四云计算行。
// 返回值 具备唯一对应关系的平台集合，以及本云证明是否适用。
func compareCloudFormCells(doc Document, rows []*filingFormRow) ([]cloudCertificateExpected, bool) {
	roles := filingBranchCommonFields["cloud"][0]
	choice := branchSelectedOptions(branchFieldInput(doc, rows, roles.labels).text, roles.options)
	adoption := branchFieldInput(doc, rows, filingBranchTechnology[0].labels)
	if adoption.known && technologyChoice(adoption.text) == "no" ||
		slices.Contains(choice, "云服务商") && !slices.Contains(choice, "云服务客户") {
		return nil, false
	}
	fields := filingBranchRoleFields[1].fields[1:4]
	var platforms []cloudCertificateExpected
	var numbers []string
	for _, group := range cloudCertificateFieldGroups(rows, fields) {
		expected, rawNumbers := cloudCertificateFormEntries(doc, group, fields)
		if len(expected) == 0 {
			return nil, true
		}
		platforms = append(platforms, expected...)
		numbers = append(numbers, rawNumbers...)
	}
	seen := make(map[string]bool, len(platforms))
	for i := range platforms {
		item := &platforms[i]
		name := comparable(item.fields[0])
		if seen[name] || len(platforms) > 1 && slices.Contains(item.fields[:], "") {
			return nil, true
		}
		seen[name] = true
		item.evidence = cloudCertificateTextEvidence(doc, slices.Clone(item.evidence), numbers)
	}
	return platforms, true
}

// cloudCertificateFieldGroups 用途 用重复出现的实际字段标签划分连续的独立平台填写块。
// 参数 rows、fields 为同一云计算区的行及应成组出现的字段。
// 返回值 按原表顺序排列的输入块，合并槽或并列列表保留原有一组。
func cloudCertificateFieldGroups(rows []*filingFormRow, fields []filingBranchField) [][]*filingFormRow {
	var groups [][]*filingFormRow
	start, seen := 0, 0
	for index, row := range rows {
		rowFields := 0
		for i, field := range fields {
			if slices.ContainsFunc(row.Cells, func(cell filingFormCell) bool {
				matched, _, _ := branchLabel(cell.Text, field.labels)
				return matched
			}) {
				rowFields |= 1 << i
			}
		}
		if seen&rowFields != 0 {
			groups = append(groups, rows[start:index])
			start, seen = index, 0
		}
		seen |= rowFields
	}
	return append(groups, rows[start:])
}

// cloudCertificateFormEntries 用途 根据同一组原件值格解析名称、等级和编号的顺序对应关系。
// 参数 doc、rows、fields 为原件、本平台填写块和业务字段。
// 返回值 来源对应明确的条目及仅在本机遮盖证据使用的原始号码。
func cloudCertificateFormEntries(doc Document, rows []*filingFormRow,
	fields []filingBranchField,
) ([]cloudCertificateExpected, []string) {
	var values [3][]string
	var refs []Evidence
	for index, field := range fields {
		input := branchFieldInput(doc, rows, field.labels)
		if !input.known && input.target.Location == "" {
			input = filingCompositeTechnologyInput(doc, rows, field.key)
		}
		if !input.known || !branchActualValue(input.text) || len(input.evidence) == 0 {
			// 单平台可独立比对其余实填，列表仍须成组对应。
			values[index] = []string{""}
			continue
		}
		values[index] = strings.Split(cloudCertificateListDelimiters.Replace(input.text), "、")
		for _, ref := range input.evidence {
			if ref.Quote != "" && !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	return pairCloudCertificateValues(values, refs)
}

// pairCloudCertificateValues 用途 按表内顺序绑定等长的平台名称和编号，接受同一栏的共同等级。
// 参数 values、refs 为三个实际字段的文本列表与原件出处。
// 返回值 平台条目及本地遮盖用的编号。多平台缺值或列表长度有歧义时为空。
func pairCloudCertificateValues(values [3][]string, refs []Evidence) ([]cloudCertificateExpected, []string) {
	names, levels, numbers := values[0], values[1], values[2]
	if len(names) != len(numbers) || len(levels) != 1 && len(levels) != len(names) {
		return nil, nil
	}
	platforms := make([]cloudCertificateExpected, 0, len(names))
	for i, name := range names {
		levelText := levels[0]
		if len(levels) > 1 {
			levelText = levels[i]
		}
		name = strings.Trim(strings.TrimSpace(name), "_＿ ")
		level := certificateProtectionLevel(levelText)
		numbers[i] = cloudFormCertificateNumber(numbers[i])
		number := normalizedCertificateNumber(numbers[i])
		if !branchActualValue(name) {
			name = ""
		}
		if len(names) > 1 && (name == "" || level == "" || number == "") {
			return nil, nil
		}
		fields := [3]string{name, level, number}
		platforms = append(platforms, cloudCertificateExpected{fields, refs})
	}
	return platforms, numbers
}

// expectedCertificateObservation 用途 按已定位的名称或唯一编号为当前原图匹配表四对应平台。
// 参数 job、actual 为本机实填集合和图片可读的三项归一值。
// 返回值 唯一可比较平台的实填、原件证据，以及当前图归并所需的平台序号和数量。
func expectedCertificateObservation(job targetVisionJob, actual [3]string) ([3]string, []Evidence, cloudCertificateObservation) {
	if len(job.cloudExpected) == 0 {
		want := [3]string{comparable(job.expected[0]), job.expected[1], normalizedCertificateNumber(job.expected[2])}
		var assigned cloudCertificateObservation
		if !slices.Contains(want[:], "") && len(job.textEvidence) > 0 {
			assigned = cloudCertificateObservation{platform: 1, total: 1}
		}
		return want, job.textEvidence, assigned
	}
	selected := slices.IndexFunc(job.cloudExpected, func(platform cloudCertificateExpected) bool {
		return comparable(platform.fields[0]) == actual[0]
	})
	if selected < 0 {
		for i, platform := range job.cloudExpected {
			if platform.fields[2] != actual[2] {
				continue
			}
			if selected >= 0 {
				selected = -1
				break
			}
			selected = i
		}
	}
	assigned := cloudCertificateObservation{platform: selected + 1, total: len(job.cloudExpected)}
	if selected < 0 {
		var evidence []Evidence
		for _, platform := range job.cloudExpected {
			for _, ref := range platform.evidence {
				if !slices.Contains(evidence, ref) {
					evidence = append(evidence, ref)
				}
			}
		}
		return [3]string{}, evidence, assigned
	}
	platform := job.cloudExpected[selected]
	platform.fields[0] = comparable(platform.fields[0])
	return platform.fields, platform.evidence, assigned
}

// pendingCloudCertificate 用途 生成已找到原图但仍需复核具体事项的回执。
// 参数 item、message、refs 为当前图像结果、待核原因和原件证据。
// 返回值 保留原图范围并附有具体待核发现的回执。
func pendingCloudCertificate(item AuditSubcheck, message string, refs []Evidence) AuditSubcheck {
	item.Status, item.Message = "insufficient_evidence", message
	item.finding = reviewFinding{Kind: "pending", Source: "local_rules",
		Field: item.Key, CheckKey: item.Key, Text: message, Evidence: refs}
	return item
}
