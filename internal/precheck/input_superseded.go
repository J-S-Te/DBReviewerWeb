package precheck

import (
	"errors"
	"log/slog"
)

// inputSupersededError 保留“输入已过期”的统一错误类型供流程分流，同时把具体是哪一个输入变了带到日志和失败原因里。
// 此前所有分支都返回同一个 errAIInputSuperseded，页面只能看到笼统提示，服务端也无法定位原因。
type inputSupersededError struct {
	reason string
}

func (e *inputSupersededError) Error() string { return errAIInputSuperseded.Error() + ": " + e.reason }
func (e *inputSupersededError) Unwrap() error { return errAIInputSuperseded }

// supersededReason 用途 读取错误中记录的细分原因。
// 参数 err 为任意错误。
// 返回值 细分原因；不是带原因的输入过期错误时为空。
func supersededReason(err error) string {
	var target *inputSupersededError
	if errors.As(err, &target) {
		return target.reason
	}
	return ""
}

// inputSuperseded 用途 构造无运行上下文的输入过期错误。
// 参数 reason 为不含原件内容的稳定中文原因。
// 返回值 仍可由 errors.Is(err, errAIInputSuperseded) 识别的错误。
func inputSuperseded(reason string) error { return &inputSupersededError{reason: reason} }

// inputSuperseded 用途 在预审执行上下文中记录过期原因，再返回同一种可识别错误。
// 参数 reason 为不含当事人和原件内容的稳定原因。
// 返回值 输入过期错误；日志包含 job、attempt、版本和指纹哈希，不包含材料原文。
func (run *aiExecution) inputSuperseded(reason string) error {
	attrs := []any{"jobId", run.job, "reason", reason, "attempt", run.attempt,
		"revision", run.revision, "policyVersion", run.policy, "profileStamp", run.profile,
		"unitFingerprint", run.unitKey, "materialCount", len(run.materials)}
	if run.service != nil && run.service.reviewer != nil {
		if p := run.service.reviewer.current.Load(); p != nil {
			attrs = append(attrs, "currentReviewerRevision", p.Revision, "currentReviewerProfile", p.Profile,
				"currentProfileStamp", p.stamp())
		}
	}
	slog.Warn("备案预审输入已过期", attrs...)
	return &inputSupersededError{reason: reason}
}
