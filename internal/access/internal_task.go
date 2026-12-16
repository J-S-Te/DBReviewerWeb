package access

import "context"

// InternalTaskContext 用途 为已由内部队列与案件授权链路领取的后台任务恢复系统读取范围。
// 参数 ctx 为服务生命周期或任务上下文。
// 返回值 带内部任务主体标识的派生上下文；只用于已领取案件的后台读取，不用于接收入站请求。
// 约束 2026-12-16 起 Districts 对无身份上下文默认拒绝；后台预审读取材料必须显式携带内部身份。
func InternalTaskContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, principalKey{}, Principal{ID: "internal-precheck-worker", Name: "内部预审任务", Role: SystemAdmin})
}
