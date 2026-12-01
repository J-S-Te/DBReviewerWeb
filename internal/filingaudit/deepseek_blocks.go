package filingaudit

import (
	"context"
	"fmt"
	"strings"
)

const reviewTextBytes = 24 << 10
const reviewSourceLimit = 480
const reviewLineRunes = 1000

type reviewBlock struct {
	Number int    `json:"number"`
	Total  int    `json:"total"`
	First  string `json:"first"`
	Last   string `json:"last"`
}

// documentBlocks 用途 生成足以覆盖原件文本的有界窗口，避免丢弃长段落尾部。
// 参数 doc 为已解析的原件。
// 返回值 按原文顺序排列的窗口，以及是否拆过单个段落。
func documentBlocks(doc Document) ([][]Line, bool) {
	var lines []Line
	var split bool
	for _, line := range doc.Lines {
		text := strings.Join(strings.Fields(maskPersonalData(line.Text)), " ")
		if text == "" || doc.Kind != report && !filled(text) {
			continue
		}
		runes := []rune(text)
		split = split || len(runes) > reviewLineRunes
		for len(runes) != 0 {
			end := min(len(runes), reviewLineRunes)
			lines = append(lines, Line{Location: line.Location, Text: string(runes[:end])})
			runes = runes[end:]
		}
	}
	headers := firstTableRows(lines)
	var blocks [][]Line
	for start := 0; start < len(lines); {
		var header []Line
		if start > 0 && tableName(lines[start].Location) == tableName(lines[start-1].Location) {
			header = headers[tableName(lines[start].Location)]
		}
		end := reviewBlockEnd(lines, start, header)
		block := lines[start:end]
		if len(header) != 0 {
			block = append(append([]Line(nil), header...), block...)
		}
		blocks = append(blocks, block)
		previous := start
		start = end
		if end < len(lines) && end-previous > 2 && tableName(lines[end-1].Location) == "" &&
			sectionName(lines[end-1].Location) == sectionName(lines[end].Location) {
			start--
		}
	}
	if len(blocks) == 0 {
		blocks = append(blocks, nil)
	}
	return blocks, split
}

// reviewBlockEnd 用途 按原件位置尽量保留成组的表格行，并为摘录保留尾部预算。
// 参数 lines 为已脱敏并拆分的正文，start 为窗口首条位置，header 为可复用表首行。
// 返回值 当前窗口结束位置，不包含该位置的正文。
func reviewBlockEnd(lines []Line, start int, header []Line) int {
	end, used := start, 0
	for _, line := range header {
		used += len(line.Text)
	}
	section := sectionName(lines[start].Location)
	for end < len(lines) && sectionName(lines[end].Location) == section {
		groupEnd, groupBytes := tableGroupEnd(lines, end)
		if groupBytes > reviewTextBytes-120 || groupEnd-end > reviewSourceLimit {
			groupEnd, groupBytes = rowGroupEnd(lines, end)
		}
		if groupBytes+used > reviewTextBytes-120 && end == start || groupEnd-start+len(header) > reviewSourceLimit && end == start {
			groupEnd, groupBytes = end+1, len(lines[end].Text)
		}
		if used+groupBytes > reviewTextBytes-120 || groupEnd-start+len(header) > reviewSourceLimit {
			break
		}
		used += groupBytes
		end = groupEnd
	}
	return end
}

// firstTableRows 用途 提取可在后续窗口中补充上下文的表格首行。
// 参数 lines 为已拆分的原件正文。
// 返回值 表格位置到有界首行内容的映射。
func firstTableRows(lines []Line) map[string][]Line {
	headers := make(map[string][]Line)
	for i, line := range lines {
		table := tableName(line.Location)
		if _, seen := headers[table]; table == "" || seen {
			continue
		}
		end, bytes := rowGroupEnd(lines, i)
		headers[table] = nil
		if bytes <= reviewTextBytes/10 && end-i <= reviewSourceLimit/10 {
			headers[table] = lines[i:end]
		}
	}
	return headers
}

// rowGroupEnd 用途 保留表格同一行的连续单元格。
// 参数 lines、start 为原文及当前行的开始位置。
// 返回值 行结束位置及其字节数。
func rowGroupEnd(lines []Line, start int) (int, int) {
	row, _, grouped := strings.Cut(lines[start].Location, " · 列 ")
	end, size := start+1, len(lines[start].Text)
	for grouped && end < len(lines) && strings.HasPrefix(lines[end].Location, row+" · 列 ") {
		size += len(lines[end].Text)
		end++
	}
	return end, size
}

// tableName 用途 从结构化原件位置取出表格身份。
// 参数 location 为章节内段落或表格位置。
// 返回值 表格定位前缀，普通段落为空。
func tableName(location string) string {
	name, _, ok := strings.Cut(location, " · 行 ")
	if ok {
		return name
	}
	return ""
}

// sectionName 用途 提取 Word 标题路径，使窗口优先按章节组织。
// 参数 location 为带有真实原件位置的定位。
// 返回值 标题路径，未识别标题时为空。
func sectionName(location string) string {
	if before, _, ok := strings.Cut(location, " · 表 "); ok {
		return before
	}
	if before, _, ok := strings.Cut(location, " · 第 "); ok && !strings.HasPrefix(before, "表 ") {
		return before
	}
	return ""
}

// tableGroupEnd 用途 找到同一表格的连续片段，普通段落单独作为一组。
// 参数 lines 为正文片段，start 为分组起点。
// 返回值 分组结束位置和正文总字节数。
func tableGroupEnd(lines []Line, start int) (int, int) {
	table := tableName(lines[start].Location)
	end, size := start+1, len(lines[start].Text)
	for table != "" && end < len(lines) && strings.HasPrefix(lines[end].Location, table+" · 行 ") {
		size += len(lines[end].Text)
		end++
	}
	return end, size
}

// reviewMaterial 用途 按窗口核验一份材料并保留可恢复的逐块检查点。
// 参数 ctx、doc、unit 为任务、原件及名录，coverage 记录未完成范围，store、docKey 为检查点及指纹。
// 返回值 已核验结果、各窗口的行业值、模型错误和独立的存储错误。
func (d *DeepSeek) reviewMaterial(ctx context.Context, doc Document, unit Unit, coverage *Coverage,
	store ReviewCheckpoints, docKey string,
) ([]Result, []string, error, error) {
	blocks, split := documentBlocks(doc)
	var profile string
	if len(blocks) > 1 && store != nil {
		var err error
		profile, err = d.checkpointProfile(unit)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	var checks []Result
	var industries []string
	var failure error
	var sentSources []preparedSource
	for i, lines := range blocks {
		part := Document{AttachmentID: doc.AttachmentID, FileName: doc.FileName, Kind: doc.Kind, Lines: lines}
		if i == 0 {
			part.Images = doc.Images
		} else {
			for _, picture := range doc.Images {
				if picture.CertificateTechnology != "" {
					part.Images = append(part.Images, Image{Location: picture.Location,
						CertificateTechnology: picture.CertificateTechnology, CertificateSlot: picture.CertificateSlot})
				}
			}
		}
		sources, truncated := prepareAISources(part, d.UsesImages())
		if i == 0 {
			sentSources = sources
		}
		meta := describeBlock(lines, i, len(blocks))
		if len(sources) == 0 {
			reason := doc.UnreadableReason
			if reason == "" {
				reason = "材料没有可送审的原文或图像"
			}
			coverage.Add(doc, blockLocation(meta), reason)
			failure = ErrNoEvidence
			continue
		}
		key := docKey
		if profile != "" {
			var err error
			key, err = fingerprint("document-block", profile, part, meta)
			if err != nil {
				return nil, nil, nil, err
			}
		}
		found, err, storeErr := d.reviewWithCheckpoint(ctx, sources, doc.Kind,
			truncated || split || len(blocks) > 1, meta, unit, store, key)
		if len(checks) == 0 {
			checks = found.Checks
		} else if len(found.Checks) != 0 {
			checks = mergeChecks(checks, found.Checks, true)
		}
		if found.IndustryType != "" {
			industries = append(industries, found.IndustryType)
		}
		if storeErr != nil {
			coverage.Add(doc, blockLocation(meta), "分块结果尚未完成保存或核验")
			return checks, industries, nil, storeErr
		}
		if err != nil || truncated {
			coverage.Add(doc, blockLocation(meta), "该范围未完成模型核验")
		}
		if err != nil {
			failure = err
		}
		if ctx.Err() != nil {
			if len(blocks) > i+1 {
				coverage.Add(doc, blockLocation(describeBlock(blocks[i+1], i+1, len(blocks))), "其余范围尚未送审")
			}
			return checks, industries, ctx.Err(), nil
		}
	}
	if len(sentSources) != 0 {
		recordDocumentCoverage(coverage, doc, sentSources)
	}
	return checks, industries, failure, nil
}

// describeBlock 用途 将完整位置和批内序号提供给模型与失败记录。
// 参数 lines 为窗口正文，index 为零起点的位置，total 为原件窗口数。
// 返回值 带首尾原件位置的窗口信息。
func describeBlock(lines []Line, index, total int) reviewBlock {
	meta := reviewBlock{Number: index + 1, Total: total}
	if len(lines) != 0 {
		meta.First, meta.Last = lines[0].Location, lines[len(lines)-1].Location
	}
	return meta
}

// blockLocation 用途 生成用于人工核实的原件窗口范围。
// 参数 block 为窗口元数据。
// 返回值 范围或窗口序号。
func blockLocation(block reviewBlock) string {
	if block.First == "" {
		return fmt.Sprintf("第 %d 部分", block.Number)
	}
	if block.First == block.Last {
		return block.First
	}
	return block.First + " 至 " + block.Last
}
