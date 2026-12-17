package cases

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"

	"grade-business/internal/filingcontract"
	"grade-business/internal/filingpolicy"
)

// OpenReviewAttachment 用途 在备案归属与有效版本校验通过后打开送审原件。
// 参数 ctx 为授权任务，filingID 为所属备案，m 为任务冻结的附件身份、类别、名称及上传摘要。
// 返回值 由调用方关闭的只读流，权限不足、附件已替换或文件不完整时返回错误。
func (s *Service) OpenReviewAttachment(ctx context.Context, filingID string, m filingpolicy.Material) (io.ReadCloser, error) {
	item, err := s.readAttachment(ctx, filing, filingID, m.ID, "")
	if err != nil {
		return nil, err
	}
	if item.ID != m.ID || item.Kind != m.Kind || item.FileName != m.FileName || item.Digest != m.Digest {
		return nil, ErrNotFound
	}
	return openReviewFile(s.attachmentDir, item)
}

// openReviewFile 用途 校验实际文件与已登记元数据，兼容未登记摘要的旧附件。
// 参数 directory 为受控存储目录，item 为完成归属校验的附件记录。
// 返回值 从首字节开始的原件流或文件、大小、摘要错误。
func openReviewFile(directory string, item attachmentRow) (io.ReadCloser, error) {
	limit := int64(maxDocumentSize)
	if item.Kind == filingpolicy.PackageKind {
		limit = maxPackageSize
	}
	if item.Size <= 0 || item.Size > limit {
		return nil, ErrFileSize
	}
	file, err := openAttachment(directory, item.fileKey)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != item.Size {
		file.Close()
		return nil, ErrNotFound
	}
	if item.Digest != "" {
		digest, err := attachmentDigest(file, item.Size)
		if err != nil || digest != item.Digest {
			file.Close()
			return nil, ErrNotFound
		}
	}
	return file, nil
}

// FilingAuditUnit 用途 读取备案当前绑定的审核用单位名录。
// 参数 ctx 控制查询，id 为备案标识。
// 返回值 审核输入中的单位名称、信用代码、行政区划、受信字段指纹及查询错误。
func (s *Service) FilingAuditUnit(ctx context.Context, id string) (filingcontract.Unit, error) {
	var unit filingcontract.Unit
	var affiliation, department string
	err := s.db.QueryRow(ctx, `SELECT COALESCE(NULLIF(u.name,''), NULLIF(c.directory_snapshot#>>'{unit,name}',''),
			NULLIF(c.organization_name,''),''),
		COALESCE(NULLIF(u.code,''), c.directory_snapshot#>>'{unit,code}',''),
		COALESCE(u.district,''), u.id IS NULL AND COALESCE(c.directory_snapshot#>>'{unit,id}','')='',
		COALESCE(u.affiliation,''),COALESCE(u.superior_department,'')
		FROM business_cases c LEFT JOIN directory_parties u ON u.id=c.directory_unit_id AND u.kind='unit'
		WHERE c.id=$1 AND c.kind='filing' AND c.discarded_at IS NULL`, id).
		Scan(&unit.Name, &unit.Code, &unit.District, &unit.DirectoryUnbound, &affiliation, &department)
	if err == nil && (affiliation != "" || department != "") {
		digest := sha256.Sum256([]byte(affiliation + "\x00" + department))
		unit.DirectoryAuthorityFingerprint = hex.EncodeToString(digest[:])
	}
	return unit, err
}
