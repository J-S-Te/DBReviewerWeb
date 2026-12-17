package cases

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"grade-business/internal/access"
	"grade-business/internal/filingcontract"
	"grade-business/internal/filingpolicy"
)

const (
	directoryHistoryLimit = 12
	directoryHistoryBytes = 24 << 20
	directoryHistoryTime  = 3 * time.Second
)

type filingDirectoryScope struct {
	code       string
	record     filingcontract.DirectoryAuditRecord
	history    []string
	incomplete bool
}

type directoryHistoryReader func(context.Context, string, []filingpolicy.Material, string) ([]string, bool, error)

// WithDirectoryHistory 用途 绑定与主审相同的独立审核服务读取历史对象。
// 参数 read 接收授权上下文、已批准案件、有效原件及受信代码，返回对象编号、完整性和错误。
// 返回值 无，服务启动时设置，未配置时保留历史范围缺口。
func (s *Service) WithDirectoryHistory(read directoryHistoryReader) {
	s.directoryHistory = read
}

// FilingAuditDirectory 用途 依据当前案件绑定的单位提供授权名录和有效历史，不读取本次备案表。
// 参数 ctx 为已授权的审核任务，id 为当前备案标识。
// 返回值 以受信信用代码索引的名录快照，未绑定时为空，查询失败返回错误。
func (s *Service) FilingAuditDirectory(ctx context.Context, id string) (map[string]filingcontract.DirectoryAuditRecord, error) {
	unit, err := s.FilingAuditUnit(ctx, id)
	if err != nil || unit.Code == "" || unit.DirectoryUnbound {
		return nil, err
	}
	codes := []string{unit.Code}
	scope, err := s.filingAuditDirectoryScope(ctx, id, codes)
	if err != nil || scope.code == "" {
		return nil, err
	}
	if len(scope.history) != 0 && s.directoryHistory != nil {
		numbers, complete := s.readFilingDirectoryHistory(ctx, scope)
		current, err := s.filingAuditDirectoryScope(ctx, id, codes)
		if err != nil || current.code == "" {
			return nil, err
		}
		if current.code == scope.code && slices.Equal(current.history, scope.history) {
			current.record.ApprovedObjects = numbers
			current.record.HistoryComplete = complete && !current.incomplete
		}
		scope = current
	}
	return map[string]filingcontract.DirectoryAuditRecord{scope.code: scope.record}, nil
}

const directoryValidHistory = `f.kind='filing' AND f.status='approved' AND f.discarded_at IS NULL
	AND f.cancelled_at IS NULL AND NOT f.filing_number_provisional AND btrim(f.number)<>''`

// filingAuditDirectoryScope 用途 同时以本案单位权限和受信信用代码限制名录与已批准历史的读取范围。
// 参数 ctx、id、codes 为任务授权上下文、当前案件及受信信用代码。
// 返回值 命中的当前单位和同单位有效案件版本，以及是否存在未绑定的可能历史。
func (s *Service) filingAuditDirectoryScope(ctx context.Context, id string,
	codes []string,
) (filingDirectoryScope, error) {
	var scope filingDirectoryScope
	if !validID(id) || len(codes) == 0 {
		return scope, nil
	}
	err := s.db.QueryRow(ctx, `WITH audit_unit AS (
		SELECT c.id AS filing_id,u.id,u.name,u.scope_name,u.code,u.district,u.affiliation,u.superior_department
		FROM business_cases c JOIN directory_parties u ON u.id=c.directory_unit_id
		WHERE c.id=$1 AND c.kind='filing' AND c.discarded_at IS NULL AND c.cancelled_at IS NULL
		  AND u.kind='unit' AND u.status='active' AND u.merged_into_id IS NULL AND u.code=ANY($2::text[])
		  AND ($3::text[] IS NULL OR btrim(u.district)=ANY($3::text[]))
		  AND ($4='' OR u.id=NULLIF($4,'')::uuid)
	)
	SELECT u.code,u.name,u.district,COALESCE(u.affiliation,''),COALESCE(u.superior_department,''),
		ARRAY(SELECT f.id::text||':'||f.material_revision::text FROM business_cases f
			WHERE f.id<>u.filing_id AND f.directory_unit_id=u.id AND `+directoryValidHistory+`
			ORDER BY f.id LIMIT $5),
		EXISTS(SELECT 1 FROM business_cases f WHERE f.id<>u.filing_id AND f.directory_unit_id IS NULL
			AND `+directoryValidHistory+`
			AND (f.organization_name IN (u.scope_name,u.name) OR f.directory_snapshot#>>'{unit,code}'=u.code))
	FROM audit_unit u`, id, codes, access.Districts(ctx), operatorUnitID(ctx), directoryHistoryLimit+1).
		Scan(&scope.code, &scope.record.Name, &scope.record.District,
			&scope.record.Affiliation, &scope.record.SuperiorDepartment, &scope.history, &scope.incomplete)
	if errors.Is(err, pgx.ErrNoRows) {
		return filingDirectoryScope{}, nil
	}
	return scope, err
}

// readFilingDirectoryHistory 用途 在读取限额内逐件请求独立服务核实多对象历史，不把审批件数当成对象数。
// 参数 ctx 和 scope 为任务上下文及已授权的历史快照。
// 返回值 已确认且去重的对象编号，及全部已通过历史是否核齐。
func (s *Service) readFilingDirectoryHistory(ctx context.Context, scope filingDirectoryScope) ([]string, bool) {
	ctx, cancel := context.WithTimeout(ctx, directoryHistoryTime)
	defer cancel()
	complete := len(scope.history) <= directoryHistoryLimit
	var budget int64 = directoryHistoryBytes
	var objects []string
	for _, versionedID := range scope.history[:min(len(scope.history), directoryHistoryLimit)] {
		if ctx.Err() != nil || budget <= 0 {
			complete = false
			break
		}
		attachments, eligible := s.filingDirectoryHistoryMaterials(ctx, versionedID, &budget)
		if !eligible {
			complete = false
			continue
		}
		id, _, _ := strings.Cut(versionedID, ":")
		numbers, verified, err := s.directoryHistory(ctx, id, attachments, scope.code)
		if err != nil {
			complete = false
			continue
		}
		objects = append(objects, numbers...)
		complete = complete && verified
	}
	slices.Sort(objects)
	return slices.Compact(objects), complete && len(objects) != 0
}

// filingDirectoryHistoryMaterials 用途 只选择同历史版本可确认的正式备案表来源。
// 参数 ctx、versionedID、budget 为任务上下文、带材料版本的已批准案件及剩余读取字节。
// 返回值 备案表、直传件或材料包快照，缺原件、版本漂移或超限时不可核。
func (s *Service) filingDirectoryHistoryMaterials(ctx context.Context, versionedID string,
	budget *int64,
) ([]filingpolicy.Material, bool) {
	id, revision, _ := strings.Cut(versionedID, ":")
	snapshot, err := s.FilingMaterials(ctx, id)
	if err != nil || strconv.FormatInt(snapshot.Revision, 10) != revision {
		return nil, false
	}
	var attachments []filingpolicy.Material
	for _, item := range snapshot.Attachments {
		switch item.Kind {
		case "filing_form", filingpolicy.PackageKind, filingpolicy.DirectDocumentKind:
			if item.Size <= 0 || item.Size > *budget {
				return nil, false
			}
			*budget -= item.Size
			attachments = append(attachments, filingpolicy.Material{
				ID: item.ID, Kind: item.Kind, FileName: item.FileName, Digest: item.Digest,
			})
		}
	}
	return attachments, len(attachments) != 0
}
