import type { LocationQuery } from 'vue-router'

export type ParsedHandoffReference = { taskId: string; handoffId: string } | null | undefined

const identifier = /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i

/**
 * 用途 区分普通办理和显式携带冻结清单的正式提交，避免残缺参数降级为无关联提交。
 * 参数 query 为办理入口的路由查询，重复值和非单一标识均无效。
 * 返回值 未选清单时为 undefined，参数损坏时为 null，合法时仅返回两个引用。
 */
export function handoffReference(query: LocationQuery): ParsedHandoffReference {
  const { taskId, handoffId } = query
  if (taskId === undefined && handoffId === undefined) return undefined
  if (typeof taskId !== 'string' || typeof handoffId !== 'string' ||
      !identifier.test(taskId) || !identifier.test(handoffId)) return null
  return { taskId, handoffId }
}

/**
 * 用途 仅在平台详情确认尚未提交的首次 draft 提交时携带清单；已消费/重提状态及未知状态保守忽略。
 * 参数 status 为服务端详情状态，reference 为 URL 解析结果（undefined 无携带，null 损坏引用，对象有效引用）。
 * 返回值 draft 保留有效或损坏引用（损坏仍阻断首次绑定）；非 draft 或状态未知不向提交体携带。
 */
export function handoffForSubmission(status: string | undefined, reference: ParsedHandoffReference): ParsedHandoffReference {
  if (reference === undefined || status !== 'draft') return undefined
  return reference
}
