package filingaudit

import "strings"

// unsupportedConclusionMessage 说明结论因缺少可直接核对的原件依据而降为待核实。
const unsupportedConclusionMessage = "缺少可直接核对的原件依据，请人工核实。"

// EnforceEvidenceBoundResults 用途 把没有可直接核对原件引文的通过、不通过或不适用结论降为待核实。
// 参数 results 为已合并本地与模型结论的规则结果。
// 返回值 同一批结果；缺少引文的确定性结论改为 manual，并保留原说明。
// 约束：仅图像位置或批准说明不算可直接核对的文字依据。
func EnforceEvidenceBoundResults(results []Result) []Result {
	for index := range results {
		check := &results[index]
		switch check.Status {
		case "pass", "fail", "not_applicable":
		default:
			continue
		}
		if hasAuditProof(*check) {
			continue
		}
		check.Status = "manual"
		message := strings.TrimSpace(strings.TrimRight(check.Message, "。"))
		if message == "" {
			check.Message = unsupportedConclusionMessage
			continue
		}
		if strings.Contains(message, unsupportedConclusionMessage) {
			check.Message = message + "。"
			continue
		}
		check.Message = message + "；" + unsupportedConclusionMessage
	}
	return results
}
