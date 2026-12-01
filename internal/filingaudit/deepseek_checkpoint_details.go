package filingaudit

import "encoding/json"

type checkpointPublicBatch BatchResult

type checkpointRuleDetails struct {
	RuleID   string          `json:"ruleId"`
	Findings []reviewFinding `json:"findings,omitempty"`
	Locators []Evidence      `json:"locators,omitempty"`
}

type checkpointBatch struct {
	checkpointPublicBatch
	Details []checkpointRuleDetails `json:"details,omitempty"`
}

// MarshalJSON 用途 将审核摘要和完整发现一并保存到内部检查点。
// 参数 无。
// 返回值 可恢复每条发现的内部 JSON 或编码错误。
func (batch BatchResult) MarshalJSON() ([]byte, error) {
	stored := checkpointBatch{checkpointPublicBatch: checkpointPublicBatch(batch)}
	for _, check := range batch.Checks {
		if len(check.findings) == 0 && len(check.locators) == 0 {
			continue
		}
		stored.Details = append(stored.Details, checkpointRuleDetails{
			RuleID: check.RuleID, Findings: check.findings, Locators: check.locators,
		})
	}
	return json.Marshal(stored)
}

// UnmarshalJSON 用途 从内部检查点恢复完整发现，并兼容只有 11 项摘要的历史记录。
// 参数 data 是检查点中持久化的 JSON。
// 返回值 JSON 解析失败时返回错误。
func (batch *BatchResult) UnmarshalJSON(data []byte) error {
	var stored checkpointBatch
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	*batch = BatchResult(stored.checkpointPublicBatch)
	details := make(map[string]checkpointRuleDetails, len(stored.Details))
	for _, item := range stored.Details {
		details[item.RuleID] = item
	}
	for i := range batch.Checks {
		item := &batch.Checks[i]
		detail := details[item.RuleID]
		item.findings, item.locators = detail.Findings, detail.Locators
	}
	return nil
}
