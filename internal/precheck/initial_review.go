package precheck

import (
	"context"

	"grade-business/internal/filingcontract"
)

// InitialReview 保存当前批次在后台完成前可以展示的材料检查、回执及明确缺陷。
type InitialReview struct {
	Findings        []Finding                `json:"findings,omitempty"`
	Coverage        *filingcontract.Coverage `json:"coverage"`
	ConfirmedIssues []filingcontract.Issue   `json:"confirmedIssues,omitempty"`
}

// queuedInitialReview 用途 提交预审时生成可以立即展示的材料检查及待核范围。
// 参数 findings 为按提交时的材料快照和政策核对的必传材料结果。
// 返回值 保留真实材料检查结果的排队首版。
func queuedInitialReview(findings []Finding) InitialReview {
	coverage := &filingcontract.Coverage{Status: "partial"}
	coverage.Add(filingcontract.Document{}, "材料正文与跨材料比对", "等待读取材料，后台将继续审核")
	return InitialReview{Findings: findings, Coverage: coverage}
}

// saveInitialReview 用途 在当前领取下保存独立服务确认的初审结果。
// 参数 ctx 为执行上下文，run 为有效租约，result 含必传件、覆盖和已确认缺陷。
// 返回值 写入或领取校验错误。
func (s *Service) saveInitialReview(ctx context.Context, run *aiExecution, result InitialReview) error {
	tag, err := s.pool.Exec(ctx, `UPDATE filing_prechecks
		SET initial_review=$3,unit_fingerprint=$4 `+currentPrecheckClaim,
		run.job, run.claim, result, run.unitKey)
	if err == nil && tag.RowsAffected() == 0 {
		return run.inputSuperseded("保存初审结果时批次租约已失效")
	}
	return err
}
