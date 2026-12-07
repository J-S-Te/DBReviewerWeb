package precheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingaudit"
	"grade-business/internal/jobqueue"
	"grade-business/internal/privacy"
)

const preparedContentProtocol = "filing-prepared-content-v3"
const preparedContentDomain = "filing-audit-prepared-content"
const maxPreparedContentBytes = 64 << 20

var errPreparedContentNotReady = errors.New("本版备案材料尚无可用的预提取特征")

const eligiblePreparedFilingsSQL = " AND (pending.visual_recheck IS NOT NULL OR EXISTS (" +
	"SELECT 1 FROM filing_audit_preparations p WHERE p.filing_id=pending.filing_id " +
	"AND p.revision=pending.revision AND p.check_profile=pending.check_profile " +
	"AND p.materials=pending.materials AND p.protocol=$1 AND p.prepared_at IS NOT NULL))"

const claimPreparationSQL = `
WITH candidate AS (
    SELECT j.filing_id,j.revision,j.check_profile,j.materials
    FROM filing_prechecks j
    JOIN business_cases c ON c.id=j.filing_id AND c.material_revision=j.revision AND c.discarded_at IS NULL
    LEFT JOIN filing_audit_preparations p ON p.filing_id=j.filing_id
    WHERE j.status IN ('queued','running') AND j.cancelled_at IS NULL
        AND j.visual_recheck IS NULL AND j.check_profile=$1
        AND (p.filing_id IS NULL OR p.revision<>j.revision OR p.check_profile<>j.check_profile
             OR p.materials<>j.materials OR p.protocol<>$2 OR p.lease_until<=statement_timestamp())
    ORDER BY j.created_at,j.id LIMIT 1
)
INSERT INTO filing_audit_preparations AS p
    (filing_id,revision,check_profile,materials,protocol,claim_token,lease_until)
SELECT filing_id,revision,check_profile,materials,$2,gen_random_uuid(),statement_timestamp()+interval '60 seconds'
FROM candidate
ON CONFLICT (filing_id) DO UPDATE SET revision=EXCLUDED.revision,check_profile=EXCLUDED.check_profile,
    materials=EXCLUDED.materials,protocol=EXCLUDED.protocol,claim_token=EXCLUDED.claim_token,
    lease_until=EXCLUDED.lease_until,prepared_at=NULL,sealed_content=''
WHERE p.revision<EXCLUDED.revision OR (p.revision=EXCLUDED.revision AND
    (p.check_profile<>EXCLUDED.check_profile OR p.materials<>EXCLUDED.materials
     OR p.protocol<>EXCLUDED.protocol OR p.lease_until<=statement_timestamp()))
RETURNING filing_id::text,revision,claim_token::text,materials
`

type preparedDocument struct {
	Document   filingaudit.Document
	OCR        []filingaudit.TopologyText
	VisualGaps []filingaudit.CoverageGap `json:",omitempty"`
	WordImages map[int][]string          `json:",omitempty"`
}

type preparedContent struct {
	Documents []preparedDocument
	Unit      filingaudit.Unit
}

type preparationClaim struct {
	filing, token string
	revision      int64
	materials     []Material
}

// UsePreparedContent 用途 把原件读取交给独立预提取队列，审核任务只读持久化特征。
// 参数 无，须在启动后台任务前调用。
// 返回值 无。
func (s *Service) UsePreparedContent() {
	if s.prepareContent != nil || s.content == nil {
		return
	}
	s.prepareContent = s.content
	s.content = s.readPreparedContent
}

// RunPreparation 用途 运行单独的特征领取循环，支持服务关闭与过期任务接管。
// 参数 ctx 为管理进程的生命周期上下文。
// 返回值 无，未启用时直接退出。
func (s *Service) RunPreparation(ctx context.Context) {
	if s.prepareContent == nil {
		return
	}
	jobqueue.Run(ctx, 1, pollInterval, s.prepareOnce, func(err error) {
		if ctx.Err() == nil {
			slog.Warn("备案材料预提取暂未完成", "error_type", fmt.Sprintf("%T", err))
		}
	})
}

// prepareOnce 用途 领取可准备的快照，令牌失效后不得写回较旧原件。
// 参数 ctx 为预提取 Worker 上下文。
// 返回值 无任务时为空，或数据库、解析服务及保存错误。
func (s *Service) prepareOnce(ctx context.Context) error {
	var claim preparationClaim
	err := s.pool.QueryRow(ctx, claimPreparationSQL, s.profile(), preparedContentProtocol).
		Scan(&claim.filing, &claim.revision, &claim.token, &claim.materials)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("领取材料预提取: %w", err)
	}
	bounded, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	return s.prepareClaimedContent(bounded, claim)
}

// prepareClaimedContent 用途 在审核 Worker 之外解析原件并密封特征。
// 参数 ctx、claim 为有界解析上下文和已领取材料快照。
// 返回值 无法读取、编码或持久化时的原始错误。
func (s *Service) prepareClaimedContent(ctx context.Context, claim preparationClaim) error {
	docs, unit, err := s.prepareContent(ctx, claim.filing, claim.materials)
	if err != nil {
		return fmt.Errorf("解析备案材料特征: %w", err)
	}
	payload := preparedContent{Unit: unit, Documents: make([]preparedDocument, 0, len(docs))}
	for _, doc := range docs {
		item := preparedDocument{Document: doc, OCR: doc.LocalTopologyText, VisualGaps: doc.VisualGaps}
		for i, line := range doc.Lines {
			if len(line.WordImages) == 0 {
				continue
			}
			if item.WordImages == nil {
				item.WordImages = make(map[int][]string)
			}
			item.WordImages[i] = line.WordImages
		}
		payload.Documents = append(payload.Documents, item)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("编码备案材料特征: %w", err)
	}
	if len(raw) > maxPreparedContentBytes {
		payload.Documents = nil
		for _, doc := range docs {
			missing := filingaudit.Document{AttachmentID: doc.AttachmentID, FileName: doc.FileName,
				Kind: doc.Kind, ScopeID: doc.ScopeID, UnreadableReason: "预提取特征超过本批大小上限"}
			payload.Documents = append(payload.Documents, preparedDocument{Document: missing})
		}
		raw, err = json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("编码备案材料覆盖缺口: %w", err)
		}
	}
	scope := preparedContentDomain + ":" + claim.filing
	sealed, err := privacy.SealText(ctx, scope, string(raw))
	if err != nil {
		return fmt.Errorf("密封备案材料特征: %w", err)
	}
	_, err = s.pool.Exec(ctx, `UPDATE filing_audit_preparations p
		SET sealed_content=$4,prepared_at=clock_timestamp(),lease_until=NULL
		WHERE p.filing_id=$1 AND p.revision=$2 AND p.claim_token=$3 AND p.lease_until>statement_timestamp()
		AND EXISTS (SELECT 1 FROM business_cases c WHERE c.id=p.filing_id AND c.material_revision=p.revision
		    AND c.discarded_at IS NULL)`, claim.filing, claim.revision, claim.token, sealed)
	if err != nil {
		return fmt.Errorf("保存备案材料特征: %w", err)
	}
	return nil
}

// readPreparedContent 用途 仅查询当前快照的已保存特征，不打开原件或运行解析器。
// 参数 ctx、id、materials 为审核上下文、备案标识及已领取的材料快照。
// 返回值 同版本原件特征、单位名录，或待预提取及数据库错误。
func (s *Service) readPreparedContent(ctx context.Context, id string, materials []Material) (
	[]filingaudit.Document, filingaudit.Unit, error,
) {
	var stored string
	err := s.pool.QueryRow(ctx, `SELECT p.sealed_content FROM filing_audit_preparations p
		JOIN business_cases c ON c.id=p.filing_id AND c.material_revision=p.revision AND c.discarded_at IS NULL
		WHERE p.filing_id=$1 AND p.materials=$2::jsonb AND p.check_profile=$3 AND p.protocol=$4
		AND p.prepared_at IS NOT NULL`, id, materials, s.profile(), preparedContentProtocol).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, filingaudit.Unit{}, errPreparedContentNotReady
	}
	if err != nil {
		return nil, filingaudit.Unit{}, fmt.Errorf("读取备案材料特征: %w", err)
	}
	raw, err := privacy.OpenText(ctx, preparedContentDomain+":"+id, stored)
	if err != nil {
		return nil, filingaudit.Unit{}, fmt.Errorf("校验备案材料特征密文: %w", err)
	}
	var saved preparedContent
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		return nil, filingaudit.Unit{}, fmt.Errorf("解码备案材料特征: %w", err)
	}
	if s.unit != nil {
		unit, err := s.unit(ctx, id)
		if err != nil {
			return nil, filingaudit.Unit{}, fmt.Errorf("读取本次审核的单位名录: %w", err)
		}
		saved.Unit = unit
	}
	docs := make([]filingaudit.Document, 0, len(saved.Documents))
	for _, item := range saved.Documents {
		item.Document.LocalTopologyText = item.OCR
		item.Document.VisualGaps = item.VisualGaps
		for i, refs := range item.WordImages {
			if i < 0 || i >= len(item.Document.Lines) {
				return nil, filingaudit.Unit{}, errors.New("预提取图像位置与文档行不一致")
			}
			item.Document.Lines[i].WordImages = refs
		}
		docs = append(docs, item.Document)
	}
	return docs, saved.Unit, nil
}
