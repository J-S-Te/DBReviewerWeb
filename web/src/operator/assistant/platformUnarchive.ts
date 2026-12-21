import { getPlatformTask, unarchivePlatformTask, type TaskDetail, type UnarchiveReceipt } from './platformTasks.ts'
import { taskArchivedMessage, unarchiveTaskFailure, type UnarchiveFailureKind } from './platformArchive.ts'

export type UnarchivePhase = 'idle' | 'restoring' | 'reloading' | 'success' | 'error'
export interface PlatformUnarchiveState { phase: UnarchivePhase; busy: boolean; error: string; errorKind?: UnarchiveFailureKind; receipt?: UnarchiveReceipt }
export interface UnarchiveSuccess { outcome: 'restored' | 'already_active'; receipt?: UnarchiveReceipt; detail: TaskDetail }
export interface PlatformUnarchiveOptions { unarchive?: typeof unarchivePlatformTask; getTask?: (id: string, signal?: AbortSignal) => Promise<TaskDetail>; onState?: (state: PlatformUnarchiveState) => void }
/**
 * 用途 执行归档任务恢复：严格空体POST→成功回执必须GET最新active详情；task_not_archived也只读重读并区分；窗口过期/失败保持归档。
 * 参数 options 可注入 API 与状态观察。返回值成功详情或 null；不自动重试、不直接改字段/历史/修订。
 */
export class PlatformUnarchiveController {
  private state: PlatformUnarchiveState = { phase: 'idle', busy: false, error: '' }
  private readonly unarchiveApi: typeof unarchivePlatformTask
  private readonly getTaskApi: (id: string, signal?: AbortSignal) => Promise<TaskDetail>
  private controller?: AbortController
  private disposed = false
  private readonly options: PlatformUnarchiveOptions
  constructor(options: PlatformUnarchiveOptions = {}) {
    this.options = options; this.unarchiveApi = options.unarchive ?? unarchivePlatformTask; this.getTaskApi = options.getTask ?? (async (id, signal) => await getPlatformTask(id, signal))
  }
  private update(next: PlatformUnarchiveState) { this.state = next; this.options.onState?.({ ...next, ...(next.receipt ? { receipt: { ...next.receipt } } : {}) }) }
  snapshot() { return this.state }
  attachTask() { this.controller?.abort(); this.controller = undefined; this.update({ phase: 'idle', busy: false, error: '' }) }
  private async loadActive(id: string, receipt?: UnarchiveReceipt): Promise<UnarchiveSuccess | null> {
    const controller = new AbortController(); this.controller = controller
    this.update({ phase: 'reloading', busy: true, error: '', ...(receipt ? { receipt: { ...receipt } } : {}) })
    try {
      const detail = await this.getTaskApi(id, controller.signal)
      if (this.disposed || controller.signal.aborted) return null
      const minimum = receipt?.revision ?? 1
      if (!detail || detail.id !== id || detail.status !== 'active' || detail.archivedAt !== undefined || !Number.isInteger(detail.currentRevision) || detail.currentRevision < minimum) throw new Error('最新任务详情未确认达到 active 或回执修订')
      if (receipt) this.update({ phase: 'success', busy: false, error: '', receipt: { ...receipt } })
      else this.update({ phase: 'idle', busy: false, error: '' })
      return receipt ? { outcome: 'restored', receipt, detail } : { outcome: 'already_active', detail }
    } catch {
      if (this.disposed || controller.signal.aborted) return null
      const error = receipt ? '平台已返回恢复成功回执（第 ' + receipt.revision + ' 版，状态 active），但重新读取最新任务详情失败或尚未确认 active，尚未把本页当作可编辑。不会自动再次恢复；请刷新任务列表或重新打开任务核对。' : '平台显示任务当前未归档，但重新读取最新 active 详情失败；未重复写入，请刷新任务列表核对。'
      this.update({ phase: 'error', busy: false, errorKind: receipt ? 'unavailable' : 'not_archived', error, ...(receipt ? { receipt: { ...receipt } } : {}) }); return null
    }
  }
  async restore(id: string): Promise<UnarchiveSuccess | null> {
    if (this.disposed || this.state.busy || !id) return null
    const controller = new AbortController(); this.controller = controller
    this.update({ phase: 'restoring', busy: true, error: '' })
    let receipt: UnarchiveReceipt
    try {
      receipt = await this.unarchiveApi(id)
      if (this.disposed || controller.signal.aborted) return null
    } catch (error) {
      if (this.disposed || controller.signal.aborted) return null
      const failure = unarchiveTaskFailure(error)
      if (failure.kind === 'not_archived') return await this.loadActive(id)
      if (failure.kind === 'expired') this.update({ phase: 'error', busy: false, errorKind: failure.kind, error: failure.message + ' 当前仍为归档只读；' + taskArchivedMessage('恢复请求之外的任何写入') })
      else this.update({ phase: 'error', busy: false, errorKind: failure.kind, error: failure.message })
      return null
    }
    return await this.loadActive(id, receipt)
  }
  dispose() { this.disposed = true; this.controller?.abort() }
}
