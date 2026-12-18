import { ApiError, api, isAbort } from '../../lib/api.ts'
import { CheckBlockedError, type PlatformCheckTarget } from './platformChecks.ts'
import { getPlatformTask, taskOperationId, type TaskDetail } from './platformTasks.ts'
import { quotaExceededMessage } from './platformQuotas.ts'
import { isTaskArchivedError, taskArchivedMessage } from './platformArchive.ts'

const ROOT = '/api' as const, TASKS = '/operator/filing-assistant/tasks'
export interface ResourceRefreshInput { expectedRevision: number; operationId: string }
export interface ResourceRefreshReceipt { taskId: string; revision: number; previousResourceVersion: string; resourceVersion: string; changed: boolean }
export interface ResourceRefreshSuccess { receipt: ResourceRefreshReceipt; detail: TaskDetail; target: PlatformCheckTarget }
export type ResourceRefreshPendingKind = 'refresh' | 'reload'
export type ResourceRefreshFailureKind = 'blocked' | 'conflict' | 'archived' | 'operation_conflict' | 'quota' | 'invalid' | 'not_found' | 'auth' | 'permission' | 'busy' | 'unavailable' | 'timeout' | 'failed' | 'uncertain' | 'reload_failed'
export type ResourceRefreshPhase = 'idle' | 'preparing' | 'refreshing' | 'reloading' | 'success' | 'error' | 'blocked'
export interface PlatformResourceRefreshState {
  phase: ResourceRefreshPhase; busy: boolean; error: string; errorKind?: ResourceRefreshFailureKind;
  pendingKind?: ResourceRefreshPendingKind; receipt?: ResourceRefreshReceipt;
}
export class ResourceRefreshContractError extends Error { constructor(message: string) { super(message); this.name = 'ResourceRefreshContractError' } }
function isRecord(value: unknown): value is Record<string, unknown> { return value !== null && typeof value === 'object' && !Array.isArray(value) }
function version(value: unknown, label: string) {
  if (typeof value !== 'string' || !value.trim() || value.length > 256) throw new ResourceRefreshContractError(label + '无效，未采用该回执。')
  return value
}
/**
 * 用途 严格校验刷新资源版本回执 exact五字段及版本/修订自洽；changed=true必须真实增版且版本不同，changed=false必须同版同版本。
 * 参数 raw 为平台响应，expected 为保存闸门确认的原任务/修订/资源版本。返回值独立回执；不信任客户端版本作为输入。
 */
export function validateResourceRefreshReceipt(raw: unknown, expected: { taskId: string; revision: number; resourceVersion: string }): ResourceRefreshReceipt {
  if (!isRecord(raw) || Object.keys(raw).some(key => !['taskId', 'revision', 'previousResourceVersion', 'resourceVersion', 'changed'].includes(key))) throw new ResourceRefreshContractError('刷新资源版本回执格式无效或含未知字段，未采用该结果。')
  if (raw.taskId !== expected.taskId) throw new ResourceRefreshContractError('刷新回执不属于当前任务，未采用。')
  if (!Number.isInteger(raw.revision) || Number(raw.revision) <= 0) throw new ResourceRefreshContractError('刷新回执修订无效，未采用。')
  if (typeof raw.changed !== 'boolean') throw new ResourceRefreshContractError('刷新回执缺少是否变更标记，未采用。')
  const previousResourceVersion = version(raw.previousResourceVersion, '刷新前资源版本'), resourceVersion = version(raw.resourceVersion, '刷新后资源版本')
  const revision = Number(raw.revision), changed = raw.changed
  if (changed) {
    if (revision !== expected.revision + 1) throw new ResourceRefreshContractError('刷新回执声称已更新，但修订未按确认版本前进一版，未采用。')
    if (previousResourceVersion !== expected.resourceVersion || resourceVersion === previousResourceVersion) throw new ResourceRefreshContractError('刷新回执声称已更新，但资源版本未真实变化或与确认基准不一致，未采用。')
  } else if (revision !== expected.revision || previousResourceVersion !== expected.resourceVersion || resourceVersion !== previousResourceVersion) throw new ResourceRefreshContractError('刷新回执声称已是最新，但修订或资源版本与确认基准不一致，未采用。')
  return { taskId: expected.taskId, revision, previousResourceVersion, resourceVersion, changed }
}
export async function refreshTaskResourceVersion(taskId: string, input: ResourceRefreshInput, signal?: AbortSignal) {
  return await api<unknown>(TASKS + '/' + encodeURIComponent(taskId) + '/refresh-resource-version', { method: 'POST', apiRoot: ROOT, body: input, signal })
}

export interface ResourceRefreshFailure { kind: ResourceRefreshFailureKind; phase: 'error' | 'blocked'; message: string; retrySameOperation?: boolean }
function transient(error: unknown) {
  if (error instanceof TypeError || error instanceof SyntaxError) return true
  return error instanceof ApiError && (error.status >= 500 || error.status === 429 || ['assistant_unavailable', 'assistant_timeout', 'assistant_failed', 'storage_unavailable', 'reviewer_unavailable', 'extraction_busy', 'reviewer_busy'].includes(error.code))
}
/** 刷新错误分类：冲突/操作号/配额不自动换号重试；429/助手不可用/超时/存储/网络可手动沿用同操作号重试，均不宣称刷新成功。 */
export function resourceRefreshFailure(error: unknown): ResourceRefreshFailure {
  if (error instanceof CheckBlockedError) return { kind: error.code === 'conflict' ? 'conflict' : 'blocked', phase: 'blocked', message: error.message }
  if (error instanceof ResourceRefreshContractError) return { kind: 'failed', phase: 'error', message: error.message + ' 本次未确认任务资源版本已刷新，也不修改任何字段。' }
  const quota = quotaExceededMessage(error)
  if (quota && error instanceof ApiError && error.code === 'quota_exceeded') return { kind: 'quota', phase: 'error', message: quota }
  if (error instanceof ApiError) {
    if (isTaskArchivedError(error)) return { kind: 'archived', phase: 'error', message: taskArchivedMessage('本次资源版本刷新') + ' 不增版、不修改或用新资源版本重标任何字段与旧结果。' }
    if (error.code === 'operation_conflict') return { kind: 'operation_conflict', phase: 'error', message: '刷新操作号已用于不同任务修订或其他保存动作，平台未执行本次刷新、未改版本或字段。请重新点击刷新生成新操作号，不会自动换号重试。' }
    if (error.code === 'revision_conflict') { const current = error.details.currentRevision; return { kind: 'conflict', phase: 'error', message: '任务版本已变化' + (typeof current === 'number' ? '（平台当前第 ' + current + ' 版）' : '') + '，本次刷新未执行，任务资源版本与字段内容均未改。请重新载入最新任务核对后再试，不自动重试。' } }
    if (error.code === 'invalid_input') return { kind: 'invalid', phase: 'error', message: '平台未接受本次刷新请求（修订或操作号格式无效），未刷新资源版本、未改字段。请重新打开任务后再试。' }
    if (error.code === 'not_found' || error.status === 404) return { kind: 'not_found', phase: 'error', message: '当前任务不存在、已失效或不属于此账号单位，本次未刷新资源版本、未改字段。' }
    if (error.code === 'authentication_required' || error.status === 401) return { kind: 'auth', phase: 'error', message: '登录状态已失效，本次刷新未完成、未改字段；请重新登录后再试，不把未完成当已刷新。' }
    if (error.code === 'permission_denied' || error.status === 403) return { kind: 'permission', phase: 'error', message: '当前账号无权刷新该任务资源版本，本次未执行、未改字段。' }
    if (error.status === 429) return { kind: 'busy', phase: 'error', message: '平台或助手正忙（HTTP 429），本次未取得刷新回执、不改版本或字段。请稍后手动重试，将沿用原操作号；不会自动重试。', retrySameOperation: true }
    if (error.code === 'assistant_unavailable' || error.status === 503 && !['storage_unavailable'].includes(error.code)) return { kind: 'unavailable', phase: 'error', message: '助手资源服务未配置、不可达、暂不可用或版本发现未稳定，本次未刷新任务资源版本、未改修订或字段，也未消耗操作号。请稍后手动重试，将沿用原操作号。', retrySameOperation: true }
    if (error.code === 'assistant_timeout' || error.status === 504) return { kind: 'timeout', phase: 'error', message: '助手资源服务响应超时，本次未取得刷新回执、未改版本或字段。请稍后手动重试，将沿用原操作号；不会自动重试。', retrySameOperation: true }
    if (error.code === 'assistant_failed' || error.status === 502) return { kind: 'failed', phase: 'error', message: '助手返回的资源或引导无效，本次未刷新任务资源版本、未改字段。请稍后手动重试，将沿用原操作号。', retrySameOperation: true }
    if (error.code === 'storage_unavailable' || error.status >= 500) return { kind: 'unavailable', phase: 'error', message: '平台存储或服务暂时不可用，本次刷新结果未确认；不会自动重试或改字段。请稍后手动重试核对（沿用原操作号与相同请求）。', retrySameOperation: true }
    return { kind: 'failed', phase: 'error', message: '刷新资源版本未完成：' + (error.message || '平台拒绝了请求') + ' 本次不把任务宣称为已刷新，也不修改字段。' }
  }
  if (error instanceof TypeError || error instanceof SyntaxError) return { kind: 'uncertain', phase: 'error', retrySameOperation: true, message: '无法连接平台或未收到完整刷新回执，本次结果未确认；不会自动重试或改字段。请保留本页编辑并点击重试核对（沿用原操作号与相同 expectedRevision）。' }
  return { kind: 'failed', phase: 'error', message: error instanceof Error && error.message ? error.message : '刷新资源版本未完成，本次没有可信回执。' }
}

export interface PlatformResourceRefreshOptions {
  prepare: () => Promise<PlatformCheckTarget>
  onState?: (state: PlatformResourceRefreshState) => void
  refreshResource?: typeof refreshTaskResourceVersion
  getTask?: (taskId: string, signal?: AbortSignal) => Promise<TaskDetail>
  makeId?: typeof taskOperationId
}
interface PendingRefresh { taskId: string; expectedRevision: number; operationId: string; target: PlatformCheckTarget }
interface PendingReload { target: PlatformCheckTarget; receipt: ResourceRefreshReceipt }
function initialRefreshState(): PlatformResourceRefreshState { return { phase: 'idle', busy: false, error: '' } }
/**
 * 用途 管理刷新资源版本：保存闸门→POST 新号/未确认手动重试沿用原号→回执后 GET 最新任务；相同版本只确认已最新，不伪增版。
 * 参数 options 提供保存目标、GET 详情与可替换 API/操作号。返回值控制器；不直接修改草稿字段或本地资源版本。
 */
export class PlatformResourceRefreshController {
  private state: PlatformResourceRefreshState = initialRefreshState()
  private readonly options: PlatformResourceRefreshOptions
  private readonly refreshApi: typeof refreshTaskResourceVersion
  private readonly getTaskApi: (taskId: string, signal?: AbortSignal) => Promise<TaskDetail>
  private readonly makeId: typeof taskOperationId
  private pending: PendingRefresh | null = null
  private pendingReload: PendingReload | null = null
  private controller?: AbortController
  private disposed = false
  constructor(options: PlatformResourceRefreshOptions) {
    this.options = options; this.refreshApi = options.refreshResource ?? refreshTaskResourceVersion; this.getTaskApi = options.getTask ?? (async (id, signal) => await getPlatformTask(id, signal));
    this.makeId = options.makeId ?? taskOperationId; this.emit()
  }
  private emit() { this.options.onState?.({ ...this.state, ...(this.state.receipt ? { receipt: { ...this.state.receipt } } : {}) }) }
  private update(next: Partial<PlatformResourceRefreshState>) { this.state = { ...this.state, ...next }; this.emit() }
  private abort() { this.controller?.abort(); this.controller = new AbortController(); return this.controller }
  attachTask() { this.controller?.abort(); this.pending = null; this.pendingReload = null; this.state = initialRefreshState(); this.emit() }
  /** 显式刷新；存在未确认操作时只重试原载荷，不重新保存改变 expectedRevision 或生成新号。 */
  async refresh(): Promise<ResourceRefreshSuccess | null> {
    if (this.disposed || this.state.busy) return null
    if (this.pendingReload) return await this.loadDetail()
    if (this.pending) return await this.submitPending()
    const controller = this.abort()
    this.update({ phase: 'preparing', busy: true, error: '', errorKind: undefined, pendingKind: undefined, receipt: undefined })
    let target: PlatformCheckTarget
    try { target = await this.options.prepare() } catch (error) {
      if (this.disposed || controller.signal.aborted) return null
      const failure = resourceRefreshFailure(error); this.update({ phase: failure.phase, busy: false, error: failure.message, errorKind: failure.kind }); return null
    }
    if (this.disposed || controller.signal.aborted) return null
    this.pending = { taskId: target.taskId, expectedRevision: target.revision, operationId: this.makeId('resource-refresh'), target }
    return await this.submitPending()
  }
  async retry(): Promise<ResourceRefreshSuccess | null> {
    if (this.disposed || this.state.busy) return null
    if (this.pendingReload) return await this.loadDetail()
    if (this.pending) return await this.submitPending()
    return null
  }
  private async submitPending(): Promise<ResourceRefreshSuccess | null> {
    const pending = this.pending!, controller = this.abort()
    this.update({ phase: 'refreshing', busy: true, error: '', errorKind: undefined, pendingKind: 'refresh', receipt: undefined })
    try {
      const raw = await this.refreshApi(pending.taskId, { expectedRevision: pending.expectedRevision, operationId: pending.operationId }, controller.signal)
      if (this.disposed || controller.signal.aborted) return null
      const receipt = validateResourceRefreshReceipt(raw, { taskId: pending.taskId, revision: pending.expectedRevision, resourceVersion: pending.target.resourceVersion })
      this.pending = null; this.pendingReload = { target: pending.target, receipt }
      return await this.loadDetail()
    } catch (error) {
      if (this.disposed || controller.signal.aborted || isAbort(error)) return null
      const failure = resourceRefreshFailure(error)
      if (failure.retrySameOperation) { this.update({ phase: 'error', busy: false, error: failure.message, errorKind: failure.kind, pendingKind: 'refresh' }); return null }
      this.pending = null; this.update({ phase: failure.phase === 'blocked' ? 'blocked' : 'error', busy: false, error: failure.message, errorKind: failure.kind, pendingKind: undefined }); return null
    }
  }
  private async loadDetail(): Promise<ResourceRefreshSuccess | null> {
    const pending = this.pendingReload!, controller = this.abort()
    this.update({ phase: 'reloading', busy: true, error: '', errorKind: undefined, pendingKind: 'reload', receipt: { ...pending.receipt } })
    try {
      const detail = await this.getTaskApi(pending.target.taskId, controller.signal)
      if (this.disposed || controller.signal.aborted) return null
      if (!detail || detail.id !== pending.target.taskId || !Number.isInteger(detail.currentRevision) || detail.currentRevision < pending.receipt.revision || typeof detail.resourceVersion !== 'string' || !detail.resourceVersion || !isRecord(detail.content)) throw new TypeError('尚未读取到达到刷新回执修订的有效任务详情')
      this.pendingReload = null
      this.update({ phase: 'success', busy: false, error: '', errorKind: undefined, pendingKind: undefined, receipt: { ...pending.receipt } })
      return { receipt: pending.receipt, detail, target: pending.target }
    } catch {
      if (this.disposed || controller.signal.aborted) return null
      this.update({ phase: 'error', busy: false, errorKind: 'reload_failed', pendingKind: 'reload',
        error: '平台已返回资源版本刷新回执（' + (pending.receipt.changed ? '第 ' + pending.receipt.revision + ' 版' : '已是最新') + '），但重新读取最新任务详情失败，尚未把结果载入本页；当前页编辑仍保留。请点击重试读取（只重试 GET，不会重复刷新提交）。' })
      return null
    }
  }
  dispose() { this.disposed = true; this.controller?.abort() }
}
