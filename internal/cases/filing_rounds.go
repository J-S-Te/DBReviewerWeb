package cases

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"grade-business/internal/httpx"
)

type correctionItem struct {
	Target      string `json:"target"`
	Requirement string `json:"requirement"`
}

type correctionAnswer struct {
	ItemIndex *int   `json:"itemIndex"`
	Reply     string `json:"reply"`
}

type correctionResponse struct {
	ReturnVersion int64              `json:"returnVersion"`
	Answers       []correctionAnswer `json:"answers"`
}

type filingSubmissionSnapshot struct {
	MaterialRevision int64 `json:"materialRevision"`
	Attachments      []struct {
		ID   string `json:"id"`
		Kind string `json:"kind"`
	} `json:"attachments"`
}

// normalizeRequirements 用途 仅接受人工明确发布的定位与要求，去除空白并拒绝重复条目。
// 参数 input 为审批请求，调用时已校验决定类型。
// 返回值 非退回动作携带条目、条目超限或内容不合法时返回输入错误。
func normalizeRequirements(input *reviewInput) error {
	if input.CorrectionItems == nil {
		return nil
	}
	if input.Decision != returnForFix || len(input.CorrectionItems) == 0 || len(input.CorrectionItems) > 20 {
		return ErrInvalid
	}
	unique := make(map[correctionItem]bool)
	for i := range input.CorrectionItems {
		item := &input.CorrectionItems[i]
		item.Target = strings.TrimSpace(item.Target)
		item.Requirement = strings.TrimSpace(item.Requirement)
		if !validText(item.Target, 80) || !validText(item.Requirement, 500) || unique[*item] {
			return ErrInvalid
		}
		unique[*item] = true
	}
	return nil
}

// submitInScope 用途 统一运营者、机构及管理端原案送审入口，按需绑定运营者的送审清单。
// 参数 w 和 r 为响应及提交请求，institution 是网关核验后的机构名称，非机构入口为空。
// 返回值 无，响应正式提交结果或业务错误。
func (h endpoint) submitInScope(w http.ResponseWriter, r *http.Request, institution string) {
	var body struct {
		versionInput
		FilingHandoffRef
		Response *correctionResponse `json:"correctionResponse"`
	}
	if httpx.Decode(w, r, &body) != nil || body.ExpectedVersion < 1 || (h.kind != filing && body.Response != nil) ||
		(body.FilingHandoffRef != (FilingHandoffRef{}) && (h.kind != filing || operatorFilingScope(r.Context()) == "" || !validID(body.TaskID) || !validID(body.HandoffID))) {
		respondError(w, ErrInvalid)
		return
	}
	result, err := h.service.changeStatus(r.Context(), h.kind, r.PathValue("id"), reviewInput{
		versionInput: body.versionInput, Decision: submit, institution: institution, response: body.Response, handoff: body.FilingHandoffRef,
	})
	respond(w, http.StatusOK, result, err)
}

// validateAnswers 用途 按退回事件版本和原序号逐项验证，避免跨轮沿用或漏答。
// 参数 response 为提交的说明，version 为最近退回版本，count 是发布时的要求总数。
// 返回值 过期返回状态冲突，缺项、重复、越界和无效说明返回输入错误。
func validateAnswers(response *correctionResponse, version int64, count int) error {
	if response == nil {
		if count == 0 {
			return nil
		}
		return ErrInvalid
	}
	if response.ReturnVersion != version {
		return ErrConflict
	}
	if count == 0 || len(response.Answers) != count {
		return ErrInvalid
	}
	answered := make([]bool, count)
	for i := range response.Answers {
		answer := &response.Answers[i]
		answer.Reply = strings.TrimSpace(answer.Reply)
		idx := answer.ItemIndex
		if idx == nil || *idx < 0 || *idx >= count || answered[*idx] || !validText(answer.Reply, 500) {
			return ErrInvalid
		}
		answered[*idx] = true
	}
	return nil
}

// checkFilingRound 用途 在持有原案行锁的同一事务内核验最新一轮，防止从批量送审等路径绕开。
// 参数 ctx 和 tx 为办理上下文及事务，kind、id、status 为业务类型、原案和当前状态，input 为动作。
// 返回值 非备案携带要求或补正未完成时返回业务错误，数据库失败则中止送审。
func checkFilingRound(ctx context.Context, tx pgx.Tx, kind, id, status string, input reviewInput) error {
	if kind != filing && input.CorrectionItems != nil {
		return ErrInvalid
	}
	if kind != filing || input.Decision != submit || status != returned {
		if input.response != nil {
			return ErrInvalid
		}
		return nil
	}
	var version int64
	var count int
	err := tx.QueryRow(ctx, `SELECT version,COALESCE(jsonb_array_length(correction_items),0)
  FROM case_review_events WHERE case_id=$1 AND action='return_for_correction'
  AND merge_history_scope IS NULL ORDER BY version DESC LIMIT 1`, id).Scan(&version, &count)
	if errors.Is(err, pgx.ErrNoRows) && input.response == nil {
		return nil
	}
	if err != nil {
		return err
	}
	return validateAnswers(input.response, version, count)
}
