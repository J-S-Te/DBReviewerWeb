package implementations

import (
	"strings"
	"time"
	_ "time/tzdata"
)

var shanghai = shanghaiLocation()

// shanghaiLocation 读取嵌入时区数据中的中国上海时区。
// 参数 无。
// 返回值 业务报备所采用的时区。
func shanghaiLocation() *time.Location {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		panic(err)
	}
	return location
}

// quotaYear 计算变更提交所属的上海自然年。
// 参数 now 为服务器接受提交的时刻。
// 返回值 中国上海自然年。
func quotaYear(now time.Time) int { return now.In(shanghai).Year() }

// canWithdraw 检查创建人是否可以撤销从未受理且尚未过期的报备。
// 参数 record 为数据库当前记录，operator 为当前操作者，now 为操作时刻。
// 返回值 符合撤销条件时为真。
func canWithdraw(record storedRecord, operator string, now time.Time) bool {
	return record.Status == submitted && record.AcceptedAt == nil && record.SubmittedAt != nil &&
		operator == record.CreatedBy && !now.Before(*record.SubmittedAt) && now.Before(record.SubmittedAt.Add(withdrawWindow))
}

// canInstitutionEdit 判断当前机构可否编辑自建草稿或已退回报备。
// 参数 record 为已通过归属校验的报备，operator 为服务端确定的机构经办人标记。
// 返回值 报备可编辑并提交时为真。
func canInstitutionEdit(record storedRecord, operator string) bool {
	return (record.Status == returned && !operatorInitiated(record)) ||
		(record.Status == draft && record.CreatedBy == operator)
}

// institutionActions 返回当前机构可执行的动作。
// 参数 record 为已通过归属校验的报备，operator 为机构经办人标记，now 为当前业务时刻。
// 返回值 可在该报备上执行的操作代码。
func institutionActions(record storedRecord, operator string, now time.Time) []string {
	if canInstitutionEdit(record, operator) {
		return []string{"edit", "submit"}
	}
	if canWithdraw(record, operator, now) {
		return []string{"withdraw"}
	}
	return []string{}
}

// canArchive 判断实施报备是否已完成监管复核且尚未归档。
// 参数 record 为当前实施报备记录。
// 返回值 允许归档时为真。
func canArchive(record storedRecord) bool {
	return record.Status == approved && record.ArchivedAt == nil
}

// nextStatus 按当前审核节点计算操作后的状态，归档沿用已有审核结论。
// 参数 record 为数据库当前记录，action、comment 为命令，operator 和 now 为操作人和时刻。
// 返回值 新状态或领域拒绝原因。
func nextStatus(record storedRecord, action, comment, operator string, now time.Time) (string, error) {
	switch action {
	case "submit":
		if record.Status == draft || record.Status == returned {
			return submitted, nil
		}
	case "accept":
		if record.Status == submitted {
			return initial, nil
		}
	case "approve":
		switch record.Status {
		case initial:
			return final, nil
		case final:
			return supervision, nil
		case supervision:
			return approved, nil
		}
	case "return_for_correction":
		if record.Status == initial || record.Status == final || record.Status == supervision {
			if strings.TrimSpace(comment) == "" {
				return "", errComment
			}
			return returned, nil
		}
	case "withdraw":
		if !canWithdraw(record, operator, now) {
			return "", errWithdrawal
		}
		return withdrawn, nil
	case "archive":
		if canArchive(record) {
			return approved, nil
		}
	default:
		return "", errInvalid
	}
	return "", errConflict
}

// allowedActions 根据记录和服务端时刻告知页面可操作项。
// 参数 record 为数据库当前记录，operator 和 now 为操作人和时刻。
// 返回值 页面操作代码，空结果为非空数组。
func allowedActions(record storedRecord, operator string, now time.Time) []string {
	switch record.Status {
	case draft, returned:
		return []string{"edit", "submit"}
	case submitted:
		if canWithdraw(record, operator, now) {
			return []string{"accept", "withdraw"}
		}
		return []string{"accept"}
	case initial, final, supervision:
		return []string{"approve", "return_for_correction"}
	case approved:
		if canArchive(record) {
			return []string{"archive"}
		}
	}
	return []string{}
}
