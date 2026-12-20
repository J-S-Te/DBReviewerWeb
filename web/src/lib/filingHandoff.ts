import type { LocationQuery } from 'vue-router'

const identifier = /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i

/**
 * 用途 区分普通办理和显式携带冻结清单的正式提交，避免残缺参数降级为无关联提交。
 * 参数 query 为办理入口的路由查询，重复值和非单一标识均无效。
 * 返回值 未选清单时为 undefined，参数损坏时为 null，合法时仅返回两个引用。
 */
export function handoffReference(query: LocationQuery) {
  const { taskId, handoffId } = query
  if (taskId === undefined && handoffId === undefined) return undefined
  if (typeof taskId !== 'string' || typeof handoffId !== 'string' ||
      !identifier.test(taskId) || !identifier.test(handoffId)) return null
  return { taskId, handoffId }
}
