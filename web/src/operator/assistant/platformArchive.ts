import { ApiError } from '../../lib/api.ts'

export type TaskStatus = 'active' | 'archived'
export const RESTORE_WINDOW_DAYS = 30
export interface TaskArchiveMeta { status: TaskStatus; archivedAt?: string }
export class TaskArchiveContractError extends Error { constructor(message: string) { super(message); this.name = 'TaskArchiveContractError' } }
/**
 * 用途 严格解码任务列表/详情的 status 与可选 archivedAt，不因归档多出时间字段而拒绝整个响应。
 * 参数 raw 为任务对象，label 为列表项/详情标签。返回值仅规范化状态与时间；active 不得带非空 archivedAt。
 */
export function decodeTaskArchiveMeta(raw: Record<string, unknown>, label = '平台任务'): TaskArchiveMeta {
  if (raw.status !== 'active' && raw.status !== 'archived') throw new TaskArchiveContractError(label + '状态无效，仅支持 active 或 archived。')
  const status: TaskStatus = raw.status
  if (raw.archivedAt === undefined || raw.archivedAt === null) return { status }
  if (typeof raw.archivedAt !== 'string' || !raw.archivedAt.trim() || !Number.isFinite(Date.parse(raw.archivedAt))) throw new TaskArchiveContractError(label + '的归档时间格式无效，未采用该响应。')
  if (status !== 'archived') throw new TaskArchiveContractError(label + '未归档却带有归档时间，响应不一致，未采用。')
  return { status, archivedAt: raw.archivedAt }
}
/** 统一归档写保护文案；仅用于后端已明确返回 task_archived 或前端主动阻止写入时。 */
export function taskArchivedMessage(action = '本次写入') {
  return '任务已归档，当前内容与历史只读，' + action + '未执行，平台未改写任何字段、修订或状态。本页内容仍保留，不会伪报成功；请到「平台任务」面板在 30 天恢复窗口内恢复任务后再继续。'
}
export function isTaskArchivedError(error: unknown): boolean {
  return error instanceof ApiError && error.status === 409 && error.code === 'task_archived'
}
export type UnarchiveFailureKind = 'expired' | 'not_archived' | 'not_found' | 'auth' | 'permission' | 'invalid' | 'unavailable' | 'failed'
export interface UnarchiveFailure { kind: UnarchiveFailureKind; message: string }
/** 恢复任务错误：窗口过期保持归档零删除；非归档提示同步最新状态；网络/鉴权/存储不伪成功。 */
export function unarchiveTaskFailure(error: unknown): UnarchiveFailure {
  if (error instanceof TaskArchiveContractError) return { kind: 'failed', message: error.message + ' 尚未确认恢复成功，不把任务当作可编辑。' }
  if (error instanceof ApiError) {
    if (error.code === 'restore_window_expired' || error.status === 409 && error.code === 'restore_window_expired') return { kind: 'expired', message: '任务已超过 30 天恢复窗口，不能用此入口恢复。平台未修改任务、未删除归档、历史或任何字段；任务继续保持只读。' }
    if (error.code === 'task_not_archived') return { kind: 'not_archived', message: '平台显示该任务当前未归档，无需恢复。本次未修改任务；将重新读取最新任务详情与列表核对状态。' }
    if (error.code === 'invalid_input' || error.status === 400) return { kind: 'invalid', message: '恢复请求未被平台接受（请求体必须严格为空对象，不能携带客户端时间、归属或修订）；任务状态未改变。' }
    if (error.code === 'not_found' || error.status === 404) return { kind: 'not_found', message: '任务不存在、已失效或不属于当前账号单位，未执行恢复、未修改任何数据。' }
    if (error.code === 'authentication_required' || error.status === 401) return { kind: 'auth', message: '登录状态已失效，未确认恢复成功；请重新登录后刷新列表核对。' }
    if (error.code === 'permission_denied' || error.status === 403) return { kind: 'permission', message: '当前账号无权恢复该任务；未修改任务或归档。' }
    if (error.code === 'storage_unavailable' || error.status >= 500 || error.status === 429) return { kind: 'unavailable', message: '平台恢复服务或存储暂不可用，恢复结果未确认；不会自动重试。请刷新任务列表核对最新状态，若仍归档可稍后手动再试。' }
    return { kind: 'failed', message: '恢复任务未完成：' + (error.message || '平台拒绝了请求') + ' 未确认任务已恢复，请刷新列表核对。' }
  }
  if (error instanceof TypeError || error instanceof SyntaxError) return { kind: 'unavailable', message: '无法连接平台或恢复回执不完整，恢复结果未确认；不会自动重试。请刷新任务列表核对最新状态，不把未确认当作已恢复。' }
  return { kind: 'failed', message: error instanceof Error && error.message ? error.message : '恢复任务未完成，请刷新列表核对。' }
}
