package cases

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"grade-business/internal/filingaudit"
	"grade-business/internal/filingpolicy"
)

const maxAuditDocuments, maxAuditInputBytes = 32, 80 << 20

// AuditDocumentReader 读取备案材料的正文和证据，并保留原件的归属与名称。
type AuditDocumentReader func(context.Context, filingaudit.Document, string, io.ReaderAt, int64) (
	filingaudit.Document, error,
)

// FilingAuditContent 优先读取主材料，并识别本批专家意见和委托书。
// 参数 ctx、id、materials 和 read 为任务上下文、备案、快照附件和实际正文读取函数。
// 返回值 可读取的材料及名录，或数据库和任务取消错误。
func (s *Service) FilingAuditContent(ctx context.Context, id string, materials []filingpolicy.Material,
	read AuditDocumentReader,
) ([]filingaudit.Document, filingaudit.Unit, error) {
	unit, err := s.FilingAuditUnit(ctx, id)
	if err != nil {
		return nil, unit, err
	}
	var result []filingaudit.Document
	var budget int64 = maxAuditInputBytes
	materials = slices.Clone(materials)
	slices.SortStableFunc(materials, func(a, b filingpolicy.Material) int {
		return auditMaterialPriority(auditMaterialKind(a.Kind, a.FileName)) -
			auditMaterialPriority(auditMaterialKind(b.Kind, b.FileName))
	})
	for _, material := range materials {
		if err := ctx.Err(); err != nil {
			return nil, unit, err
		}
		if len(result) >= maxAuditDocuments || budget <= 0 {
			break
		}
		if auditMaterialKind(material.Kind, material.FileName) == "" &&
			(material.Kind != "supporting" || !auditDocumentFormat(material.FileName)) {
			continue
		}
		item, err := s.readAttachment(ctx, filing, id, material.ID, "")
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, unit, err
		}
		docs := s.readAuditAttachment(ctx, item, &budget, maxAuditDocuments-len(result), read)
		result = append(result, docs...)
	}
	return result, unit, ctx.Err()
}

// FilingAuditUnit 用途 读取备案当前绑定的审核用单位名录。
// 参数 ctx 控制查询，id 为备案标识。
// 返回值 审核输入中的单位名称、信用代码、行政区划及查询错误。
func (s *Service) FilingAuditUnit(ctx context.Context, id string) (filingaudit.Unit, error) {
	var unit filingaudit.Unit
	err := s.db.QueryRow(ctx, `SELECT COALESCE(u.name,''),COALESCE(u.code,''),COALESCE(u.district,'')
		FROM business_cases c LEFT JOIN directory_parties u ON u.id=c.directory_unit_id AND u.kind='unit'
		WHERE c.id=$1 AND c.kind='filing' AND c.discarded_at IS NULL`, id).
		Scan(&unit.Name, &unit.Code, &unit.District)
	return unit, err
}

// readAuditAttachment 按实际存储标识读取单件或以原 ZIP 附件为证据读取成员。
// 参数 ctx、item、budget、remaining、read 为上下文、附件及本任务的字节、件数和正文读法。
// 返回值 带归档内来源的可读取文档。
func (s *Service) readAuditAttachment(ctx context.Context, item attachmentRow,
	budget *int64, remaining int, read AuditDocumentReader,
) []filingaudit.Document {
	doc := filingaudit.Document{AttachmentID: item.ID, FileName: item.FileName,
		Kind: auditMaterialKind(item.Kind, item.FileName)}
	file, err := openAttachment(s.attachmentDir, item.fileKey)
	if err != nil {
		if filingaudit.IsSupplementalMaterial(doc.Kind) {
			return []filingaudit.Document{doc}
		}
		return nil
	}
	defer file.Close()
	if item.Kind == "filing_package" && strings.EqualFold(path.Ext(item.FileName), ".zip") {
		return auditPackageContent(ctx, file, item.Attachment, budget, remaining, read)
	}
	if item.Size <= 0 || item.Size > *budget {
		if filingaudit.IsSupplementalMaterial(doc.Kind) {
			return []filingaudit.Document{doc}
		}
		return nil
	}
	*budget -= item.Size
	parsed, err := read(ctx, doc, item.FileName, file, item.Size)
	if err != nil && !filingaudit.IsSupplementalMaterial(doc.Kind) {
		return nil
	}
	if doc.Kind == "" {
		parsed.Kind = supplementalHeadingKind(parsed.Lines)
	}
	if parsed.Kind == "" {
		return nil
	}
	return []filingaudit.Document{parsed}
}

// auditPackageContent 复用安全归档规则读取实际备案包成员。
// 参数 ctx、file、item、budget、remaining、read 为任务、归档、元信息、边界及正文读法。
// 返回值 保留外层附件标识及成员名的正文集合。
func auditPackageContent(ctx context.Context, file *os.File, item Attachment,
	budget *int64, remaining int, read AuditDocumentReader,
) []filingaudit.Document {
	archive, err := zip.NewReader(file, item.Size)
	if err != nil {
		return nil
	}
	members, err := filingPackageMembers(archive, maxPackageSize)
	if err != nil {
		return nil
	}
	required, err := requiredFilingPackageFiles(members)
	if err != nil {
		return nil
	}
	var result []filingaudit.Document
	ordered := []*zip.File{required[filingPackageForm], required[filingPackageReport]}
	for _, member := range members {
		if filingaudit.IsSupplementalMaterial(auditMaterialKind("", member.Name)) {
			ordered = append(ordered, member)
		}
	}
	for _, member := range members {
		if auditMaterialKind("", member.Name) == "" && auditDocumentFormat(member.Name) &&
			!filingPackageMetadata(member.Name) {
			ordered = append(ordered, member)
		}
	}
	for _, member := range ordered {
		if ctx.Err() != nil || len(result) >= remaining {
			break
		}
		if doc := readAuditMember(ctx, member, item, budget, read); doc.Kind != "" {
			result = append(result, doc)
		}
	}
	return result
}

// readAuditMember 限量读取可解析的单个归档成员。
// 参数 ctx、member、item、budget、read 为任务、成员、外层附件、余量与正文读法。
// 返回值 保留材料标识和可读取内容的文档，无法解析时仅返回标识。
func readAuditMember(ctx context.Context, member *zip.File, item Attachment, budget *int64,
	read AuditDocumentReader,
) filingaudit.Document {
	doc := filingaudit.Document{AttachmentID: item.ID, FileName: item.FileName + " / " + member.Name,
		Kind: auditMaterialKind("", member.Name)}
	if !auditDocumentFormat(member.Name) {
		return doc
	}
	size := member.UncompressedSize64
	if size == 0 || size > maxDocumentSize || size > uint64(*budget) {
		return doc
	}
	*budget -= int64(size)
	var content bytes.Buffer
	if err := readFilingPackageMember(member, &content); err != nil {
		return doc
	}
	parsed, err := read(ctx, doc, member.Name, bytes.NewReader(content.Bytes()), int64(content.Len()))
	if err == nil {
		doc = parsed
		if doc.Kind == "" {
			doc.Kind = supplementalHeadingKind(doc.Lines)
		}
	}
	return doc
}

// auditMaterialKind 依据已登记类别和常见正式材料名称组织同类证据。
// 参数 kind、name 为保存的材料类别和用于显示的原件名。
// 返回值 预审使用的材料类别。
func auditMaterialKind(kind, name string) string {
	switch kind {
	case "filing_form", "classification_report", "filing_package":
		return kind
	}
	switch filingPackageCategory(name) {
	case filingPackageForm:
		return "filing_form"
	case filingPackageReport:
		return "classification_report"
	}
	if filingPackageMetadata(name) {
		return ""
	}
	stem := strings.TrimSuffix(path.Base(name), path.Ext(name))
	return supplementalKind(stem)
}

var supplementalTitleSuffix = regexp.MustCompile(`(?i)(?:\s*[（(][0-9]+[）)]|[_ .-]*(?:修订|签章|扫描|正式|盖章|签字)(?:版|件)?)$`)

// supplementalKind 按实际标题或有辨识度的文件名识别两个辅助材料类别。
// 参数 title 为单独标题或不含扩展名的文件名。
// 返回值 识别出的辅助材料类别，普通说明返回空。
func supplementalKind(title string) string {
	title = strings.TrimSpace(title)
	for {
		trimmed := supplementalTitleSuffix.ReplaceAllString(title, "")
		if trimmed == title {
			break
		}
		title = trimmed
	}
	switch {
	case strings.HasSuffix(title, "专家意见书"), strings.HasSuffix(title, "专家意见表"),
		strings.HasSuffix(title, "专家评审意见"), strings.HasSuffix(title, "专家评审意见书"),
		strings.HasSuffix(title, "专家评审意见表"), title == "专家意见",
		strings.EqualFold(title, filingaudit.ExpertOpinion):
		return filingaudit.ExpertOpinion
	case strings.HasSuffix(title, "委托书"), strings.HasSuffix(title, "委托授权书"),
		strings.EqualFold(title, filingaudit.AuthorizationLetter):
		return filingaudit.AuthorizationLetter
	}
	return ""
}

// supplementalHeadingKind 检查材料开头的独立标题，允许通用文件名的附件进入预审。
// 参数 lines 为在本地解析出的实际正文。
// 返回值 识别出的辅助材料类别，未读到明确标题时为空。
func supplementalHeadingKind(lines []filingaudit.Line) string {
	checked := 0
	for _, line := range lines {
		title := strings.TrimSpace(line.Text)
		if title == "" {
			continue
		}
		if !strings.ContainsAny(title, "。；：:、") && len([]rune(title)) <= 72 {
			if kind := supplementalKind(title); kind != "" {
				return kind
			}
		}
		checked++
		if checked == 8 {
			break
		}
	}
	return ""
}

// auditDocumentFormat 确认附件能使用既有有界正文解析器。
// 参数 name 为备案附件或归档成员文件名。
// 返回值 支持本地提取正文时为真。
func auditDocumentFormat(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".doc", ".docx", ".pdf", ".xlsx":
		return true
	}
	return false
}

// auditMaterialPriority 保证直接上传的主材料早于辅助材料使用解析限额。
// 参数 kind 为已识别的材料类别。
// 返回值 越小越先读取。
func auditMaterialPriority(kind string) int {
	switch kind {
	case "filing_form", "classification_report", "filing_package":
		return 0
	case filingaudit.ExpertOpinion, filingaudit.AuthorizationLetter:
		return 1
	}
	return 2
}
