// Package benchmarksample 从两份本地材料和结构化人工复核结果生成离线回归样本。
package benchmarksample

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Document 只使用原件名中的格式后缀，正文数据仅在本地转换时读取。
type Document struct {
	Name string
	Data []byte
}

// Assertion 仅接受已确认的机器规则和检查点，不接收人员、原件标识或自由文本。
type Assertion struct {
	Kind          string
	RuleID        string
	CheckKey      string
	Severity      string
	RequiresModel bool
	Quality       bool
}

// Sample 保存重建的双件或单份直传件及其 expected.json，不含原件。
type Sample struct {
	Direct   []byte
	Form     []byte
	Report   []byte
	Expected []byte
}

// Build 用途 将单条人工复核结果及对应两件材料转为脱敏回归样本。
// 参数 ctx 约束本地转换，form 和 report 为冻结版本原件，assertion 为结构化复核结论。
// 返回值 完整样本，或不含原件信息的错误。任一环节失败不产生部分样本。
func Build(ctx context.Context, form, report Document, assertion Assertion) (Sample, error) {
	if err := ctx.Err(); err != nil {
		return Sample{}, err
	}
	expected, err := expectedJSON(assertion)
	if err != nil {
		return Sample{}, err
	}
	formBody, err := readDocument(ctx, form)
	if err != nil {
		return Sample{}, fmt.Errorf("备案表：%w", err)
	}
	reportBody, err := readDocument(ctx, report)
	if err != nil {
		return Sample{}, fmt.Errorf("定级报告：%w", err)
	}

	names := make(aliases)
	names.bindFields(formBody)
	names.bindFields(reportBody)
	mask := names.replacements()
	cleanForm, err := names.clean(ctx, formBody, mask)
	if err != nil {
		return Sample{}, fmt.Errorf("备案表：%w", err)
	}
	cleanReport, err := names.clean(ctx, reportBody, mask)
	if err != nil {
		return Sample{}, fmt.Errorf("定级报告：%w", err)
	}
	return Sample{Form: cleanForm, Report: cleanReport, Expected: expected}, nil
}

// BuildDirect 用途 按直传方式脱敏单件材料，保留原有顺序，逻辑拆分由评测器复用审核服务的解析器。
// 参数 ctx 限制转换时间，doc 为冻结的原件，assertion 为已确认的纠偏方向。
// 返回值 单件样本或脱敏及断言错误。
func BuildDirect(ctx context.Context, doc Document, assertion Assertion) (Sample, error) {
	expected, err := expectedJSON(assertion)
	if err != nil {
		return Sample{}, err
	}
	body, err := readDocument(ctx, doc)
	if err != nil {
		return Sample{}, err
	}
	names := make(aliases)
	names.bindFields(body)
	clean, err := names.clean(ctx, body, names.replacements())
	if err != nil {
		return Sample{}, err
	}
	return Sample{Direct: clean, Expected: expected}, nil
}

// safeDocuments 用途 拒绝混合两种输入形式及缺件，并复验每份待导出的文档。
// 参数 无，接收者为数据库样本。
// 返回值 样本输入模式唯一且所有文档通过校验时返回真。
func (s Sample) safeDocuments() bool {
	if s.Direct != nil {
		return s.Form == nil && s.Report == nil && safeWord(s.Direct)
	}
	return safeWord(s.Form) && safeWord(s.Report)
}

// WriteZIP 用途 将多个已脱敏样本写入互相独立的 benchmark 目录。
// 参数 w 为 ZIP 输出，samples 为 Build 生成的完整样本列表。
// 返回值 样本缺失或归档写入错误，成功返回空。
func WriteZIP(w io.Writer, samples []Sample) error {
	if len(samples) == 0 {
		return errors.New("没有可导出的样本")
	}
	for _, sample := range samples {
		if !safeExpected(sample.Expected) || !sample.safeDocuments() {
			return errors.New("样本不完整或未通过脱敏复验")
		}
	}
	writer := zip.NewWriter(w)
	for i, sample := range samples {
		dir := fmt.Sprintf("case_%04d/", i+1)
		docs := []member{{"备案表.docx", sample.Form}, {"定级报告.docx", sample.Report}}
		if sample.Direct != nil {
			docs = []member{{"直传材料.docx", sample.Direct}}
		}
		if err := writeFiles(writer, dir, append(docs, member{"expected.json", sample.Expected})); err != nil {
			return err
		}
	}
	return writer.Close()
}

// clean 用途 在本案内替换非模板文字并舍弃所有其他原件内容。
// 参数 ctx 控制任务取消和运行期限，body 为材料正文，mask 用于识别两份材料中的实填值。
// 返回值 新建 DOCX 文件内容或解析、脱敏、写出错误。
func (a aliases) clean(ctx context.Context, body content, mask *strings.Replacer) ([]byte, error) {
	for i, raw := range body.paragraphs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body.paragraphs[i] = a.line(raw, mask)
	}
	return render(ctx, body)
}

type member struct {
	name string
	data []byte
}

// writeFiles 用途 按固定顺序写入应用定义的文件，不接受原件路径。
// 参数 writer 为当前归档，dir 为生成的固定目录，files 为成员清单。
// 返回值 归档创建或写入错误。
func writeFiles(writer *zip.Writer, dir string, files []member) error {
	for _, file := range files {
		entry, err := writer.Create(dir + file.name)
		if err != nil {
			return err
		}
		if _, err := entry.Write(file.data); err != nil {
			return err
		}
	}
	return nil
}

// safeExpected 用途 再次校验存储快照的语义及规范编码，拒绝附加字段或自由文本。
// 参数 data 为该样本的预期断言 JSON。
// 返回值 仅有一条安全且方向正确的标注时为真。
func safeExpected(data []byte) bool {
	var labels expectation
	if len(data) > 4096 || json.Unmarshal(data, &labels) != nil || labels.MustHit == nil {
		return false
	}
	switch {
	case len(labels.MustHit) == 1 && len(labels.MustNotHit) == 0:
		if item := labels.MustHit[0]; !item.valid() || item.ID != "ai_false_negative" {
			return false
		}
	case len(labels.MustHit) == 0 && len(labels.MustNotHit) == 1:
		if item := labels.MustNotHit[0]; !item.valid() || item.ID != "ai_false_positive" {
			return false
		}
	default:
		return false
	}
	canonical, err := json.Marshal(labels)
	return err == nil && bytes.Equal(data, canonical)
}

// safeWord 用途 复验落库快照只含白名单与代称，防止误将原件、隐藏成员或元数据打包。
// 参数 data 为待导出的已脱敏 DOCX 快照。
// 返回值 正文可公开且能按相同规则完整重建时为真。
func safeWord(data []byte) bool {
	ctx := context.Background()
	doc, err := readDocument(ctx, Document{Name: "sample.docx", Data: data})
	if err != nil {
		return false
	}
	for _, text := range doc.paragraphs {
		for _, fragment := range generatedAlias.Split(text, -1) {
			if templateParts.ReplaceAllString(fragment, "") != "" {
				return false
			}
		}
	}
	rebuilt, err := render(ctx, doc)
	return err == nil && bytes.Equal(data, rebuilt)
}
