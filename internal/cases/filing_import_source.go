package cases

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/access"
	"grade-business/internal/filingpolicy"
)

// FilingImportSource 唯一定位运营者主动选择的正式材料，不接收文件名、类别或存储路径。
type FilingImportSource struct {
	FilingID         string `json:"filingId"`
	MaterialRevision int64  `json:"materialRevision"`
	AttachmentID     string `json:"attachmentId"`
}

// operatorFilingAttachments 用途 在运营者附件目录中同时返回本次查询的材料快照版本。
// 参数 w 为响应，r 提供已鉴权的运营单位与备案标识。
// 返回值 无，其他角色及报告附件接口沿用原有响应。
func (h endpoint) operatorFilingAttachments(w http.ResponseWriter, r *http.Request) {
	snapshot, err := h.service.materials(r.Context(), h.kind, r.PathValue("id"))
	respond(w, http.StatusOK, struct {
		MaterialSnapshot
		MaterialRevision int64 `json:"materialRevision"`
	}{snapshot, snapshot.Revision}, err)
}

// currentMaterial 用途 核对正式材料、有效归属及当前账号，事务内持有共享锁防止校验后被替换。
// 参数 ctx 为请求或作业上下文，db 为连接池或事务，unitID、ownerID 来自受信任务。
// 返回值 当前有效附件的公开信息及登记摘要，已失效和越权均返回 ErrNotFound。
func (source FilingImportSource) currentMaterial(ctx context.Context, db historyImportQuerier,
	unitID, ownerID string,
) (Attachment, error) {
	// 未登记有效期的旧件没有额外期限。已登记件只使用台账视图的最新状态。
	query := `SELECT a.id::text,a.kind,a.file_name,a.size_bytes,COALESCE(a.upload_digest,'')
		FROM business_cases c JOIN case_attachments a ON a.case_id=c.id
		JOIN directory_parties u ON u.id=c.directory_unit_id AND u.kind='unit'
		JOIN access_accounts owner ON owner.subject_id=u.id AND owner.role_code='ROLE_OPERATOR'
		WHERE c.id=$1 AND c.kind='filing' AND c.material_revision=$2 AND a.id=$3
		  AND c.status='approved' AND c.discarded_at IS NULL AND c.cancelled_at IS NULL
		  AND a.superseded_at IS NULL AND a.merge_history_scope IS NULL
		  AND u.id=$4 AND u.status='active' AND u.merged_into_id IS NULL
		  AND c.organization_name COLLATE "C"=u.scope_name COLLATE "C"
		  AND COALESCE((
		      SELECT status.date_status FROM material_expiry_records expiry
		      JOIN material_expiry_status status ON status.id=expiry.id
		      WHERE expiry.source_attachment_id=a.id
		      ORDER BY expiry.sequence DESC LIMIT 1
		  ),'valid') IN ('valid','due')
		  AND NOT EXISTS (
		      SELECT 1 FROM filing_applications request
		      WHERE request.filing_id=c.id AND request.application_type='change'
		        AND request.status='approved' AND request.applied_at>=a.uploaded_at
		        AND request.before_values->>'organizationName' IS DISTINCT FROM
		            request.after_values->>'organizationName'
		  )
		  AND owner.id=$5 AND owner.enabled AND NOT owner.must_change_password
		  AND (owner.valid_until IS NULL OR owner.valid_until>statement_timestamp())`
	args := []any{source.FilingID, source.MaterialRevision, source.AttachmentID, unitID, ownerID}
	// 已入队作业不保存浏览器会话。浏览器读写还须符合本次会话的单位名称及辖区。
	if actor, ok := access.Current(ctx); ok {
		if actor.Role != access.Operator || actor.SubjectID != unitID || actor.ID != ownerID {
			return Attachment{}, ErrNotFound
		}
		query += ` AND c.organization_name=$6 AND ` + access.FilingDistrictScope("c.id", "$7", false)
		args = append(args, actor.Subject, access.Districts(ctx))
	}
	var item Attachment
	err := db.QueryRow(ctx, query+` FOR SHARE OF c,a,u,owner`, args...).
		Scan(&item.ID, &item.Kind, &item.FileName, &item.Size, &item.Digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return Attachment{}, ErrNotFound
	}
	return item, err
}

// Verify 用途 在归档、取证或采纳时按任务归属重验正式材料及已冻结的文件身份。
// 参数 ctx 传递当前请求或作业，db 为查询连接或事务，unitID 和 ownerID 为任务归属，
// kind、name、digest 为已保存的附件类别、文件名和实际摘要。
// 返回值 一致时为空，来源已失效时返回 ErrNotFound，数据库故障原样返回。
func (source FilingImportSource) Verify(ctx context.Context, db historyImportQuerier, unitID, ownerID,
	kind, name, digest string,
) error {
	item, err := source.currentMaterial(ctx, db, unitID, ownerID)
	if err != nil {
		return err
	}
	if item.Kind != kind || item.FileName != name || (item.Digest != "" && item.Digest != digest) {
		return ErrNotFound
	}
	return nil
}

// ReadFilingImportMaterial 用途 按当前会话读取已批准备案的指定 DOCX，原件路径仅在正式附件服务内使用。
// 参数 ctx 携带已认证的运营者，source 为选定备案、材料版本及附件标识。
// 返回值 正式附件元数据与原始字节，或无权、来源失效、文档无效及读取错误。
func (s *Service) ReadFilingImportMaterial(ctx context.Context, source FilingImportSource) (Attachment, []byte, error) {
	actor, ok := access.Current(ctx)
	if !ok || actor.Role != access.Operator || actor.Subject == "" || !validID(actor.SubjectID) {
		return Attachment{}, nil, ErrNotFound
	}
	item, err := source.currentMaterial(ctx, s.db, actor.SubjectID, actor.ID)
	if err != nil {
		return Attachment{}, nil, err
	}
	ext, err := attachmentExtension(item.FileName)
	if err != nil || ext != ".docx" || !slices.Contains(filingpolicy.InitialKinds(), item.Kind) {
		return Attachment{}, nil, ErrFileType
	}
	scoped := context.WithValue(ctx, operatorFilingScopeKey{}, actor.Subject)
	file, err := s.OpenReviewAttachment(scoped, source.FilingID, filingpolicy.Material{
		ID: item.ID, Kind: item.Kind, FileName: item.FileName, Digest: item.Digest,
	})
	if errors.Is(err, fs.ErrNotExist) {
		return Attachment{}, nil, ErrNotFound
	}
	if err != nil {
		return Attachment{}, nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxDocumentSize+1))
	if err != nil {
		return Attachment{}, nil, err
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if int64(len(data)) != item.Size || len(data) > maxDocumentSize || err != nil ||
		len(reader.File) > 2000 || checkArchiveEntries(reader.File, ext) != nil {
		return Attachment{}, nil, ErrFileType
	}
	return item, data, nil
}
