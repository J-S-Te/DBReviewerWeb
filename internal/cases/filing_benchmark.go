package cases

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/filingcontract"
)

const (
	falsePositive = "ai_false_positive"
	falseNegative = "ai_false_negative"
)

type correctionInput struct {
	MarkAsBenchmarkSample bool   `json:"markAsBenchmarkSample"`
	CorrectionCategory    string `json:"correctionCategory"`
}

type correctionSource struct {
	quality, local                             bool
	kind, key, category, rule, check, severity string
	evidence                                   []filingcontract.Evidence
	version                                    int64
}

// conclusionCorrection 用途 从冻结结论取得断言字段，防止把人工备注和原文写入训练数据。
// 参数 item 是包含新复核意见的快照。
// 返回值 来源和允许的纠偏方向，空方向不能标记。
func conclusionCorrection(item conclusionItem) correctionSource {
	src := correctionSource{kind: "conclusion", key: item.ID, version: item.Review.Version, check: item.CheckKey,
		severity: "defect", evidence: item.Evidence, quality: item.Quality, local: slices.Equal(item.Sources, []string{"本地规则"})}
	if item.Review.Decision == "dismissed" && (item.Conclusion == "defect" || item.Conclusion == "attention") {
		src.category, src.severity = falsePositive, item.Conclusion
	} else if item.Review.Decision == "confirmed" && (item.Conclusion == "pending" || item.Conclusion == "attention" || item.Conclusion == "conflict") {
		src.category = falseNegative
	}
	if len(item.RuleIDs) > 0 {
		src.rule = item.RuleIDs[0]
	} else if item.Quality {
		switch item.Title {
		case "文字质量":
			src.rule = "text"
		case "系统描述":
			src.rule = "system_description"
		case "定级准确性":
			src.rule = "classification"
		case "业务描述":
			src.rule = "business_description"
		}
	}
	return src
}

// issueCorrection 用途 从原始问题或手工新增问题派生纠偏方向，禁止以人工输入的字段名充当检查点。
// 参数 item 是已保存意见的问题，manual 表示本次是否人工补录。
// 返回值 审核问题对应的结构化样本来源。
func issueCorrection(item issueItem, manual bool) correctionSource {
	src := correctionSource{kind: "issue", key: item.ID, version: item.Review.Version, rule: item.RuleID,
		check: item.CheckKey, severity: "defect", evidence: item.Evidence, local: item.Source == "local_rules"}
	if manual && item.Review.Decision == "confirmed" {
		src.category = falseNegative
	} else if item.Source != "human" && item.Kind != "coverage" && item.Review.Decision == "dismissed" &&
		(item.Status == "confirmed" || item.Kind == "advisory" || item.Kind == "attention") {
		src.category = falsePositive
		if item.Kind == "attention" || item.Kind == "advisory" {
			src.severity = "attention"
		}
	}
	return src
}

// recordCorrection 用途 在复核事务内登记异步任务，后续改判时同时撤销已过期的样本。
// 参数 ctx、tx 为事务上下文和连接，id、job、revision 为办件批次和版本，actor 为审核人，input、src 为标记和可信来源。
// 返回值 纠偏方向不符或数据库错误，任一失败均回滚复核。
func recordCorrection(ctx context.Context, tx pgx.Tx, id, job string, revision int64, actor string, input correctionInput, src correctionSource) error {
	if input.MarkAsBenchmarkSample && (src.category == "" || src.category != input.CorrectionCategory || src.rule == "") {
		return ErrInvalid
	}
	if !input.MarkAsBenchmarkSample && input.CorrectionCategory != "" {
		return ErrInvalid
	}
	if !input.MarkAsBenchmarkSample && src.version == 1 {
		return nil
	}
	// 保留只改备注的同向样本。撤回或重新选入后，旧任务即使完成也不能覆盖新的样本。
	_, err := tx.Exec(ctx, `DELETE FROM filing_benchmark_samples
 WHERE filing_id=$1 AND job_id=$2 AND source_kind=$3 AND source_key=$4 AND ($5 OR category<>$6)`,
		id, job, src.kind, src.key, input.MarkAsBenchmarkSample, src.category)
	if err != nil || !input.MarkAsBenchmarkSample {
		return err
	}
	ids := make([]string, 0, 2)
	for _, ref := range src.evidence {
		if validID(ref.AttachmentID) && !slices.Contains(ids, ref.AttachmentID) {
			ids = append(ids, ref.AttachmentID)
		}
	}
	inserted, err := tx.Exec(ctx, `INSERT INTO filing_benchmark_samples
 (filing_id,job_id,material_revision,reviewer_id,source_kind,source_key,review_version,
 category,rule_id,check_key,severity,evidence_ids,requires_model,quality)
 SELECT filing_id,id,revision,$4,$5,$6,$7,$8,$9,$10,$11,$12,
 ((check_source='deepseek' OR $9='text' OR $13) AND NOT $14), $13 FROM filing_prechecks
 WHERE filing_id=$1 AND id=$2 AND revision=$3 AND status='succeeded'`,
		id, job, revision, actor, src.kind, src.key, src.version, src.category, src.rule, src.check, src.severity, ids, src.quality, src.local)
	if err == nil && inserted.RowsAffected() != 1 {
		return ErrConflict
	}
	return err
}
