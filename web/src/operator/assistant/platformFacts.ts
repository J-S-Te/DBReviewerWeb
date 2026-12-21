import { ApiError, api, isAbort } from '../../lib/api.ts'
import { CheckBlockedError, type PlatformCheckTarget } from './platformChecks.ts'
import { getPlatformTask, taskOperationId, type TaskContent, type TaskDetail } from './platformTasks.ts'
import { quotaExceededMessage } from './platformQuotas.ts'
import { isTaskArchivedError, taskArchivedMessage } from './platformArchive.ts'

const ROOT = '/api' as const
const TASKS = '/operator/filing-assistant/tasks'
export interface FactConfirmInput { expectedRevision: number; operationId: string; fact: string; value: string; objectIndex?: number }
export interface FactConfirmReceipt { taskId: string; revision: number; fact: string; affectedFieldIds: string[] }
export interface FactConfirmRequest { fact: string; value: string; preview?: PlatformCheckTarget }
export interface FactConfirmSuccess { receipt: FactConfirmReceipt; detail: TaskDetail; target: PlatformCheckTarget }
export type FactConfirmPendingKind = 'confirm' | 'reload'
export type FactConfirmFailureKind = 'blocked' | 'conflict' | 'archived' | 'validation' | 'unknown_fact' | 'invalid' | 'operation_conflict' | 'quota' | 'not_found' | 'unavailable' | 'timeout' | 'failed' | 'reload_failed' | 'uncertain'
export type FactConfirmPhase = 'idle' | 'preparing' | 'confirming' | 'reloading' | 'success' | 'error' | 'blocked'
export interface PlatformFactConfirmState {
  phase: FactConfirmPhase; busy: boolean; error: string; errorKind?: FactConfirmFailureKind;
  pendingKind?: FactConfirmPendingKind; receipt?: FactConfirmReceipt;
}
export class FactConfirmContractError extends Error { constructor(message: string) { super(message); this.name = 'FactConfirmContractError' } }
function isRecord(value: unknown): value is Record<string, unknown> { return value !== null && typeof value === 'object' && !Array.isArray(value) }
/**
 * 用途 严格校验事实确认紧凑回执：exact字段、任务/fact、正整数修订与字典序唯一目标字段。
 * 参数 raw 为平台响应，expected 为请求任务与事实键。返回值独立回执；不把回执当完整任务内容。
 */
export function validateFactConfirmReceipt(raw: unknown, expected: { taskId: string; fact: string }): FactConfirmReceipt {
  if (!isRecord(raw) || Object.keys(raw).some(key => !['taskId', 'revision', 'fact', 'affectedFieldIds'].includes(key))) throw new FactConfirmContractError('事实确认回执格式无效或含未知字段，未采用该结果。')
  if (typeof raw.taskId !== 'string' || raw.taskId !== expected.taskId) throw new FactConfirmContractError('事实确认回执不属于当前任务，未采用。')
  if (!Number.isInteger(raw.revision) || Number(raw.revision) <= 0) throw new FactConfirmContractError('事实确认回执缺少有效修订，未采用。')
  if (raw.fact !== expected.fact) throw new FactConfirmContractError('事实确认回执的事实组与本次请求不一致，未采用。')
  if (!Array.isArray(raw.affectedFieldIds) || !raw.affectedFieldIds.length || raw.affectedFieldIds.some(id => typeof id !== 'string' || !id.trim())) throw new FactConfirmContractError('事实确认回执缺少有效的目标字段组，未采用。')
  const ids = raw.affectedFieldIds as string[]
  if (new Set(ids).size !== ids.length || ids.some((id, index) => index > 0 && ids[index - 1]! >= id)) throw new FactConfirmContractError('事实确认回执的目标字段重复或未按字典序排列，未采用。')
  return { taskId: raw.taskId, revision: Number(raw.revision), fact: raw.fact, affectedFieldIds: [...ids] }
}
export async function confirmTaskFact(taskId: string, input: FactConfirmInput, signal?: AbortSignal) {
  return await api<unknown>(TASKS + '/' + encodeURIComponent(taskId) + '/facts/confirm', { method: 'POST', apiRoot: ROOT, body: input, signal })
}

export interface FactSyncMergeResult { content: TaskContent; applied: string[]; preserved: string[] }
function mergeMap(base: Record<string, string>, confirmed: Record<string, string>, current: Record<string, string>, allowed: Set<string>, prefix: string,
  result: FactSyncMergeResult, baseForPreserve?: Record<string, string>, currentForPreserve?: Record<string, string>) {
  const baseMap = baseForPreserve ?? base, currentMap = currentForPreserve ?? current
  for (const id of allowed) {
    if (confirmed[id] === base[id]) continue
    if (current[id] === base[id]) {
      if (confirmed[id] === undefined) delete current[id]; else current[id] = confirmed[id]!
      result.applied.push(prefix + '/' + id)
    } else if (current[id] !== confirmed[id]) result.preserved.push(prefix + '/' + id)
  }
}
/**
 * 用途 将服务端确认后的同事实写入合并进当前未保存草稿：仅处理回执目标字段；若本地该字段未变则采用平台新值，否则保留本地新编辑。
 * 参数 base 为保存闸门返回目标时的已保存规范内容，confirmed 为回执后 GET 的最新内容，current 为响应时本页规范内容，affectedFieldIds 为回执目标组。
 * 返回值 合并内容与逐字段诊断；不改 reserved 元数据、其他字段/对象/表六，不将本地未保存编辑静默覆盖。
 */
export function mergeFactConfirmation(base: TaskContent, confirmed: TaskContent, current: TaskContent, affectedFieldIds: string[]): FactSyncMergeResult {
  const content = structuredClone(current), allowed = new Set(affectedFieldIds), result: FactSyncMergeResult = { content, applied: [], preserved: [] }
  mergeMap(base.shared, confirmed.shared, content.shared, allowed, 'shared', result)
  if (base.objects.length === confirmed.objects.length && current.objects.length === base.objects.length) {
    for (let index = 0; index < content.objects.length; index++) {
      const baseObject = base.objects[index]!, confirmedObject = confirmed.objects[index]!, currentObject = content.objects[index]!
      mergeMap(baseObject.values, confirmedObject.values, currentObject.values, allowed, 'objects/' + index, result)
      if (baseObject.sheets.length === confirmedObject.sheets.length && currentObject.sheets.length === baseObject.sheets.length) {
        for (let sheet = 0; sheet < currentObject.sheets.length; sheet++) {
          mergeMap(baseObject.sheets[sheet]!, confirmedObject.sheets[sheet]!, currentObject.sheets[sheet]!, allowed, 'objects/' + index + '/sheets/' + sheet, result)
        }
      }
    }
  }
  return result
}

export interface FactConfirmFailure { kind: FactConfirmFailureKind; phase: 'error' | 'blocked'; message: string; uncertain?: boolean }
function uncertain(error: unknown) { return error instanceof TypeError || error instanceof SyntaxError || (error instanceof ApiError && error.status >= 500) }
/** 将保存前置、值校验、未知事实、冲突、操作号碰撞、配额、服务/网络与回执重读失败分开；失败不声称同步。 */
export function factConfirmFailure(error: unknown): FactConfirmFailure {
  if (error instanceof CheckBlockedError) return { kind: error.code === 'conflict' ? 'conflict' : 'blocked', phase: 'blocked', message: error.message }
  if (error instanceof FactConfirmContractError) return { kind: 'failed', phase: 'error', message: error.message + ' 本次未确认同步成功，也不自动改值。' }
  const quota = quotaExceededMessage(error)
  if (quota && error instanceof ApiError && error.code === 'quota_exceeded') return { kind: 'quota', phase: 'error', message: quota }
  if (error instanceof ApiError) {
    if (isTaskArchivedError(error)) return { kind: 'archived', phase: 'error', message: taskArchivedMessage('本次事实确认') + ' 不会同步任何字段或提前改写其他栏。' }
    if (error.code === 'invalid_fact_value') return { kind: 'validation', phase: 'error', message: '事实确认值校验未通过：同事实组至少一个字段不接受当前值。平台未写入任何字段，其他栏没有被提前改写，也未消耗操作号；请先修正当前值并重新校验后再确认。' }
    if (error.code === 'unknown_fact') return { kind: 'unknown_fact', phase: 'error', message: '当前引导版本中找不到该事实组或组内没有已发布字段，本次未同步任何字段，也未改写当前值。请重新载入任务资源后核对。' }
    if (error.code === 'operation_conflict') return { kind: 'operation_conflict', phase: 'error', message: '事实确认操作号与不同事实、值、对象或普通保存冲突，平台未写入本次变更。请重新点击确认以生成新操作号，不会自动换号重试或改值。' }
    if (error.code === 'revision_conflict') { const current = error.details.currentRevision; return { kind: 'conflict', phase: 'error', message: '任务版本已变化' + (typeof current === 'number' ? '（平台当前第 ' + current + ' 版）' : '') + '，事实确认未执行，未改写任何字段。请先重新核对平台最新版本与当前编辑后再试；不自动重试。' } }
    if (error.code === 'resource_version_mismatch') return { kind: 'conflict', phase: 'error', message: '任务资源版本与确认使用的固定引导不一致，事实确认未执行、未改写任何字段。请重新载入任务版本后再核对；不会静默降级或自动重试。' }
    if (error.code === 'invalid_input') return { kind: 'invalid', phase: 'error', message: '平台未接受本次事实确认请求（参数、事实键、值格式或对象序号无效），未确认同步也未改写任何字段。请核对当前值与任务版本后重试。' }
    if (error.code === 'assistant_unavailable') return { kind: 'unavailable', phase: 'error', message: '平台事实值校验服务未配置或暂不可用，本次未确认同步、未写入任何字段，也未提前改写其他栏。请稍后重试。' }
    if (error.code === 'assistant_timeout') return { kind: 'timeout', phase: 'error', message: '平台事实值校验超时，本次未确认同步、未写入任何字段，也未提前改写其他栏。请稍后手动重试，不自动确认。' }
    if (error.code === 'assistant_failed') return { kind: 'failed', phase: 'error', message: '平台事实值校验异常或返回无效结果，本次未确认同步、未写入任何字段。请稍后手动重试。' }
    if (error.code === 'storage_unavailable') return { kind: 'unavailable', phase: 'error', message: '平台存储暂不可用，本次确认结果未确认；不会自动重试或改值。请稍后重试核对（沿用原操作号），当前编辑仍保留在本页。', uncertain: true }
    if (error.code === 'not_found' || error.status === 404) return { kind: 'not_found', phase: 'error', message: '当前任务不存在、已失效或不属于此账号单位，事实确认未执行、未改写任何字段。' }
    if (error.code === 'authentication_required' || error.status === 401) return { kind: 'unavailable', phase: 'error', message: '登录状态已失效，本次事实确认结果未确认；请重新登录后再试，不把未确认当已同步。' }
    if (error.code === 'permission_denied' || error.status === 403) return { kind: 'unavailable', phase: 'error', message: '当前账号无权确认该任务事实，未同步任何字段。' }
    if (uncertain(error)) return { kind: 'unavailable', phase: 'error', uncertain: true, message: '事实确认响应异常，平台结果尚未确认；不会自动重试或改值。请保留当前编辑并点击重试核对（沿用原操作号与相同请求）。' }
    return { kind: 'failed', phase: 'error', message: '事实确认未完成：' + (error.message || '平台拒绝了请求') + ' 本次不把字段宣称为已同步。' }
  }
  if (error instanceof TypeError || error instanceof SyntaxError) return { kind: 'uncertain', phase: 'error', uncertain: true, message: '无法连接平台或未收到完整回执，本次事实确认结果未确认；不会自动重试或改值。请保留当前编辑并点击重试核对（沿用原操作号与相同请求）。' }
  return { kind: 'failed', phase: 'error', message: error instanceof Error && error.message ? error.message : '事实确认未完成，本次没有可信回执。' }
}

export interface PlatformFactConfirmOptions {
  prepare: () => Promise<PlatformCheckTarget>
  onTarget?: (target: PlatformCheckTarget) => void
  onState?: (state: PlatformFactConfirmState) => void
  confirmFact?: typeof confirmTaskFact
  getTask?: (taskId: string, signal?: AbortSignal) => Promise<TaskDetail>
  makeId?: typeof taskOperationId
}
interface PendingFact { payload: FactConfirmInput; target: PlatformCheckTarget; fact: string; value: string; operationId: string }
interface PendingReload { target: PlatformCheckTarget; receipt: FactConfirmReceipt }
function initialFactState(): PlatformFactConfirmState { return { phase: 'idle', busy: false, error: '' } }
/**
 * 用途 管理单次事实确认：保存闸门→幂等 POST→回执后 GET 最新详情；未确认结果保留同操作号，已收据详情失败仅重试 GET，不自动重试或写值。
 * 参数 options 提供可信保存目标、回执后任务读取及可替换 API/操作号。返回值控制器；不直接改草稿或字段。
 */
export class PlatformFactConfirmController {
  private state: PlatformFactConfirmState = initialFactState()
  private readonly options: PlatformFactConfirmOptions
  private readonly confirmApi: typeof confirmTaskFact
  private readonly getTaskApi: (taskId: string, signal?: AbortSignal) => Promise<TaskDetail>
  private readonly makeId: typeof taskOperationId
  private pending: PendingFact | null = null
  private pendingReload: PendingReload | null = null
  private controller?: AbortController
  private disposed = false
  constructor(options: PlatformFactConfirmOptions) {
    this.options = options; this.confirmApi = options.confirmFact ?? confirmTaskFact; this.getTaskApi = options.getTask ?? (async (id, signal) => await getPlatformTask(id, signal));
    this.makeId = options.makeId ?? taskOperationId; this.emit()
  }
  private emit() { this.options.onState?.({ ...this.state, ...(this.state.receipt ? { receipt: { ...this.state.receipt, affectedFieldIds: [...this.state.receipt.affectedFieldIds] } } : {}) }) }
  private update(next: Partial<PlatformFactConfirmState>) { this.state = { ...this.state, ...next }; this.emit() }
  private abort() { this.controller?.abort(); this.controller = new AbortController(); return this.controller }
  attachTask() { this.controller?.abort(); this.pending = null; this.pendingReload = null; this.state = initialFactState(); this.emit() }
  /**
   * 用途 经过保存检查后确认统一事实，保持原有操作号重试语义并拒绝过期的整改预览。
   * 参数 request 为事实键、用户选定值和可选的已预览任务范围。
   * 返回值 已确认后的详情，失败、冲突或取消时返回空。
   */
  async confirm(request: FactConfirmRequest): Promise<FactConfirmSuccess | null> {
    if (this.disposed || this.state.busy) return null
    if (this.pendingReload) return await this.loadConfirmedDetail()
    if (this.pending) {
      if (this.pending.fact !== request.fact || this.pending.value !== request.value) {
        this.update({ phase: 'error', busy: false, pendingKind: 'confirm', errorKind: 'uncertain', error: '上次事实确认结果尚未确认，必须沿用原事实键、当前值和操作号重试核对；请先点击重试，不要改值或改确认其他事实，也不会自动重试。' }); return null
      }
      return await this.submitPending()
    }
    const controller = this.abort()
    this.update({ phase: 'preparing', busy: true, error: '', errorKind: undefined, pendingKind: undefined, receipt: undefined })
    let target: PlatformCheckTarget
    try { target = await this.options.prepare() } catch (error) {
      if (this.disposed || controller.signal.aborted) return null
      const failure = factConfirmFailure(error); this.update({ phase: failure.phase, busy: false, error: failure.message, errorKind: failure.kind }); return null
    }
    if (this.disposed || controller.signal.aborted) return null
    if (this.state.error || this.state.pendingKind) return null
    const preview = request.preview
    if (preview && (target.taskId !== preview.taskId || target.revision !== preview.revision ||
        target.objectIndex !== preview.objectIndex || target.resourceVersion !== preview.resourceVersion)) {
      this.update({ phase: 'error', busy: false, errorKind: 'blocked',
        error: '任务或对象已经变化，请重新核对整改预览。' })
      return null
    }
    this.options.onTarget?.(target)
    const operationId = this.makeId('fact-confirm')
    const payload: FactConfirmInput = { expectedRevision: target.revision, operationId, fact: request.fact, value: request.value,
      ...(request.fact === 'unit' ? {} : { objectIndex: target.objectIndex }) }
    this.pending = { payload, target, fact: request.fact, value: request.value, operationId }
    return await this.submitPending()
  }
  /** 手动重试：未确认 POST 复用同载荷同操作号；已收据只重试 GET，不重复提交。 */
  async retry(): Promise<FactConfirmSuccess | null> {
    if (this.disposed || this.state.busy) return null
    if (this.pendingReload) return await this.loadConfirmedDetail()
    if (this.pending) return await this.submitPending()
    return null
  }
  private async submitPending(): Promise<FactConfirmSuccess | null> {
    const pending = this.pending!
    const controller = this.abort()
    this.update({ phase: 'confirming', busy: true, error: '', errorKind: undefined, pendingKind: 'confirm', receipt: undefined })
    try {
      const raw = await this.confirmApi(pending.target.taskId, pending.payload, controller.signal)
      if (this.disposed || controller.signal.aborted) return null
      const receipt = validateFactConfirmReceipt(raw, { taskId: pending.target.taskId, fact: pending.fact })
      this.pending = null; this.pendingReload = { target: pending.target, receipt }
      return await this.loadConfirmedDetail()
    } catch (error) {
      if (this.disposed || controller.signal.aborted || isAbort(error)) return null
      const failure = factConfirmFailure(error)
      if (failure.uncertain) {
        this.update({ phase: 'error', busy: false, error: failure.message, errorKind: failure.kind, pendingKind: 'confirm' }); return null
      }
      this.pending = null
      this.update({ phase: failure.phase === 'blocked' ? 'blocked' : 'error', busy: false, error: failure.message, errorKind: failure.kind, pendingKind: undefined }); return null
    }
  }
  private async loadConfirmedDetail(): Promise<FactConfirmSuccess | null> {
    const pending = this.pendingReload!
    const controller = this.abort()
    this.update({ phase: 'reloading', busy: true, error: '', errorKind: undefined, pendingKind: 'reload', receipt: { ...pending.receipt, affectedFieldIds: [...pending.receipt.affectedFieldIds] } })
    try {
      const detail = await this.getTaskApi(pending.target.taskId, controller.signal)
      if (this.disposed || controller.signal.aborted) return null
      if (!detail || detail.id !== pending.target.taskId || !Number.isInteger(detail.currentRevision) || detail.currentRevision < pending.receipt.revision || !isRecord(detail.content)) {
        throw new TypeError('尚未读取到达到事实确认回执修订的任务详情')
      }
      this.pendingReload = null
      this.update({ phase: 'success', busy: false, error: '', errorKind: undefined, pendingKind: undefined, receipt: { ...pending.receipt, affectedFieldIds: [...pending.receipt.affectedFieldIds] } })
      return { receipt: pending.receipt, detail, target: pending.target }
    } catch (error) {
      if (this.disposed || controller.signal.aborted || isAbort(error)) return null
      this.update({ phase: 'error', busy: false, errorKind: 'reload_failed', pendingKind: 'reload',
        error: '平台已返回事实确认回执（第 ' + pending.receipt.revision + ' 版），但重新读取最新任务详情失败，尚未把平台同步结果载入本页。当前页内容仍保留；请点击重试读取（只重试 GET，不会重复确认提交），不要继续盲目覆盖。' })
      return null
    }
  }
  dispose() { this.disposed = true; this.controller?.abort() }
}
