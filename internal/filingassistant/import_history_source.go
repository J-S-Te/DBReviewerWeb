package filingassistant

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/cases"
)

// historySource 是来源选择的不可变快照，时间仅由服务端写入。
type historySource struct {
	cases.FilingImportSource
	SelectedAt time.Time `json:"selectedAt"`
}

type historyMaterialReader func(context.Context, cases.FilingImportSource) (cases.Attachment, []byte, error)

// WithHistoryMaterials 用途 将正式附件服务绑定到历史复用和当前送审件核验入口。
// 参数 records 为共用的备案与附件服务，空值表示此入口未配置。
// 返回值 保持原上传入口不变的填报服务配置项。
func WithHistoryMaterials(records *cases.Service) Option {
	return func(s *Service) {
		if records != nil {
			s.readHistoryMaterial = records.ReadFilingImportMaterial
			s.readSubmissionPair = records.ReadFilingSubmissionPair
		}
	}
}

// readImportJobRequest 用途 区分原 multipart 上传和仅携带历史材料标识的 JSON 选择。
// 参数 w 用于限制请求大小，r 为创建作业请求。
// 返回值 上传数据或待授权的历史来源，未知字段、缺失对象或非法标识返回输入错误。
func readImportJobRequest(w http.ResponseWriter, r *http.Request) (importUpload, error) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return readImportUpload(w, r)
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImportRequestPartBytes)
	body, err := readObject(w, r)
	if err != nil {
		return importUpload{}, err
	}
	if onlyKeys(body, "expectedRevision", "objectIndex", "filingId", "materialRevision", "attachmentId") != nil {
		return importUpload{}, errInvalidInput
	}
	expected, err := parseExpectedRevision(body)
	if err != nil {
		return importUpload{}, err
	}
	index, err := parseOptionalObjectIndex(body)
	if err != nil || index == nil {
		return importUpload{}, errInvalidInput
	}
	version, err := jsonInteger(body["materialRevision"])
	if err != nil || version < 0 {
		return importUpload{}, errInvalidInput
	}
	filing, _ := body["filingId"].(string)
	attachment, _ := body["attachmentId"].(string)
	if !uuidRE.MatchString(filing) || !uuidRE.MatchString(attachment) {
		return importUpload{}, errInvalidInput
	}
	return importUpload{expectedRevision: expected, objectIndex: index,
		historySource: &historySource{FilingImportSource: cases.FilingImportSource{
			FilingID: strings.ToLower(filing), MaterialRevision: version, AttachmentID: strings.ToLower(attachment),
		}}}, nil
}

// resolveHistoryMaterial 用途 在任务归属及可写性核验后从正式附件服务取得所选原件。
// 参数 ctx 为当前登录请求，upload 为尚未读取文件的历史来源选择。
// 返回值 成功时补齐受信元数据、原件和选择时间，失败返回安全错误。
func (s *Service) resolveHistoryMaterial(ctx context.Context, upload *importUpload) error {
	if s.readHistoryMaterial == nil {
		return errNotFound
	}
	item, data, err := s.readHistoryMaterial(ctx, upload.historySource.FilingImportSource)
	if err != nil {
		return historySourceError(err)
	}
	name, ok := sanitizeUploadFileName(item.FileName)
	if !ok || name != item.FileName || item.ID != upload.historySource.AttachmentID ||
		!importMaterialKinds[item.Kind] || len(data) == 0 || len(data) > maxOriginalDocumentBytes ||
		int64(len(data)) != item.Size {
		return errInvalidDocument
	}
	upload.fileDigest = sha256FileDigest(data)
	if item.Digest != "" && item.Digest != digestHex(upload.fileDigest[:]) {
		return errNotFound
	}
	upload.materialKind = item.Kind
	upload.fileName = name
	upload.original = data
	upload.historySource.SelectedAt = s.currentTime()
	return nil
}

// historySourceError 用途 将正式档案错误转为现有填报接口的稳定错误。
// 参数 err 为授权、校验或存储错误。
// 返回值 客户端可区分的安全错误，保留底层存储异常供统一处理。
func historySourceError(err error) error {
	switch {
	case errors.Is(err, cases.ErrNotFound):
		return errNotFound
	case errors.Is(err, cases.ErrFileType), errors.Is(err, cases.ErrFileSize):
		return errInvalidDocument
	default:
		return err
	}
}

// verify 用途 为历史导入重新核验已选材料，自传和存量导入无需访问正式档案。
// 参数 ctx 为业务上下文，db 为当前事务或连接池，unitID 和 ownerID 为任务归属，
// kind、name 和 digest 为已选原件的类别、名称及摘要。
// 返回值 无历史来源或校验通过时为空，否则返回稳定业务错误。
func (source *historySource) verify(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, unitID, ownerID, kind, name, digest string) error {
	if source == nil {
		return nil
	}
	return historySourceError(source.Verify(ctx, db, unitID, ownerID, kind, name, digest))
}
