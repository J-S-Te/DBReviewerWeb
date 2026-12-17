package access

import "context"

// InternalTaskContext 用途 为已由内部队列与案件授权链路领取的后台任务恢复系统读取范围。
// 参数 ctx 为服务生命周期或任务上下文。
// 返回值 带内部任务主体标识的派生上下文；只用于已领取案件的后台读取，不用于接收入站请求。
// 约束 2026-12-16 起 Districts 对无身份上下文默认拒绝；后台预审读取材料必须显式携带内部身份。
func InternalTaskContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, principalKey{}, Principal{ID: "internal-precheck-worker", Name: "内部预审任务", Role: SystemAdmin})
}

type taskDistrictKey struct{}

// WithTaskDistrictScope 用途 为定时扫描或已领取的后台任务提供跨辖区数据范围，不授予登录身份或管理权限。
// 参数 ctx 为任务生命周期，保留已有账号和上游取消信号，禁止在对外请求入口调用。
// 返回值 限于辖区查询的任务上下文，已有账号始终按原辖区处理。
func WithTaskDistrictScope(ctx context.Context) context.Context {
	if _, ok := Current(ctx); ok {
		return ctx
	}
	return context.WithValue(ctx, taskDistrictKey{}, true)
}
